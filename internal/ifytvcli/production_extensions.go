package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

type planPreflight struct {
	ProjectID      string           `json:"project_id"`
	Workflow       string           `json:"workflow,omitempty"`
	CanvasPhase    string           `json:"canvas_phase,omitempty"`
	Valid          *bool            `json:"valid"`
	Errors         []preflightIssue `json:"errors"`
	CatalogVersion json.RawMessage  `json:"catalog_version,omitempty"`
}

type preflightIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

func (i preflightIssue) valid() bool {
	return validProductionText(i.Path, 512) && safeCode(i.Code) != "" &&
		(i.Message == "" || validProductionText(i.Message, 2048))
}

func (p planPreflight) allowsBlockedSave() bool {
	if p.Workflow != productionplan.CanvasNativeWorkflow || p.CanvasPhase != productionplan.CanvasProduction || len(p.Errors) == 0 {
		return false
	}
	for _, issue := range p.Errors {
		switch issue.Code {
		case "model_not_available", "voice_not_available", "publish_not_available", "capability_catalog_unavailable":
		default:
			return false
		}
	}
	return true
}

type productionRunEdit struct {
	Run              productionRun `json:"run"`
	InvalidatedSteps []string      `json:"invalidated_steps"`
	ReusedSteps      []string      `json:"reused_steps"`
}

type productionEditChange struct {
	Operation string          `json:"op"`
	TargetID  string          `json:"target_id"`
	Value     json.RawMessage `json:"value"`
}

type productionReviewRequest struct {
	AssetID      string            `json:"asset_id"`
	TimelineHash string            `json:"timeline_hash"`
	CheckTypes   []string          `json:"check_types"`
	Lines        []json.RawMessage `json:"lines,omitempty"`
}

type productionReview struct {
	ProjectID    string                 `json:"project_id"`
	RunID        string                 `json:"run_id"`
	CheckID      string                 `json:"check_id"`
	AssetID      string                 `json:"asset_id"`
	TimelineHash string                 `json:"timeline_hash"`
	Status       string                 `json:"status"`
	Items        []productionReviewItem `json:"items"`
}

type productionReviewItem struct {
	Type     string   `json:"type"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason,omitempty"`
	ShotID   string   `json:"shot_id,omitempty"`
	LineID   string   `json:"line_id,omitempty"`
	Evidence []string `json:"evidence_asset_ids"`
}

type productionRender struct {
	ProjectID    string `json:"project_id"`
	RunID        string `json:"run_id"`
	RenderID     string `json:"render_id"`
	AssetID      string `json:"asset_id,omitempty"`
	TimelineHash string `json:"timeline_hash"`
	Status       string `json:"status"`
	ErrorCode    string `json:"error_code,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
}

func readWorkflowSpec(path, invalidCode string) (json.RawMessage, *failure) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fail("spec_unreadable", "Cannot open the JSON file supplied with --spec.")
	}
	if !info.Mode().IsRegular() || info.Size() > maxJSONBytes+3 {
		return nil, fail(invalidCode, "Supply a regular UTF-8 JSON object of at most 4 MiB.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("spec_unreadable", "Cannot open the JSON file supplied with --spec.")
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxJSONBytes+3 {
		return nil, fail(invalidCode, "Supply a regular UTF-8 JSON object of at most 4 MiB.")
	}
	body, err := io.ReadAll(io.LimitReader(f, maxJSONBytes+4))
	body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
	if err != nil || len(body) > maxJSONBytes || !utf8.Valid(body) {
		return nil, fail(invalidCode, "Supply a regular UTF-8 JSON object of at most 4 MiB.")
	}
	body = bytes.TrimSpace(body)
	if !jsonObject(body) || !json.Valid(body) {
		return nil, fail(invalidCode, "Supply a regular UTF-8 JSON object of at most 4 MiB.")
	}
	return body, nil
}

func readEpisodePlan(path string) (productionplan.Summary, json.RawMessage, *failure) {
	body, problem := readWorkflowSpec(path, "invalid_episode_plan")
	if problem != nil {
		return productionplan.Summary{}, nil, problem
	}
	summary, err := productionplan.Validate(body)
	if err != nil {
		return summary, nil, fail("invalid_episode_plan", err.Error())
	}
	return summary, body, nil
}

func productionPlanIdentity(raw []byte) (productionplan.Summary, *failure) {
	var header productionplan.Summary
	if json.Unmarshal(raw, &header) != nil || !validUUID(header.EpisodeID) || header.PlanVersion == 0 {
		return header, fail("invalid_episode_plan", "Use an episode UUID and positive plan_version.")
	}
	header.EpisodeID = strings.ToLower(header.EpisodeID)
	if !productionplan.ValidCanvasWorkflow(header.Workflow, header.CanvasPhase) {
		return header, fail("invalid_episode_plan", "Use canvas-native-v1 with canvas_phase draft or production, or omit both fields.")
	}
	return header, nil
}

func validateEpisodePlan(ctx context.Context, c *client, o options) (output, *failure) {
	var result output
	if c != nil {
		c.addCanvasLocation(&result, o.project, "")
		if problem := c.requireProductionDevice(o); problem != nil {
			return result, problem
		}
		c = c.productionClient()
	}
	summary, raw, problem := readEpisodePlan(o.spec)
	if problem != nil {
		return result, problem
	}
	result.EpisodePlan = &summary
	if c == nil {
		result.Status = "ready"
		return result, nil
	}
	problem = c.preflightEpisodePlan(ctx, &result, o.project, summary, raw, false)
	if problem != nil {
		return result, problem
	}
	result.Status = "ready"
	return result, nil
}

func (c *client) preflightEpisodePlan(ctx context.Context, result *output, project string, summary productionplan.Summary, raw json.RawMessage, savingPlan bool) *failure {
	body, _ := json.Marshal(struct {
		Plan json.RawMessage `json:"plan"`
	}{raw})
	var report planPreflight
	problem := c.json(ctx, http.MethodPost, productionRunsPath(project)+"/validate", body, "", true, &report, http.StatusOK)
	if problem != nil {
		return c.workflowFailure(result, problem)
	}
	report.ProjectID = strings.ToLower(report.ProjectID)
	if report.ProjectID != project || report.Valid == nil || report.Errors == nil ||
		(*report.Valid != (len(report.Errors) == 0)) ||
		(len(report.CatalogVersion) != 0 && !validCapabilityVersion(report.CatalogVersion)) {
		return invalidProductionRunReply()
	}
	if summary.Workflow != "" && (report.Workflow != summary.Workflow || report.CanvasPhase != summary.CanvasPhase) {
		return canvasWorkflowUnavailable()
	}
	for _, issue := range report.Errors {
		if !issue.valid() {
			return invalidProductionRunReply()
		}
	}
	result.EpisodePreflight = &report
	if !*report.Valid && !(savingPlan && report.allowsBlockedSave()) {
		return fail("invalid_episode_plan", "The site rejected one or more plan fields. See episode_preflight.errors.")
	}
	return nil
}

func (c *client) workflowFailure(result *output, problem *failure) *failure {
	c.addProjectConsent(result, problem)
	if problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error" {
		problem.Code = "episode_orchestration_unavailable"
		problem.Message = "The site has not exposed this cloud episode operation. Keep the original project and request IDs."
	}
	return problem
}

func (c *client) reviseEpisode(ctx context.Context, o options) (output, *failure) {
	p := o.production
	result := output{RequestID: p.requestID}
	c.addCanvasLocation(&result, o.project, "")
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	raw, problem := readWorkflowSpec(o.spec, "invalid_episode_edit")
	if problem != nil {
		return result, problem
	}
	var source struct {
		Changes []productionEditChange `json:"changes"`
	}
	if json.Unmarshal(raw, &source) != nil || !validEpisodeChanges(source.Changes) {
		return result, fail("invalid_episode_edit", "Use changes with a supported op, stable target_id and value.")
	}
	body, _ := json.Marshal(struct {
		Revision uint64                 `json:"expected_revision"`
		PlanHash string                 `json:"base_plan_hash"`
		Changes  []productionEditChange `json:"changes"`
	}{o.revision, p.planHash, source.Changes})
	var edit productionRunEdit
	c = c.productionClient()
	basePath := productionRunsPath(o.project)
	base, problem := c.readProductionRun(ctx, basePath, productionRunIdentity{projectID: o.project, runID: p.runID, planHash: p.planHash}, "")
	if problem != nil {
		return result, c.workflowFailure(&result, problem)
	}
	path := basePath + "/" + p.runID + "/edits"
	if problem := c.json(ctx, http.MethodPatch, path, body, p.requestID, true, &edit, http.StatusOK, http.StatusCreated); problem != nil {
		return result, c.workflowFailure(&result, problem)
	}
	if !edit.Run.validate(productionRunIdentity{
		projectID: o.project, episodeID: base.EpisodeID, workflow: base.Workflow, canvasPhase: base.CanvasPhase,
	}) ||
		(base.CanvasLayout != nil && edit.Run.CanvasLayout.PublishNodeID != base.CanvasLayout.PublishNodeID) ||
		edit.Run.PlanVersion <= base.PlanVersion || edit.Run.Revision <= o.revision || edit.Run.Status != "planned" ||
		edit.Run.PlanHash == p.planHash || !validStepPartition(edit.InvalidatedSteps, edit.ReusedSteps) {
		return result, invalidProductionRunReply()
	}
	c.addProductionRun(&result, &edit.Run)
	result.EpisodeEdit = &edit
	return result, nil
}

func validEpisodeChanges(changes []productionEditChange) bool {
	if len(changes) == 0 || len(changes) > 512 {
		return false
	}
	for _, change := range changes {
		switch change.Operation {
		case "patch_shot", "select_asset", "attach_baseline":
		default:
			return false
		}
		validTarget := nodePattern.MatchString(change.TargetID)
		if change.Operation == "attach_baseline" {
			validTarget = productionplan.ValidEntityID(change.TargetID)
		}
		if !validTarget || len(change.Value) == 0 || bytes.Equal(change.Value, []byte("null")) {
			return false
		}
	}
	return true
}

func validStepPartition(invalidated, reused []string) bool {
	if invalidated == nil || reused == nil {
		return false
	}
	seen := make(map[string]bool)
	for _, list := range [][]string{invalidated, reused} {
		for _, id := range list {
			if !nodePattern.MatchString(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return true
}

func (c *client) reviewEpisode(ctx context.Context, o options) (output, *failure) {
	p := o.production
	result := output{RequestID: p.requestID}
	c.addCanvasLocation(&result, o.project, "")
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	path := productionRunsPath(o.project) + "/" + p.runID + "/checks"
	method := http.MethodGet
	var body []byte
	var request productionReviewRequest
	if o.reviewID != "" {
		path += "/" + o.reviewID
	} else {
		method = http.MethodPost
		raw, problem := readWorkflowSpec(o.spec, "invalid_episode_review")
		if problem != nil {
			return result, problem
		}
		if json.Unmarshal(raw, &request) != nil || !validUUID(request.AssetID) ||
			!validHash(request.TimelineHash) || len(request.CheckTypes) == 0 || len(request.CheckTypes) > 5 {
			return result, fail("invalid_episode_review", "Use asset_id, timeline_hash and one or more supported check_types.")
		}
		seen := make(map[string]bool)
		for _, kind := range request.CheckTypes {
			if !validReviewKind(kind) || seen[kind] {
				return result, fail("invalid_episode_review", "Use distinct decode, captions, alignment, lipsync or voice checks.")
			}
			seen[kind] = true
		}
		body, _ = json.Marshal(request)
	}
	var check productionReview
	if problem := c.json(ctx, method, path, body, p.requestID, true, &check, http.StatusOK, http.StatusCreated, http.StatusAccepted); problem != nil {
		return result, c.workflowFailure(&result, problem)
	}
	if !check.validate(o.project, p.runID, o.reviewID) ||
		(request.AssetID != "" && (!strings.EqualFold(check.AssetID, request.AssetID) ||
			!strings.EqualFold(check.TimelineHash, request.TimelineHash))) {
		return result, invalidProductionRunReply()
	}
	result.EpisodeReview, result.Status = &check, check.Status
	return result, nil
}

func validReviewKind(kind string) bool {
	switch kind {
	case "decode", "captions", "alignment", "lipsync", "voice":
		return true
	}
	return false
}

func (c *client) readEpisodeRender(ctx context.Context, o options) (output, *failure) {
	var result output
	c.addCanvasLocation(&result, o.project, "")
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	path := productionRunsPath(o.project) + "/" + o.production.runID + "/renders/" + o.renderID
	var render productionRender
	if problem := c.json(ctx, http.MethodGet, path, nil, "", true, &render, http.StatusOK); problem != nil {
		return result, c.workflowFailure(&result, problem)
	}
	render.ProjectID, render.RunID, render.RenderID = strings.ToLower(render.ProjectID), strings.ToLower(render.RunID), strings.ToLower(render.RenderID)
	render.AssetID, render.TimelineHash = strings.ToLower(render.AssetID), strings.ToLower(render.TimelineHash)
	if render.ProjectID != o.project || render.RunID != o.production.runID || render.RenderID != o.renderID ||
		!validHash(render.TimelineHash) || !validProductionJobStatus(render.Status) || render.DurationMS < 0 ||
		(render.AssetID != "" && !validUUID(render.AssetID)) ||
		(render.Status == "succeeded" && render.AssetID == "") ||
		(render.SHA256 != "" && !validHash(render.SHA256)) ||
		(render.ErrorCode != "" && safeCode(render.ErrorCode) == "") {
		return result, invalidProductionRunReply()
	}
	result.AssetID, result.EpisodeRender, result.Status = render.AssetID, &render, render.Status
	return result, nil
}

func validProductionJobStatus(status string) bool {
	switch status {
	case "queued", "submitting", "running", "saving", "succeeded", "failed", "canceled", "uncertain":
		return true
	}
	return false
}

func (r *productionReview) validate(project, run, check string) bool {
	r.ProjectID, r.RunID, r.CheckID = strings.ToLower(r.ProjectID), strings.ToLower(r.RunID), strings.ToLower(r.CheckID)
	r.AssetID, r.TimelineHash = strings.ToLower(r.AssetID), strings.ToLower(r.TimelineHash)
	if r.ProjectID != project || r.RunID != run || !validUUID(r.CheckID) ||
		(check != "" && check != r.CheckID) || !validUUID(r.AssetID) || !validHash(r.TimelineHash) || r.Items == nil {
		return false
	}
	if !validProductionJobStatus(r.Status) {
		return false
	}
	for _, item := range r.Items {
		if !validReviewKind(item.Type) || (item.Status != "pass" && item.Status != "fail" && item.Status != "unverified") ||
			(item.ShotID != "" && !nodePattern.MatchString(item.ShotID)) ||
			(item.LineID != "" && !validProductionID(item.LineID)) ||
			(item.Reason != "" && !validProductionText(item.Reason, 2048)) || item.Evidence == nil {
			return false
		}
		for _, id := range item.Evidence {
			if !validUUID(id) {
				return false
			}
		}
	}
	return true
}
