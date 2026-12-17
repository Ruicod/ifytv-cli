package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

const capabilityCatalogPath = "/api/v1/cli/capabilities"
const maxCapabilityPageSize = 100

type capabilityCatalogOptions struct {
	kind, id, query, accepts, produces, cursor string
	purpose                                    string
	limit                                      int
}

type capabilityCatalogPage struct {
	Items          []capabilityCatalogItem `json:"items"`
	NextCursor     string                  `json:"next_cursor,omitempty"`
	CatalogVersion json.RawMessage         `json:"catalog_version"`
	Diagnostics    map[string]string       `json:"diagnostics,omitempty"`
}

type capabilityCatalogItem struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Title       string          `json:"title"`
	InputTypes  []string        `json:"input_types"`
	OutputTypes []string        `json:"output_types"`
	Available   *bool           `json:"available"`
	BillingHint json.RawMessage `json:"billing_hint,omitempty"`
	// Purpose is "upscale" for video upscalers, listed only with --purpose.
	Purpose string `json:"purpose,omitempty"`
}

type capabilityCatalogDetail struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	Available     *bool           `json:"available,omitempty"`
	BillingHint   json.RawMessage `json:"billing_hint,omitempty"`
	InputSchema   json.RawMessage `json:"input_schema"`
	OutputSchema  json.RawMessage `json:"output_schema"`
	Limits        json.RawMessage `json:"limits"`
	Features      json.RawMessage `json:"features"`
	SchemaVersion json.RawMessage `json:"schema_version"`
}

func validCapabilityKind(kind string) bool {
	switch kind {
	case "model", "node", "template", "voice":
		return true
	}
	return false
}

func validCapabilityID(id string) bool {
	return validProductionID(id) && utf8.ValidString(id) && id != "." && id != ".." && !strings.ContainsRune(id, '\\')
}

func (p capabilityCatalogOptions) validate() *failure {
	if p.kind != "" && !validCapabilityKind(p.kind) {
		return fail("usage", "Capability kind must be model, node, template or voice.")
	}
	if p.id != "" {
		if p.kind == "" || !validCapabilityID(p.id) || p.query != "" || p.accepts != "" ||
			p.produces != "" || p.purpose != "" || p.cursor != "" || p.limit != 0 {
			return fail("usage", "Capability detail requires a valid kind and ID, without search filters.")
		}
		return nil
	}
	if p.purpose != "" && p.purpose != "upscale" {
		return fail("usage", "Capability purpose must be upscale.")
	}
	if p.limit < 0 || p.limit > maxCapabilityPageSize {
		return fail("usage", "Capability page size must be between 1 and 100.")
	}
	if p.query != "" && (!validProductionText(p.query, 512) || !validProductionCursor(p.query)) {
		return fail("usage", "Capability search query must be nonempty text without control characters, up to 512 bytes.")
	}
	if (p.accepts != "" && (!validProductionID(p.accepts) || !utf8.ValidString(p.accepts))) ||
		(p.produces != "" && (!validProductionID(p.produces) || !utf8.ValidString(p.produces))) ||
		!validProductionCursor(p.cursor) {
		return fail("usage", "Capability media types and the cursor must be valid catalog values.")
	}
	return nil
}

func (p capabilityCatalogOptions) searchPath() string {
	values := url.Values{}
	for key, value := range map[string]string{
		"kind": p.kind, "q": p.query, "accepts": p.accepts, "produces": p.produces, "purpose": p.purpose, "cursor": p.cursor,
	} {
		if value != "" {
			values.Set(key, value)
		}
	}
	if p.limit > 0 {
		values.Set("limit", strconv.Itoa(p.limit))
	}
	if len(values) == 0 {
		return capabilityCatalogPath
	}
	return capabilityCatalogPath + "?" + values.Encode()
}

func (c *client) searchCapabilityCatalog(ctx context.Context, o options, p capabilityCatalogOptions) (*capabilityCatalogPage, *failure) {
	if p.id != "" {
		return nil, fail("usage", "Use the capability detail command to request a capability ID.")
	}
	if problem := p.validate(); problem != nil {
		return nil, problem
	}
	var page capabilityCatalogPage
	if problem := c.requestCapabilityCatalog(ctx, o, p.searchPath(), &page); problem != nil {
		return nil, problem
	}
	if !page.valid(p) {
		return nil, fail("invalid_response", "The site returned an invalid capability catalog page.")
	}
	return &page, nil
}

func (c *client) readCapabilityCatalog(ctx context.Context, o options, p capabilityCatalogOptions) (*capabilityCatalogDetail, *failure) {
	if p.id == "" {
		return nil, fail("usage", "Capability detail requires a kind and ID.")
	}
	if problem := p.validate(); problem != nil {
		return nil, problem
	}
	// A provider may assign a slash or Unicode to an opaque model ID.
	path := capabilityCatalogPath + "/" + p.kind + "/" + url.PathEscape(p.id)
	var detail capabilityCatalogDetail
	if problem := c.requestCapabilityCatalog(ctx, o, path, &detail); problem != nil {
		return nil, problem
	}
	if detail.ID != p.id || detail.Kind != p.kind ||
		!validCapabilitySchema(detail.InputSchema) || !validCapabilitySchema(detail.OutputSchema) ||
		!jsonObject(detail.Limits) || !jsonObject(detail.Features) || !validCapabilityVersion(detail.SchemaVersion) {
		return nil, fail("invalid_response", "The site did not return schemas and limits for the requested capability.")
	}
	return &detail, nil
}

func (c *client) requestCapabilityCatalog(ctx context.Context, o options, path string, target any) *failure {
	if problem := c.requireProductionDevice(o); problem != nil {
		return problem
	}
	problem := c.productionClient().json(ctx, http.MethodGet, path, nil, "", true, target, http.StatusOK)
	if problem != nil && problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error" {
		problem.Code = "capability_catalog_unavailable"
		problem.Message = "This site does not expose the authorized capability catalog."
	}
	return problem
}

func (page capabilityCatalogPage) valid(p capabilityCatalogOptions) bool {
	limit := p.limit
	if limit == 0 {
		limit = maxCapabilityPageSize
	}
	if page.Items == nil || len(page.Items) > limit || !validCapabilityVersion(page.CatalogVersion) ||
		!validProductionCursor(page.NextCursor) {
		return false
	}
	type key struct{ kind, id string }
	seen := make(map[key]bool, len(page.Items))
	for _, item := range page.Items {
		identity := key{item.Kind, item.ID}
		if seen[identity] || !validCapabilityKind(item.Kind) || (p.kind != "" && item.Kind != p.kind) ||
			!validCapabilityID(item.ID) || !validProductionText(item.Title, 512) ||
			!validProductionCursor(item.Title) || item.Available == nil ||
			!validCapabilityTypes(item.InputTypes) || !validCapabilityTypes(item.OutputTypes) || item.Purpose != p.purpose {
			return false
		}
		seen[identity] = true
	}
	return true
}

func validCapabilityTypes(values []string) bool {
	if values == nil {
		return false
	}
	for _, value := range values {
		if !validProductionID(value) || !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

func validCapabilitySchema(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return jsonObject(b) || bytes.Equal(b, []byte("true")) || bytes.Equal(b, []byte("false"))
}

func validCapabilityVersion(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return false
	}
	if b[0] == '"' {
		var version string
		return json.Unmarshal(b, &version) == nil && validProductionID(version)
	}
	number, err := strconv.ParseUint(string(b), 10, 64)
	return err == nil && number > 0
}
