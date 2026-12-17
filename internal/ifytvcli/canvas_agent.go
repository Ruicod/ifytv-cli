package ifytvcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// canvasAgentContract is the site contract for direct card, link and asset
// operations and for generation on a single existing card.
const (
	canvasAgentContract      = "canvas-agent-v1"
	maxCanvasAgentOperations = 64
)

type canvasAgentOptions struct {
	query, cursor, model, title    string
	versionID, commentID, resolved string
	afterRevision                  uint64
	changeLimit                    int
	storyboardSpec                 json.RawMessage
	apply                          bool
}

func isCanvasAgentCommand(command string) bool {
	switch command {
	case "canvas list", "canvas access", "canvas storyboard", "canvas edit", "canvas edit-status", "canvas upload",
		"canvas quote", "canvas generate", "canvas run-status", "canvas rename", "canvas trash", "account usage",
		"canvas versions", "canvas restore", "canvas comments", "canvas comment", "canvas comment-resolve", "canvas changes",
		"canvas analyze":
		return true
	}
	return false
}

func addCanvasAgentFlags(f *flag.FlagSet, o *options) {
	p := &o.production
	node := func() {
		f.Func("node", "", func(value string) error {
			if !nodePattern.MatchString(value) || (o.node != "" && o.node != value) {
				return errors.New("invalid node ID")
			}
			o.node = value
			return nil
		})
	}
	switch o.command {
	case "canvas list":
		f.StringVar(&o.agentCanvas.query, "query", "", "")
		f.StringVar(&o.agentCanvas.cursor, "cursor", "", "")
	case "canvas edit", "canvas storyboard":
		f.StringVar(&o.spec, "spec", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
		addRevisionFlag(f, o)
		if o.command == "canvas storyboard" {
			f.BoolVar(&o.agentCanvas.apply, "apply", false, "")
		}
	case "canvas edit-status":
		f.StringVar(&p.requestID, "request-id", "", "")
	case "canvas rename":
		f.StringVar(&o.agentCanvas.title, "title", "", "")
		addRevisionFlag(f, o)
	case "canvas trash":
		addRevisionFlag(f, o)
	case "canvas upload":
		f.StringVar(&o.file, "file", "", "")
	case "canvas restore":
		f.StringVar(&o.agentCanvas.versionID, "version-id", "", "")
		addRevisionFlag(f, o)
	case "canvas comment":
		f.StringVar(&o.spec, "spec", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
	case "canvas comment-resolve":
		f.StringVar(&o.agentCanvas.commentID, "comment-id", "", "")
		f.Func("resolved", "", func(value string) error {
			if value != "true" && value != "false" {
				return errors.New("use true or false")
			}
			o.agentCanvas.resolved = value
			return nil
		})
	case "canvas changes":
		f.Func("after-revision", "", func(value string) error {
			revision, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return errors.New("invalid revision")
			}
			o.agentCanvas.afterRevision = revision
			return nil
		})
		f.IntVar(&o.agentCanvas.changeLimit, "limit", 50, "")
	case "canvas versions", "canvas comments":
	case "canvas quote", "canvas generate":
		node()
		f.StringVar(&o.spec, "spec", "", "")
		f.StringVar(&o.agentCanvas.model, "model", "", "")
		addRevisionFlag(f, o)
		if o.command == "canvas generate" {
			f.StringVar(&p.requestID, "request-id", "", "")
			f.StringVar(&p.quoteID, "quote-id", "", "")
			f.StringVar(&p.currency, "currency", "", "")
			f.Func("budget-units", "", func(value string) error {
				units, err := strconv.ParseInt(value, 10, 64)
				if err != nil || units < 0 || (p.budget != nil && *p.budget != units) {
					return errors.New("invalid budget")
				}
				p.budget = &units
				return nil
			})
		}
	case "canvas analyze":
		node()
		f.StringVar(&p.requestID, "request-id", "", "")
		addRevisionFlag(f, o)
	case "canvas run-status":
		node()
		f.StringVar(&p.runID, "run-id", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
	}
}

func validateCanvasAgentOptions(o *options) *failure {
	p := &o.production
	for _, id := range []*string{&p.runID, &p.requestID, &p.quoteID} {
		if *id != "" && !validUUID(*id) {
			return fail("usage", "Use UUIDs for run, quote and request IDs.")
		}
		*id = strings.ToLower(*id)
	}
	if o.command == "canvas list" {
		a := o.agentCanvas
		if (o.workspace != "" && !validUUID(o.workspace)) ||
			(a.query != "" && !validProductionText(a.query, 160)) || !validProductionCursor(a.cursor) {
			return fail("usage", "Canvas list accepts --workspace UUID from canvas workspaces, --query TEXT and a returned --cursor.")
		}
		return nil
	}
	if o.command == "account usage" {
		return nil
	}
	project, problem := projectTarget(o.project)
	if problem != nil {
		return problem
	}
	o.project = project
	switch o.command {
	case "canvas storyboard":
		if o.spec == "" || o.revision == 0 || o.agentCanvas.apply != (p.requestID != "") {
			return fail("usage", "Canvas storyboard requires --spec FILE and --revision N. Supply --apply and --request-id UUID together only when writing drafts.")
		}
	case "canvas edit":
		if o.spec == "" || o.revision == 0 || p.requestID == "" {
			return fail("usage", "Canvas edit requires --spec FILE, --revision N and --request-id UUID.")
		}
	case "canvas rename":
		o.agentCanvas.title = strings.TrimSpace(o.agentCanvas.title)
		if o.revision == 0 || !validProductionText(o.agentCanvas.title, 512) {
			return fail("usage", "Canvas rename requires --revision N and a --title TEXT.")
		}
	case "canvas trash":
		if o.revision == 0 {
			return fail("usage", "Canvas trash requires --revision N from the latest canvas access or inspect.")
		}
	case "canvas edit-status":
		if p.requestID == "" {
			return fail("usage", "Canvas edit-status requires the original --request-id UUID.")
		}
	case "canvas upload":
		if o.file == "" {
			return fail("usage", "Canvas upload requires --file FILE.")
		}
	case "canvas changes":
		if o.agentCanvas.changeLimit < 1 || o.agentCanvas.changeLimit > 200 {
			return fail("usage", "Use a --limit between 1 and 200.")
		}
	case "canvas restore":
		o.agentCanvas.versionID = strings.ToLower(o.agentCanvas.versionID)
		if !validUUID(o.agentCanvas.versionID) || o.revision == 0 {
			return fail("usage", "Canvas restore requires --version-id UUID and --revision N from the latest read.")
		}
	case "canvas comment":
		if o.spec == "" || p.requestID == "" {
			return fail("usage", "Canvas comment requires --spec FILE and --request-id UUID.")
		}
	case "canvas comment-resolve":
		o.agentCanvas.commentID = strings.ToLower(o.agentCanvas.commentID)
		if !validUUID(o.agentCanvas.commentID) || o.agentCanvas.resolved == "" {
			return fail("usage", "Canvas comment-resolve requires --comment-id UUID and --resolved true|false.")
		}
	case "canvas quote", "canvas generate":
		if o.node == "" || o.spec == "" || o.revision == 0 || !validProductionID(o.agentCanvas.model) {
			return fail("usage", "Card generation requires --node ID, --revision N, --model ID and --spec FILE.")
		}
		if o.command == "canvas generate" && (p.requestID == "" || p.quoteID == "" || p.budget == nil || !validBudgetCurrency(p.currency)) {
			return fail("usage", "Canvas generate requires --request-id UUID, --quote-id UUID, --currency CODE and --budget-units N from the approved quote.")
		}
	case "canvas analyze":
		if o.node == "" || o.revision == 0 || p.requestID == "" {
			return fail("usage", "Canvas analyze requires --node ID of a skill card, --revision N and --request-id UUID.")
		}
	case "canvas run-status":
		if o.node == "" || (p.runID == "") == (p.requestID == "") {
			return fail("usage", "Canvas run-status requires --node ID and exactly one of --run-id UUID or --request-id UUID.")
		}
	}
	return nil
}

type canvasAgentProject struct {
	ProjectID   string `json:"project_id"`
	WorkspaceID string `json:"workspace_id"`
	Title       string `json:"title"`
}

type canvasAgentProjectPage struct {
	Items      []canvasAgentProject `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}

type canvasAgentPermissions struct {
	Read           *bool    `json:"read"`
	Edit           *bool    `json:"edit"`
	Attach         *bool    `json:"attach"`
	Manage         bool     `json:"manage"`
	Share          bool     `json:"share"`
	Purge          bool     `json:"purge"`
	AssetLibrary   *bool    `json:"asset_library,omitempty"`
	Workflows      *bool    `json:"workflows,omitempty"`
	RunMedia       []string `json:"run_media"`
	OperationTypes []string `json:"operation_types"`
}

type canvasAgentDenied struct {
	Action string `json:"action"`
	Code   string `json:"code"`
}

type canvasAgentAccess struct {
	ProjectID   string                 `json:"project_id"`
	Contract    string                 `json:"contract"`
	Revision    uint64                 `json:"revision"`
	Permissions canvasAgentPermissions `json:"permissions"`
	Denied      []canvasAgentDenied    `json:"denied,omitempty"`
}

type canvasAgentProjectChange struct {
	ProjectID string `json:"project_id"`
	Title     string `json:"title"`
	Revision  uint64 `json:"revision"`
	Trashed   bool   `json:"trashed"`
}

type canvasAgentUsage struct {
	Storage *struct {
		Tier       string `json:"tier"`
		UsedBytes  int64  `json:"used_bytes"`
		LimitBytes int64  `json:"limit_bytes"`
		DailyUsed  int    `json:"daily_used"`
		DailyLimit int    `json:"daily_limit"`
	} `json:"storage"`
	Audio *struct {
		Unlimited  bool `json:"unlimited"`
		DailyLimit int  `json:"daily_limit"`
		UsedToday  int  `json:"used_today"`
	} `json:"audio"`
}

type canvasAgentChange struct {
	Revision    uint64    `json:"revision"`
	OperationID string    `json:"operation_id"`
	AuthorName  string    `json:"author_name"`
	UndoOf      string    `json:"undo_of,omitempty"`
	Nodes       []string  `json:"nodes"`
	Connections []string  `json:"connections"`
	CreatedAt   time.Time `json:"created_at"`
}

type canvasAgentChangePage struct {
	ProjectID    string              `json:"project_id"`
	Revision     uint64              `json:"revision"`
	Changes      []canvasAgentChange `json:"changes"`
	NextRevision uint64              `json:"next_revision"`
	HasMore      bool                `json:"has_more"`
}

type canvasAgentVersion struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	Name            string    `json:"name"`
	CreatorName     string    `json:"creator_name"`
	Revision        uint64    `json:"revision"`
	NodeCount       int       `json:"node_count"`
	ConnectionCount int       `json:"connection_count"`
	CreatedAt       time.Time `json:"created_at"`
}

type canvasAgentVersionPage struct {
	Versions []canvasAgentVersion `json:"versions"`
}

type canvasAgentComment struct {
	ID         string    `json:"id"`
	ProjectID  string    `json:"project_id"`
	AuthorName string    `json:"author_name"`
	Content    string    `json:"content"`
	NodeID     *string   `json:"node_id,omitempty"`
	ParentID   *string   `json:"parent_id,omitempty"`
	Resolved   bool      `json:"resolved"`
	CreatedAt  time.Time `json:"created_at"`
}

type canvasAgentCommentPage struct {
	Comments []canvasAgentComment `json:"comments"`
}

type canvasAgentOperationResult struct {
	OpID        string   `json:"op_id"`
	AffectedIDs []string `json:"affected_ids"`
}

type canvasAgentReceipt struct {
	ProjectID     string                       `json:"project_id"`
	OperationID   string                       `json:"operation_id"`
	Revision      uint64                       `json:"revision"`
	Results       []canvasAgentOperationResult `json:"results"`
	Duplicate     bool                         `json:"duplicate"`
	RequestSHA256 string                       `json:"request_sha256,omitempty"`
}

type canvasAgentUpload struct {
	UploadID  string `json:"upload_id"`
	Kind      string `json:"kind"`
	MediaType string `json:"media_type"`
	SHA256    string `json:"sha256"`
}

type canvasNodeQuote struct {
	QuoteID     string          `json:"quote_id"`
	ProjectID   string          `json:"project_id"`
	NodeID      string          `json:"node_id"`
	ModelID     string          `json:"model_id"`
	Kind        string          `json:"kind"`
	InputSHA256 string          `json:"input_sha256"`
	Currency    string          `json:"currency"`
	Revision    uint64          `json:"revision"`
	MaxUnits    *int64          `json:"max_units"`
	ExpiresAt   time.Time       `json:"expires_at"`
	Price       json.RawMessage `json:"price,omitempty"`
}

type canvasNodeRun struct {
	RunID         string   `json:"run_id"`
	ProjectID     string   `json:"project_id"`
	NodeID        string   `json:"node_id"`
	Kind          string   `json:"kind"`
	TaskID        string   `json:"task_id,omitempty"`
	Status        string   `json:"status"`
	ErrorCode     string   `json:"error_code,omitempty"`
	RequestSHA256 string   `json:"request_sha256,omitempty"`
	AssetIDs      []string `json:"asset_ids"`
	Progress      *int     `json:"progress,omitempty"`
	MaxUnits      *int64   `json:"max_units,omitempty"`
	BillingStatus string   `json:"billing_status,omitempty"`
	ChargedUnits  *int64   `json:"charged_units,omitempty"`
	Duplicate     bool     `json:"duplicate"`
}

func validCanvasAgentComments(project string, comments []canvasAgentComment) bool {
	seen := make(map[string]bool, len(comments))
	for i := range comments {
		c := &comments[i]
		c.ID, c.ProjectID = strings.ToLower(c.ID), strings.ToLower(c.ProjectID)
		if !validUUID(c.ID) || c.ProjectID != project || seen[c.ID] || c.Content == "" ||
			len(c.Content) > 64<<10 || len(c.AuthorName) > 512 || c.CreatedAt.IsZero() {
			return false
		}
		for _, id := range []*string{c.NodeID, c.ParentID} {
			if id != nil && !validProductionID(*id) {
				return false
			}
		}
		seen[c.ID] = true
	}
	return true
}

func (c *client) writeCanvasComment(ctx context.Context, o options, result output, project string) (output, *failure) {
	var body []byte
	var commentID string
	resolved := false
	if o.command == "canvas comment" {
		spec, problem := readWorkflowSpec(o.spec, "invalid_comment")
		if problem != nil {
			return result, problem
		}
		var fields struct {
			Content   string   `json:"content"`
			NodeID    *string  `json:"node_id"`
			ParentID  *string  `json:"parent_id"`
			PositionX *float64 `json:"position_x"`
			PositionY *float64 `json:"position_y"`
			TimeSec   *float64 `json:"time_sec"`
		}
		if json.Unmarshal(spec, &fields) != nil || strings.TrimSpace(fields.Content) == "" ||
			!validProductionText(strings.TrimSpace(fields.Content), 64<<10) {
			return result, fail("invalid_comment", "Use content and optional node_id, parent_id, position and time_sec.")
		}
		for _, id := range []*string{fields.NodeID, fields.ParentID} {
			if id != nil && !validProductionID(*id) {
				return result, fail("invalid_comment", "Use node and parent IDs from the canvas snapshot.")
			}
		}
		body = spec
		commentID = o.production.requestID
	} else {
		resolved = o.agentCanvas.resolved == "true"
		body, _ = json.Marshal(struct {
			Resolved bool `json:"resolved"`
		}{resolved})
		commentID = o.agentCanvas.commentID
	}
	var comment canvasAgentComment
	var problem *failure
	if o.command == "canvas comment" {
		problem = c.json(ctx, http.MethodPost, project+"/comments", body, commentID, true, &comment, http.StatusCreated)
	} else {
		problem = c.json(ctx, http.MethodPatch, project+"/comments/"+commentID+"/resolve", body, "", true, &comment, http.StatusOK)
	}
	if problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	if !validCanvasAgentComments(o.project, []canvasAgentComment{comment}) || comment.ID != commentID ||
		(o.command == "canvas comment-resolve" && comment.Resolved != resolved) {
		return result, invalidCanvasAgentReply()
	}
	result.CanvasComment, result.RequestID, result.Status = &comment, commentID, "succeeded"
	return result, nil
}

func invalidCanvasAgentReply() *failure {
	return fail("invalid_response", "The site did not confirm the requested canvas, card and operation. Read the canvas again before retrying with the same request ID.")
}

func (c *client) canvasAgentFailure(result *output, problem *failure) *failure {
	c.addProjectConsent(result, problem)
	if problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error" {
		problem.Code = "canvas_agent_unavailable"
		problem.Message = "The site has not exposed canvas-agent-v1 operations. Keep the original canvas and request ID."
	}
	return problem
}

func (c *client) canvasAgentCommand(ctx context.Context, o options) (output, *failure) {
	p := o.production
	result := output{RequestID: p.requestID}
	c.addCanvasLocation(&result, o.project, o.node)
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	project := "/api/v1/cli/projects/" + o.project
	switch o.command {
	case "canvas list":
		return c.listCanvasAgentProjects(ctx, o, result)
	case "canvas storyboard":
		return c.storyboard(ctx, o, result, project)
	case "canvas access":
		return c.readCanvasAccess(ctx, o, result, project)
	case "account usage":
		var usage canvasAgentUsage
		if problem := c.json(ctx, http.MethodGet, "/api/v1/cli/account/usage", nil, "", true, &usage, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if usage.Storage == nil || usage.Audio == nil || usage.Storage.UsedBytes < 0 || usage.Storage.LimitBytes < 0 ||
			usage.Storage.DailyUsed < 0 || usage.Audio.UsedToday < 0 || safeCode(usage.Storage.Tier) != usage.Storage.Tier {
			return result, invalidCanvasAgentReply()
		}
		result.AccountUsage = &usage
		return result, nil
	case "canvas rename", "canvas trash":
		var change canvasAgentProjectChange
		var problem *failure
		trashing := o.command == "canvas trash"
		if trashing {
			path := project + "?" + url.Values{"expected_revision": {strconv.FormatUint(o.revision, 10)}}.Encode()
			problem = c.json(ctx, http.MethodDelete, path, nil, "", true, &change, http.StatusOK)
		} else {
			body, _ := json.Marshal(struct {
				Contract         string `json:"contract"`
				ExpectedRevision uint64 `json:"expected_revision"`
				Title            string `json:"title"`
			}{canvasAgentContract, o.revision, o.agentCanvas.title})
			problem = c.json(ctx, http.MethodPatch, project, body, "", true, &change, http.StatusOK)
		}
		if problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if !strings.EqualFold(change.ProjectID, o.project) || change.Revision <= o.revision || change.Trashed != trashing ||
			(!trashing && change.Title != o.agentCanvas.title) || len(change.Title) > 2048 {
			return result, invalidCanvasAgentReply()
		}
		change.ProjectID = o.project
		result.CanvasProject, result.Status = &change, "succeeded"
		return result, nil
	case "canvas changes":
		query := url.Values{}
		if o.agentCanvas.afterRevision != 0 {
			query.Set("after_revision", strconv.FormatUint(o.agentCanvas.afterRevision, 10))
		}
		query.Set("limit", strconv.Itoa(o.agentCanvas.changeLimit))
		var page canvasAgentChangePage
		if problem := c.json(ctx, http.MethodGet, project+"/changes?"+query.Encode(), nil, "", true, &page, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if page.ProjectID != "" && !strings.EqualFold(page.ProjectID, o.project) {
			return result, invalidCanvasAgentReply()
		}
		if page.Changes == nil || page.Revision == 0 || page.NextRevision < o.agentCanvas.afterRevision ||
			page.HasMore != (len(page.Changes) == o.agentCanvas.changeLimit) {
			return result, invalidCanvasAgentReply()
		}
		last := o.agentCanvas.afterRevision
		for i := range page.Changes {
			change := &page.Changes[i]
			change.OperationID = strings.ToLower(change.OperationID)
			if change.Revision <= last || change.Revision > page.Revision || !validUUID(change.OperationID) ||
				len(change.AuthorName) > 512 || change.CreatedAt.IsZero() || change.Nodes == nil || change.Connections == nil {
				return result, invalidCanvasAgentReply()
			}
			for _, id := range append(append([]string(nil), change.Nodes...), change.Connections...) {
				if !validProductionID(id) {
					return result, invalidCanvasAgentReply()
				}
			}
			last = change.Revision
		}
		if len(page.Changes) > 0 && page.NextRevision != last {
			return result, invalidCanvasAgentReply()
		}
		page.ProjectID = o.project
		result.CanvasChanges = &page
		return result, nil
	case "canvas versions":
		var page canvasAgentVersionPage
		if problem := c.json(ctx, http.MethodGet, project+"/versions", nil, "", true, &page, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if page.Versions == nil {
			return result, invalidCanvasAgentReply()
		}
		seen := make(map[string]bool, len(page.Versions))
		for i := range page.Versions {
			v := &page.Versions[i]
			v.ID, v.ProjectID = strings.ToLower(v.ID), strings.ToLower(v.ProjectID)
			if !validUUID(v.ID) || v.ProjectID != o.project || seen[v.ID] || v.Revision == 0 ||
				v.NodeCount < 0 || v.ConnectionCount < 0 || len(v.Name) > 512 || len(v.CreatorName) > 512 {
				return result, invalidCanvasAgentReply()
			}
			seen[v.ID] = true
		}
		result.CanvasVersions = &page
		return result, nil
	case "canvas restore":
		path := project + "/versions/" + o.agentCanvas.versionID + "/restore?" +
			url.Values{"expected_revision": {strconv.FormatUint(o.revision, 10)}}.Encode()
		var change canvasAgentProjectChange
		if problem := c.json(ctx, http.MethodPost, path, nil, "", true, &change, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if !strings.EqualFold(change.ProjectID, o.project) || change.Revision <= o.revision || change.Trashed {
			return result, invalidCanvasAgentReply()
		}
		change.ProjectID = o.project
		result.CanvasProject, result.Status = &change, "succeeded"
		return result, nil
	case "canvas comments":
		var page canvasAgentCommentPage
		if problem := c.json(ctx, http.MethodGet, project+"/comments", nil, "", true, &page, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		if page.Comments == nil || !validCanvasAgentComments(o.project, page.Comments) {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasComments = &page
		return result, nil
	case "canvas comment", "canvas comment-resolve":
		return c.writeCanvasComment(ctx, o, result, project)
	case "canvas edit", "canvas edit-status":
		return c.editCanvas(ctx, o, result, project+"/operations")
	case "canvas upload":
		return c.uploadCanvasAsset(ctx, o, result)
	case "canvas analyze":
		return c.analyzeCanvasSkill(ctx, o, result, project)
	case "canvas run-status":
		path := project + "/nodes/" + url.PathEscape(o.node) + "/runs"
		if p.runID != "" {
			path += "/" + p.runID
		} else {
			path += "?" + url.Values{"request_id": {p.requestID}}.Encode()
		}
		var run canvasNodeRun
		if problem := c.json(ctx, http.MethodGet, path, nil, "", true, &run, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		return c.finishCanvasNodeRun(o, result, &run)
	}
	return c.generateCanvasNode(ctx, o, result, project+"/nodes/"+url.PathEscape(o.node))
}

func (c *client) readCanvasAccess(ctx context.Context, o options, result output, project string) (output, *failure) {
	var access canvasAgentAccess
	if problem := c.json(ctx, http.MethodGet, project+"/access", nil, "", true, &access, http.StatusOK); problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	perms := access.Permissions
	if !strings.EqualFold(access.ProjectID, o.project) || access.Contract != canvasAgentContract || access.Revision == 0 ||
		perms.Read == nil || perms.Edit == nil || perms.Attach == nil || perms.RunMedia == nil || perms.OperationTypes == nil ||
		!validCanvasAgentCodes(perms.RunMedia) || !validCanvasAgentCodes(perms.OperationTypes) {
		return result, invalidCanvasAgentReply()
	}
	for _, denied := range access.Denied {
		if safeCode(denied.Action) == "" || safeCode(denied.Code) == "" {
			return result, invalidCanvasAgentReply()
		}
	}
	access.ProjectID = o.project
	result.CanvasAccess = &access
	return result, nil
}

func validCanvasAgentCodes(values []string) bool {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if !nodePattern.MatchString(value) || len(value) > 64 || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func (c *client) listCanvasAgentProjects(ctx context.Context, o options, result output) (output, *failure) {
	query := make(url.Values)
	if o.workspace != "" {
		query.Set("workspace_id", o.workspace)
	}
	if o.agentCanvas.query != "" {
		query.Set("q", o.agentCanvas.query)
	}
	if o.agentCanvas.cursor != "" {
		query.Set("cursor", o.agentCanvas.cursor)
	}
	path := "/api/v1/cli/projects"
	if len(query) != 0 {
		path += "?" + query.Encode()
	}
	var page canvasAgentProjectPage
	if problem := c.json(ctx, http.MethodGet, path, nil, "", true, &page, http.StatusOK); problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	if page.Items == nil || !validProductionCursor(page.NextCursor) {
		return result, invalidCanvasAgentReply()
	}
	seen := make(map[string]bool, len(page.Items))
	for i := range page.Items {
		item := &page.Items[i]
		item.ProjectID, item.WorkspaceID = strings.ToLower(item.ProjectID), strings.ToLower(item.WorkspaceID)
		if !validUUID(item.ProjectID) || !validUUID(item.WorkspaceID) || seen[item.ProjectID] ||
			(o.workspace != "" && item.WorkspaceID != o.workspace) || len(item.Title) > 2048 {
			return result, invalidCanvasAgentReply()
		}
		seen[item.ProjectID] = true
	}
	result.CanvasProjects = &page
	return result, nil
}

// readCanvasOperations returns the operations array exactly as authored, so
// repeating the command with the same file and revision replays the same bytes.
func readCanvasOperations(path string) (json.RawMessage, *failure) {
	raw, problem := readWorkflowSpec(path, "invalid_canvas_operations")
	if problem != nil {
		return nil, problem
	}
	return parseCanvasOperations(raw)
}

func parseCanvasOperations(raw json.RawMessage) (json.RawMessage, *failure) {
	invalid := fail("invalid_canvas_operations", "Use {\"operations\":[...]} with 1 to 64 operations, each with a unique op_id and a type.")
	fields, ok := mcpFields(raw)
	if !ok || len(fields) != 1 {
		return nil, invalid
	}
	var rows []json.RawMessage
	if json.Unmarshal(fields["operations"], &rows) != nil || len(rows) == 0 || len(rows) > maxCanvasAgentOperations {
		return nil, invalid
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		var op struct {
			OpID string `json:"op_id"`
			Type string `json:"type"`
		}
		if !jsonObject(row) || json.Unmarshal(row, &op) != nil || !nodePattern.MatchString(op.OpID) || seen[op.OpID] ||
			!nodePattern.MatchString(op.Type) || (op.Type == "operation.undo" && len(rows) != 1) {
			return nil, invalid
		}
		seen[op.OpID] = true
	}
	return fields["operations"], nil
}

func (c *client) editCanvas(ctx context.Context, o options, result output, path string) (output, *failure) {
	if o.command == "canvas edit-status" {
		return c.canvasEditReceipt(ctx, o, result, path, nil, true)
	}
	operations, problem := readCanvasOperations(o.spec)
	if problem != nil {
		return result, problem
	}
	return c.canvasEditReceipt(ctx, o, result, path, operations, false)
}

// Keep the exact checked operations in memory through submission and recovery.
func (c *client) canvasEditReceipt(ctx context.Context, o options, result output, path string, operations json.RawMessage, lookup bool) (output, *failure) {
	key := o.production.requestID
	var receipt canvasAgentReceipt
	var body []byte
	if operations != nil {
		body = encodeCanvasEdit(o.revision, operations)
	}
	if lookup {
		if problem := c.json(ctx, http.MethodGet, path+"/"+key, nil, "", true, &receipt, http.StatusOK); problem != nil {
			if operations != nil && problem.Code == "canvas_operation_not_found" {
				return result, storyboardRevisionChanged()
			}
			return result, c.canvasAgentFailure(&result, problem)
		}
	} else if problem := c.json(ctx, http.MethodPost, path, body, key, true, &receipt, http.StatusOK, http.StatusCreated); problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	var expected map[string]bool
	if operations != nil {
		if result.Storyboard != nil && (lookup || receipt.RequestSHA256 != "") && receipt.RequestSHA256 != digest(body) {
			return result, fail("idempotency_conflict", "Cannot verify the same storyboard under this request ID. Inspect the canvas before continuing.")
		}
		var rows []struct {
			OpID string `json:"op_id"`
		}
		_ = json.Unmarshal(operations, &rows)
		expected = make(map[string]bool, len(rows))
		for _, row := range rows {
			expected[row.OpID] = true
		}
		if len(receipt.Results) != len(expected) || receipt.Revision < o.revision {
			return result, invalidCanvasAgentReply()
		}
	}
	if problem := validateCanvasEditReceipt(&receipt, o.project, key, expected); problem != nil {
		return result, problem
	}
	result.CanvasEdit, result.Status = &receipt, "succeeded"
	return result, nil
}

func encodeCanvasEdit(revision uint64, operations json.RawMessage) []byte {
	body, _ := json.Marshal(struct {
		Contract         string          `json:"contract"`
		ExpectedRevision uint64          `json:"expected_revision"`
		Operations       json.RawMessage `json:"operations"`
	}{canvasAgentContract, revision, operations})
	return body
}

func validateCanvasEditReceipt(receipt *canvasAgentReceipt, project, key string, expected map[string]bool) *failure {
	if !strings.EqualFold(receipt.ProjectID, project) || !strings.EqualFold(receipt.OperationID, key) ||
		receipt.Revision == 0 || receipt.Results == nil || (receipt.RequestSHA256 != "" && !validHash(receipt.RequestSHA256)) {
		return invalidCanvasAgentReply()
	}
	seen := make(map[string]bool, len(receipt.Results))
	for _, row := range receipt.Results {
		if !nodePattern.MatchString(row.OpID) || seen[row.OpID] || row.AffectedIDs == nil || (expected != nil && !expected[row.OpID]) {
			return invalidCanvasAgentReply()
		}
		seen[row.OpID] = true
		for _, id := range row.AffectedIDs {
			if !validProductionID(id) {
				return invalidCanvasAgentReply()
			}
		}
	}
	receipt.ProjectID, receipt.OperationID = project, key
	return nil
}

func (c *client) uploadCanvasAsset(ctx context.Context, o options, result output) (output, *failure) {
	return c.uploadCanvasAssetMatching(ctx, o, result, "")
}

func (c *client) uploadCanvasAssetMatching(ctx context.Context, o options, result output, expectedHash string) (output, *failure) {
	mimeType := extensionMIME[strings.ToLower(filepath.Ext(o.file))]
	kind, _, _ := strings.Cut(mimeType, "/")
	limit := int64(maxProductionImageBytes)
	switch kind {
	case "image":
	case "audio":
		limit = maxProductionSpeechBytes
	case "video":
		limit = maxProductionVideoBytes
	default:
		return result, fail("invalid_reference", "Choose a JPEG, PNG, WebP, MP3, M4A, AAC, OGG, WAV, MP4 or MOV file.")
	}
	source := reference{value: &o.file, label: "canvas " + kind, kind: kind}
	if problem := productionLocalReference(&source, ".", limit); problem != nil {
		return result, problem
	}
	if expectedHash != "" && source.hash != expectedHash {
		return result, fail("canvas_tool_input_changed", "The saved tool output has changed. Restore the original file before resuming.")
	}
	staged, problem := c.stageProductionMedia(ctx, &result, source)
	if problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	path, _ := c.productionUploadPath(o.project, staged)
	result.CanvasUpload = &canvasAgentUpload{
		UploadID: strings.ToLower(path[strings.LastIndexByte(path, '/')+1:]), Kind: kind, MediaType: source.mime, SHA256: source.hash,
	}
	result.Path, result.Bytes, result.Status = source.path, source.size, "staged"
	return result, nil
}

func (c *client) generateCanvasNode(ctx context.Context, o options, result output, path string) (output, *failure) {
	p := o.production
	input, problem := readWorkflowSpec(o.spec, "invalid_spec")
	if problem != nil {
		return result, problem
	}
	if input, problem = normalizeCanvasNodeSpec(input); problem != nil {
		return result, problem
	}
	type request struct {
		Contract         string          `json:"contract"`
		ExpectedRevision uint64          `json:"expected_revision"`
		ModelID          string          `json:"model_id"`
		Input            json.RawMessage `json:"input"`
		QuoteID          string          `json:"quote_id,omitempty"`
		Currency         string          `json:"currency,omitempty"`
		MaxUnits         *int64          `json:"max_units,omitempty"`
	}
	body := request{Contract: canvasAgentContract, ExpectedRevision: o.revision, ModelID: o.agentCanvas.model, Input: input}
	if o.command == "canvas quote" {
		payload, _ := json.Marshal(body)
		var quote canvasNodeQuote
		if problem := c.json(ctx, http.MethodPost, path+"/quote", payload, "", true, &quote, http.StatusOK); problem != nil {
			return result, c.canvasAgentFailure(&result, problem)
		}
		quote.QuoteID = strings.ToLower(quote.QuoteID)
		if !strings.EqualFold(quote.ProjectID, o.project) || quote.NodeID != o.node || quote.ModelID != o.agentCanvas.model ||
			!validUUID(quote.QuoteID) || !validCanvasNodeKind(quote.Kind) || !validHash(quote.InputSHA256) ||
			!validBudgetCurrency(quote.Currency) || quote.Revision != o.revision || quote.MaxUnits == nil || *quote.MaxUnits < 0 ||
			quote.ExpiresAt.IsZero() || (len(quote.Price) != 0 && !jsonObject(quote.Price)) {
			return result, invalidCanvasAgentReply()
		}
		quote.ProjectID = o.project
		result.NodeQuote = &quote
		return result, nil
	}
	body.QuoteID, body.Currency, body.MaxUnits = p.quoteID, p.currency, p.budget
	payload, _ := json.Marshal(body)
	var run canvasNodeRun
	if problem := c.json(ctx, http.MethodPost, path+"/runs", payload, p.requestID, true, &run, http.StatusAccepted, http.StatusOK); problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	return c.finishCanvasNodeRun(o, result, &run)
}

func validCanvasNodeKind(kind string) bool {
	return kind == "image" || kind == "audio" || kind == "video" || kind == "speech" || kind == "text"
}

func (c *client) finishCanvasNodeRun(o options, result output, run *canvasNodeRun) (output, *failure) {
	run.RunID, run.TaskID = strings.ToLower(run.RunID), strings.ToLower(run.TaskID)
	if !strings.EqualFold(run.ProjectID, o.project) || run.NodeID != o.node || !validUUID(run.RunID) ||
		(o.production.runID != "" && run.RunID != o.production.runID) || !validCanvasNodeKind(run.Kind) ||
		(run.TaskID != "" && !validUUID(run.TaskID)) || run.AssetIDs == nil || !validProductionStepStatus(run.Status) ||
		(run.RequestSHA256 != "" && !validHash(run.RequestSHA256)) || (run.MaxUnits != nil && *run.MaxUnits < 0) ||
		(run.ChargedUnits != nil && *run.ChargedUnits < 0) || (run.Progress != nil && (*run.Progress < 0 || *run.Progress > 100)) {
		return result, invalidCanvasAgentReply()
	}
	for i, id := range run.AssetIDs {
		if !validUUID(id) {
			return result, invalidCanvasAgentReply()
		}
		run.AssetIDs[i] = strings.ToLower(id)
	}
	run.ProjectID = o.project
	run.ErrorCode, run.BillingStatus = safeCode(run.ErrorCode), safeCode(run.BillingStatus)
	result.NodeRun, result.Status, result.TaskID = run, run.Status, run.TaskID
	if run.Status == "succeeded" && len(run.AssetIDs) == 0 {
		return result, invalidCanvasAgentReply()
	}
	if run.Status == "failed" {
		result.ErrorCode = run.ErrorCode
		return result, fail("canvas_node_run_failed", "Generation on this card failed. Read error_code and the card before starting a new approved attempt.")
	}
	if slices.Contains([]string{"queued", "submitting", "running", "saving", "uncertain"}, run.Status) {
		c.report("card " + o.node + ": " + run.Status)
	}
	return result, nil
}
