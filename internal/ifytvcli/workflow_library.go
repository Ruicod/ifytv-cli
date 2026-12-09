package ifytvcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const maxWorkflowSpecBytes = 8 << 20

func (c *client) workflowCLICommand(ctx context.Context, o options, result output) (output, *failure) {
	l := o.lib
	path := "/api/v1/cli/workflows/" + l.workflow
	var raw json.RawMessage
	var problem *failure
	switch o.command {
	case "workflow list":
		q := url.Values{"scope": {l.scope}, "limit": {strconv.Itoa(l.limit)}}
		if l.query != "" {
			q.Set("q", l.query)
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodGet, "/api/v1/cli/workflows?"+q.Encode(), "", nil, http.StatusOK)
	case "workflow get":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodGet, path, "", nil, http.StatusOK)
	case "workflow create", "workflow update", "workflow versions":
		body, problem := readWorkflowSpecFile(o.spec)
		if problem != nil {
			return result, problem
		}
		method, target, status := http.MethodPost, "/api/v1/cli/workflows", []int{http.StatusCreated}
		if o.command == "workflow update" {
			method, target, status = http.MethodPatch, path, []int{http.StatusOK}
		} else if o.command == "workflow versions" {
			target = path + "/versions"
		}
		raw, problem = c.sendLibraryJSON(ctx, method, target, "application/json", bytes.NewReader(body), status...)
		if problem != nil {
			return result, libraryCLIFailure(o.command, problem)
		}
	case "workflow delete":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodDelete, path, "", nil, http.StatusOK, http.StatusNoContent)
	case "workflow fork":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, path+"/fork", "", nil, http.StatusCreated)
	case "workflow favorite":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, path+"/favorite", "application/json",
			jsonBody(map[string]bool{"favorite": l.favorite == "true"}), http.StatusOK)
	case "workflow publish", "workflow unpublish":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, path+"/"+strings.TrimPrefix(o.command, "workflow "), "", nil, http.StatusOK)
	case "workflow share":
		switch {
		case l.remove != "":
			raw, problem = c.sendLibraryJSON(ctx, http.MethodDelete, path+"/shares/"+l.remove, "", nil, http.StatusOK, http.StatusNoContent)
		case len(l.emails) != 0:
			raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, path+"/shares", "application/json",
				jsonBody(map[string][]string{"emails": l.emails}), http.StatusOK, http.StatusCreated)
		default:
			raw, problem = c.sendLibraryJSON(ctx, http.MethodGet, path+"/shares", "", nil, http.StatusOK)
		}
	case "workflow asset":
		return c.downloadLibraryFile(ctx, result, "/api/v1/cli/workflow-assets/"+o.asset, o.out)
	case "workflow apply":
		return c.applyWorkflow(ctx, o, result)
	}
	if problem != nil {
		return result, libraryCLIFailure(o.command, problem)
	}
	result.Workflow, result.Status = raw, "succeeded"
	return result, nil
}

func readWorkflowSpecFile(path string) ([]byte, *failure) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fail("invalid_spec", "Cannot open the workflow spec file.")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxWorkflowSpecBytes+1))
	if err != nil || len(data) > maxWorkflowSpecBytes || !json.Valid(data) || !jsonObject(bytes.TrimSpace(data)) {
		return nil, fail("invalid_spec", "The workflow spec must be one JSON object of at most 8 MiB.")
	}
	return data, nil
}

// Workflow payload as stored by the site (portable JSON shared with the web).
type workflowPayload struct {
	Nodes []struct {
		Kind     string         `json:"kind"`
		Title    string         `json:"title"`
		Prompt   string         `json:"prompt"`
		Model    string         `json:"model"`
		Assets   map[string]any `json:"assets"`
		Position *struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"position"`
		Size *struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"size"`
	} `json:"nodes"`
	Connections []struct {
		From int `json:"from"`
		To   int `json:"to"`
	} `json:"connections"`
}

type workflowApplySkipped struct {
	Index int    `json:"index"`
	Kind  string `json:"kind"`
	Title string `json:"title,omitempty"`
}

type workflowPendingAsset struct {
	NodeID  string `json:"node_id"`
	AssetID string `json:"asset_id"`
}

type workflowApplyResult struct {
	WorkflowID    string                 `json:"workflow_id"`
	Version       int                    `json:"version,omitempty"`
	NodeIDs       []string               `json:"node_ids"`
	Skipped       []workflowApplySkipped `json:"skipped"`
	Batches       []*canvasAgentReceipt  `json:"batches"`
	Revision      uint64                 `json:"revision"`
	Stages        [][]string             `json:"stages"`
	Dependencies  map[string][]string    `json:"dependencies"`
	PendingAssets []workflowPendingAsset `json:"pending_assets"`
}

const workflowAssetURLPrefix = "/api/v1/workflows/assets/"

func collectWorkflowAssets(value any, found map[string]bool) {
	switch v := value.(type) {
	case string:
		if i := strings.Index(v, workflowAssetURLPrefix); i >= 0 {
			id, _, _ := strings.Cut(v[i+len(workflowAssetURLPrefix):], "?")
			if validWorkflowAssetCLIID(id) {
				found[id] = true
			}
		}
	case []any:
		for _, item := range v {
			collectWorkflowAssets(item, found)
		}
	case map[string]any:
		for _, item := range v {
			collectWorkflowAssets(item, found)
		}
	}
}

// chunkKey derives a stable UUID for one operation batch of an apply request,
// so retrying the same --request-id replays the batches already applied.
func chunkKey(requestID string, chunk int) string {
	if chunk == 0 {
		return requestID
	}
	sum := sha256.Sum256([]byte(requestID + ":workflow-apply:" + strconv.Itoa(chunk)))
	b := sum[:16]
	b[6], b[8] = b[6]&0x0f|0x50, b[8]&0x3f|0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// planWorkflow builds operations and the generation order. Skill cards are not
// canvas cards: they are skipped, and links through them become direct links.
// All cards are created before any link, so a link never precedes its card.
func planWorkflow(payload workflowPayload, requestID string, dx, dy float64) ([]map[string]any, workflowApplyResult, *failure) {
	var plan workflowApplyResult
	prefix := "wf-" + strings.ReplaceAll(requestID, "-", "")[:12] + "-"
	ids := make([]string, len(payload.Nodes))
	var ops []map[string]any
	for i, node := range payload.Nodes {
		switch node.Kind {
		case "text", "image", "video", "audio":
		default:
			plan.Skipped = append(plan.Skipped, workflowApplySkipped{Index: i, Kind: node.Kind, Title: node.Title})
			continue
		}
		ids[i] = prefix + strconv.Itoa(i)
		op := map[string]any{"op_id": "n" + strconv.Itoa(i), "type": "node.create", "node_id": ids[i], "kind": node.Kind}
		if node.Title != "" {
			op["title"] = node.Title
		}
		if node.Prompt != "" {
			op["prompt"] = node.Prompt
			if node.Kind == "text" {
				op["text"] = node.Prompt
			}
		}
		if node.Model != "" {
			op["settings"] = map[string]any{"model": node.Model}
		}
		x, y := dx+float64(i%4)*420, dy+float64(i/4)*360
		if p := node.Position; p != nil {
			x, y = dx+p.X, dy+p.Y
		}
		op["position"] = map[string]float64{"x": x, "y": y}
		if s := node.Size; s != nil && s.Width >= 1 && s.Height >= 1 {
			op["size"] = map[string]float64{"width": s.Width, "height": s.Height}
		}
		ops = append(ops, op)
		plan.NodeIDs = append(plan.NodeIDs, ids[i])
		found := map[string]bool{}
		collectWorkflowAssets(node.Assets, found)
		for id := range found {
			plan.PendingAssets = append(plan.PendingAssets, workflowPendingAsset{NodeID: ids[i], AssetID: id})
		}
	}
	if len(plan.NodeIDs) == 0 {
		return nil, plan, fail("invalid_workflow", "The workflow has no text, image, video or audio cards to place.")
	}
	parents := make([][]int, len(payload.Nodes))
	for _, link := range payload.Connections {
		if link.From < 0 || link.To < 0 || link.From >= len(payload.Nodes) || link.To >= len(payload.Nodes) || link.From == link.To {
			return nil, plan, fail("invalid_workflow", "The workflow has a link to a missing card.")
		}
		parents[link.To] = append(parents[link.To], link.From)
	}
	// Executable ancestors, passing through skipped cards.
	plan.Dependencies = map[string][]string{}
	var deps func(i int, seen map[int]bool, out map[string]bool)
	deps = func(i int, seen map[int]bool, out map[string]bool) {
		for _, p := range parents[i] {
			if seen[p] {
				continue
			}
			seen[p] = true
			if ids[p] != "" {
				out[ids[p]] = true
			} else {
				deps(p, seen, out)
			}
		}
	}
	for i, id := range ids {
		if id == "" {
			continue
		}
		out := map[string]bool{}
		deps(i, map[int]bool{i: true}, out)
		list := []string{}
		for _, other := range ids {
			if out[other] {
				list = append(list, other)
			}
		}
		plan.Dependencies[id] = list
		// Links through a skipped skill card become direct links on the canvas.
		for _, source := range list {
			n := strconv.Itoa(len(ops))
			ops = append(ops, map[string]any{"op_id": "c" + n, "type": "connection.create", "connection_id": prefix + "c" + n,
				"source_node_id": source, "target_node_id": id})
		}
	}
	done := map[string]bool{}
	for len(done) < len(plan.NodeIDs) {
		var stage []string
		for _, id := range plan.NodeIDs {
			if done[id] {
				continue
			}
			ready := true
			for _, dep := range plan.Dependencies[id] {
				ready = ready && done[dep]
			}
			if ready {
				stage = append(stage, id)
			}
		}
		if len(stage) == 0 {
			return nil, plan, fail("invalid_workflow", "The workflow links form a cycle.")
		}
		for _, id := range stage {
			done[id] = true
		}
		plan.Stages = append(plan.Stages, stage)
	}
	if plan.Skipped == nil {
		plan.Skipped = []workflowApplySkipped{}
	}
	if plan.PendingAssets == nil {
		plan.PendingAssets = []workflowPendingAsset{}
	}
	return ops, plan, nil
}

// applyWorkflow places a workflow's cards and links on a cloud canvas with
// ordinary canvas operations, then returns the order to generate them in.
// Batches of at most 64 operations are not atomic together; retrying with the
// same --request-id replays the batches the site already applied.
func (c *client) applyWorkflow(ctx context.Context, o options, result output) (output, *failure) {
	var item struct {
		ID            string           `json:"id"`
		Version       int              `json:"version"`
		LegacyVersion int              `json:"current_version"`
		Payload       *workflowPayload `json:"payload"`
	}
	path := "/api/v1/cli/workflows/" + o.lib.workflow + "/use"
	if problem := c.json(ctx, http.MethodPost, path, nil, o.production.requestID, true, &item, http.StatusOK); problem != nil {
		return result, libraryCLIFailure(o.command, problem)
	}
	if item.ID != o.lib.workflow || item.Payload == nil {
		return result, fail("invalid_response", "The site did not return the requested workflow.")
	}
	ops, plan, problem := planWorkflow(*item.Payload, o.production.requestID, o.lib.x, o.lib.y)
	if problem != nil {
		return result, problem
	}
	plan.WorkflowID, plan.Version = item.ID, item.Version
	if plan.Version == 0 {
		plan.Version = item.LegacyVersion
	}
	project := "/api/v1/cli/projects/" + o.project
	revision := o.revision
	for chunk := 0; chunk*maxCanvasAgentBatch < len(ops); chunk++ {
		end := min((chunk+1)*maxCanvasAgentBatch, len(ops))
		receipt, problem := c.postCanvasBatch(ctx, project, revision, chunkKey(o.production.requestID, chunk), ops[chunk*maxCanvasAgentBatch:end])
		if problem != nil {
			result.WorkflowApply = &plan
			if chunk > 0 {
				problem.Message += fmt.Sprintf(" %d of %d batches were applied; retry with the same --request-id.", chunk, (len(ops)+maxCanvasAgentBatch-1)/maxCanvasAgentBatch)
			}
			return c.canvasFailureResult(result, problem)
		}
		plan.Batches = append(plan.Batches, receipt)
		revision = receipt.Revision
	}
	plan.Revision = revision
	result.WorkflowApply, result.RequestID, result.Status = &plan, o.production.requestID, "succeeded"
	return result, nil
}

const maxCanvasAgentBatch = 64
