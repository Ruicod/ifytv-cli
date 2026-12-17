package ifytvcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

type libraryOptions struct {
	kind    string
	query   string
	cursor  string
	entity  string
	version uint64
}

type libraryAssetSpec struct {
	EntityID    string   `json:"entity_id"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases"`
	Description string   `json:"description"`
	Baselines   []string `json:"baseline_asset_ids"`
	VoiceID     string   `json:"voice_id,omitempty"`
}

type libraryAsset struct {
	libraryAssetSpec
	Version uint64 `json:"version"`
}

type libraryPage struct {
	ProjectID  string         `json:"project_id"`
	Items      []libraryAsset `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

type libraryReceipt struct {
	ProjectID string       `json:"project_id"`
	Item      libraryAsset `json:"item"`
	Duplicate *bool        `json:"duplicate,omitempty"`
}

func validLibraryKind(kind string) bool {
	return kind == "character" || kind == "location" || kind == "prop"
}

func (a *libraryAssetSpec) validate() bool {
	if !productionplan.ValidEntityID(a.EntityID) || !validLibraryKind(a.Kind) ||
		!validProductionText(a.Name, 256) || (a.Description != "" && !validProductionText(a.Description, 8192)) ||
		a.Aliases == nil || len(a.Aliases) > 64 || a.Baselines == nil || len(a.Baselines) > 64 ||
		(a.VoiceID != "" && !validProductionID(a.VoiceID)) {
		return false
	}
	seen := make(map[string]bool)
	for i, id := range a.Baselines {
		id = strings.ToLower(id)
		if !validUUID(id) || seen[id] {
			return false
		}
		a.Baselines[i], seen[id] = id, true
	}
	for _, alias := range a.Aliases {
		if !validProductionText(alias, 256) {
			return false
		}
	}
	return true
}

func (c *client) libraryCommand(ctx context.Context, o options) (output, *failure) {
	result := output{RequestID: o.production.requestID}
	c.addCanvasLocation(&result, o.project, "")
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	path := "/api/v1/cli/projects/" + o.project + "/library"
	p := o.library
	invalidReply := func() *failure {
		return fail("invalid_response", "The site did not confirm the requested project and shared asset version.")
	}
	if o.command == "library list" {
		query := make(url.Values)
		if p.kind != "" {
			query.Set("kind", p.kind)
		}
		if p.query != "" {
			query.Set("q", p.query)
		}
		if p.cursor != "" {
			query.Set("cursor", p.cursor)
		}
		if len(query) != 0 {
			path += "?" + query.Encode()
		}
		var page libraryPage
		if problem := c.json(ctx, http.MethodGet, path, nil, "", true, &page, http.StatusOK); problem != nil {
			return result, c.libraryFailure(&result, problem)
		}
		page.ProjectID = strings.ToLower(page.ProjectID)
		if page.ProjectID != o.project || page.Items == nil || !validProductionCursor(page.NextCursor) {
			return result, invalidReply()
		}
		for i := range page.Items {
			item := &page.Items[i]
			if item.Version == 0 || !item.validate() || (p.kind != "" && p.kind != item.Kind) {
				return result, invalidReply()
			}
		}
		result.Library = &page
		return result, nil
	}

	var body []byte
	var entityID, kind string
	if o.command == "library save" {
		var spec libraryAssetSpec
		raw, problem := readWorkflowSpec(o.spec, "invalid_library_asset")
		if problem != nil {
			return result, problem
		}
		if json.Unmarshal(raw, &spec) != nil || !spec.validate() {
			return result, fail("invalid_library_asset", "Use entity_id, kind, name, aliases and baseline_asset_ids from this project.")
		}
		entityID, kind = spec.EntityID, spec.Kind
		body, _ = json.Marshal(spec)
	} else {
		entityID = p.entity
		path += "/" + url.PathEscape(entityID) + "/attach"
		body, _ = json.Marshal(struct {
			Version uint64 `json:"version"`
		}{p.version})
	}
	var receipt libraryReceipt
	if problem := c.json(ctx, http.MethodPost, path, body, result.RequestID, true, &receipt, http.StatusOK, http.StatusCreated); problem != nil {
		return result, c.libraryFailure(&result, problem)
	}
	if !strings.EqualFold(receipt.ProjectID, o.project) || receipt.Item.EntityID != entityID ||
		receipt.Item.Version == 0 || (p.version != 0 && receipt.Item.Version != p.version) ||
		(kind != "" && receipt.Item.Kind != kind) || !receipt.Item.validate() {
		return result, invalidReply()
	}
	result.LibraryAsset, result.Duplicate, result.Status = &receipt.Item, receipt.Duplicate, "succeeded"
	return result, nil
}

func (c *client) libraryFailure(result *output, problem *failure) *failure {
	c.addProjectConsent(result, problem)
	if problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error" {
		problem.Code = "canvas_library_unavailable"
		problem.Message = "The site has not exposed the shared asset library to this project."
	}
	return problem
}
