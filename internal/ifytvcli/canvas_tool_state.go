package ifytvcli

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

type canvasToolUpload struct {
	Path      string `json:"path,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Entry     string `json:"entry,omitempty"`
	Extension string `json:"extension,omitempty"`
}

type canvasToolPendingCard struct {
	OpID string         `json:"op_id"`
	Card canvasToolCard `json:"card"`
}

type canvasToolBatch struct {
	Operations []map[string]any            `json:"operations,omitempty"`
	Uploads    map[string]canvasToolUpload `json:"uploads,omitempty"`
	Cards      []canvasToolPendingCard     `json:"cards,omitempty"`
	Request    []byte                      `json:"request,omitempty"`
	Receipt    *canvasAgentReceipt         `json:"receipt,omitempty"`
}

type canvasToolState struct {
	Version       int               `json:"version"`
	IntentHash    string            `json:"intent_sha256"`
	ProjectID     string            `json:"project_id,omitempty"`
	WorkspaceID   string            `json:"workspace_id,omitempty"`
	WorkspaceKind string            `json:"workspace_kind,omitempty"`
	ArchiveSHA256 string            `json:"archive_sha256,omitempty"`
	Result        *canvasToolResult `json:"result,omitempty"`
	Batches       []canvasToolBatch `json:"batches,omitempty"`
	SelectNode    string            `json:"select_node,omitempty"`
	Pending       []byte            `json:"pending,omitempty"`
}

const canvasToolStateWriteError = "Cannot save the canvas tool requests. Restore access to the local state and retry the same command."

func canvasToolIntent(o options) string {
	paths := make([]string, len(o.tool.ins))
	for i, input := range o.tool.ins {
		paths[i] = absPath(input)
	}
	var out string
	if o.out != "" {
		out = absPath(o.out)
	}
	raw, _ := json.Marshal(struct {
		Tool, Project, Node, Asset, Out string
		Revision                        uint64
		Inputs                          []string
		Flags                           map[string]string
	}{o.tool.name, o.project, o.node, o.asset, out, o.revision, paths, o.tool.intentFlags})
	return digest(raw)
}

func (f *stateFile) loadCanvasTool() (*canvasToolState, *failure) {
	file, err := openStateRecord(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, stateAccessFailure(err, "state_unavailable", "Cannot open the saved canvas tool requests.")
	}
	defer file.Close()
	// The plan may include the text of a whole web archive.
	const limit = 3 * maxArchiveIndexSize
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	var state canvasToolState
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &state) != nil ||
		state.Version != 1 || !validHash(state.IntentHash) {
		return nil, corruptState()
	}
	if state.Result == nil {
		if !validHash(state.ArchiveSHA256) || state.ProjectID != "" || len(state.Batches) != 0 || len(state.Pending) != 0 {
			return nil, corruptState()
		}
		return &state, nil
	}
	if !validUUID(state.ProjectID) || len(state.Batches) == 0 || len(state.Result.Edits) > len(state.Batches) ||
		(len(state.Result.Edits) == len(state.Batches) && len(state.Pending) != 0) ||
		(state.Result.Archive != nil && !validHash(state.ArchiveSHA256)) {
		return nil, corruptState()
	}
	if state.Result.Archive != nil {
		for index, edit := range state.Result.Edits {
			batch := state.Batches[index]
			if batch.Receipt == nil || !jsonObject(batch.Request) || batch.Receipt.OperationID != edit.RequestID || batch.Receipt.Revision != edit.Revision ||
				(batch.Receipt.RequestSHA256 != "" && batch.Receipt.RequestSHA256 != digest(batch.Request)) {
				return nil, corruptState()
			}
		}
	}
	return &state, nil
}

func canvasToolFileHash(name string) (string, *failure) {
	file, err := os.Open(name)
	if err != nil {
		return "", fail("unreadable_reference", "Cannot open the original tool file. Restore it before resuming.")
	}
	defer file.Close()
	return hashCanvasToolInput(file)
}

func hashCanvasToolInput(file *os.File) (string, *failure) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fail("unreadable_reference", "The tool file must be a readable local file.")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fail("unreadable_reference", "Cannot read the original tool file.")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (c *client) runCloudCanvasTool(ctx context.Context, o options, result output) (output, *failure) {
	if o.production.requestID == "" {
		var err error
		o.production.requestID, err = newKey()
		if err != nil {
			return result, fail("state_unavailable", "Cannot generate a request ID.")
		}
	}
	key := o.production.requestID
	result.RequestID = key
	scope := digest([]byte(c.base.String() + "\x00" + c.runScope))
	file, problem := lockState(ctx, "canvas-tools", scope, digest([]byte(key)))
	if problem != nil {
		return result, problem
	}
	defer file.unlock()
	state, problem := file.loadCanvasTool()
	if problem != nil {
		return result, problem
	}
	intent := canvasToolIntent(o)
	if state != nil && state.IntentHash != intent {
		return result, fail("idempotency_conflict", "This request ID belongs to another canvas tool invocation. Retry the original arguments and files.")
	}
	if o.tool.restageExpired && (state == nil || state.Result == nil ||
		len(state.Result.Edits) < len(state.Batches) && len(state.Pending) == 0) {
		return result, fail("canvas_tool_no_pending_batch", "There is no saved pending batch to restage. Retry the original command.")
	}
	var archive *os.File
	var archiveHash string
	if o.tool.name == "import" {
		var err error
		archive, err = os.Open(o.tool.ins[0])
		if err != nil {
			return result, fail("unreadable_reference", "Cannot open the original ZIP. Restore it before resuming.")
		}
		defer archive.Close()
		archiveHash, problem = hashCanvasToolInput(archive)
		if problem != nil {
			return result, problem
		}
		if state == nil {
			// Reserve the request before --run can create a project. The existing
			// run record persists the create key across an ambiguous reply.
			state = &canvasToolState{Version: 1, IntentHash: intent, ArchiveSHA256: archiveHash}
			if problem := file.writeJSON(state, canvasToolStateWriteError); problem != nil {
				return result, problem
			}
		} else if archiveHash != state.ArchiveSHA256 {
			return result, fail("canvas_tool_input_changed", "The saved ZIP has changed. Restore the original archive before resuming.")
		}
	}
	var entries map[string]*zip.File
	if state == nil || state.Result == nil {
		if o.tool.name == "import" {
			result, state, entries, problem = c.prepareCanvasImport(ctx, o, result, archive)
		} else {
			result, state, problem = c.prepareCanvasTool(ctx, o, result)
		}
		result.RequestID = key
		if problem != nil {
			return result, problem
		}
		state.Version, state.IntentHash = 1, intent
		state.ArchiveSHA256 = archiveHash
		state.WorkspaceID, state.WorkspaceKind = result.WorkspaceID, result.WorkspaceKind
		if problem := file.writeJSON(state, canvasToolStateWriteError); problem != nil {
			return result, problem
		}
	}
	o.project = state.ProjectID
	result.CanvasTool, result.Path, result.Run = state.Result, o.out, o.run
	result.WorkspaceID, result.WorkspaceKind = state.WorkspaceID, state.WorkspaceKind
	c.addCanvasLocation(&result, o.project, state.Result.SourceNodeID)
	if problem := c.finishCanvasToolEdits(ctx, o, file, state, archive, entries); problem != nil {
		batch := len(state.Result.Edits)
		if batch > 0 {
			result.Status = "partial"
		}
		if len(state.Pending) != 0 && batch < len(state.Batches) {
			state.Result.Edits = append(state.Result.Edits, canvasToolEdit{
				RequestID: derivedKey(key, batch), Ops: len(state.Batches[batch].Operations),
			})
		}
		return c.canvasFailureResult(result, problem)
	}
	if len(state.Result.Cards) > 0 {
		c.addCanvasLocation(&result, o.project, state.Result.Cards[0].NodeID)
	}
	if state.Result.Archive != nil && len(state.Result.Skipped) > 0 {
		result.Status = "partial"
		return result, fail("canvas_import_incomplete", "Imported the supported content. The archive was not fully restored: "+state.Result.Skipped[0]+". See canvas_tool.skipped for details.")
	}
	result.Status = "succeeded"
	return result, nil
}

func (c *client) finishCanvasToolEdits(ctx context.Context, o options, file *stateFile, state *canvasToolState, archive *os.File, entries map[string]*zip.File) *failure {
	path := "/api/v1/cli/projects/" + o.project + "/operations"
	for index := len(state.Result.Edits); index < len(state.Batches); index++ {
		batch := &state.Batches[index]
		key := derivedKey(o.production.requestID, index)
		var receipt *canvasAgentReceipt
		for attempt := 0; attempt < 2; attempt++ {
			replay := len(state.Pending) != 0
			if !replay {
				if o.revision != 0 && archive != nil && len(batch.Uploads) > 0 && (index > 0 || entries == nil) {
					snapshot, problem := c.readCanvasSnapshot(ctx, o.project)
					if problem != nil {
						return problem
					}
					if snapshot.Revision != state.Result.Revision {
						return fail("canvas_revision_changed", "The canvas changed after the saved import revision. Review the applied batches before continuing.")
					}
				}
				if len(batch.Uploads) > 0 && archive != nil && entries == nil {
					var problem *failure
					_, entries, problem = readWebArchive(archive)
					if problem != nil {
						return problem
					}
				}
				operations, problem := c.prepareCanvasToolBatch(ctx, o, batch, entries)
				if problem != nil {
					return problem
				}
				state.Pending = encodeCanvasEdit(state.Result.Revision, operations)
				if problem := file.writeJSON(state, canvasToolStateWriteError); problem != nil {
					state.Pending = nil
					return problem
				}
			}
			var missingUpload bool
			var problem *failure
			receipt, missingUpload, problem = c.submitCanvasToolBatch(ctx, o.project, path, key, state.Pending, state.Result.Revision, batch, replay)
			if problem == nil {
				break
			}
			if !missingUpload || len(batch.Uploads) == 0 {
				return problem
			}
			// The old body and key were tried together after checking for a receipt.
			// Any later receipt under that key still takes precedence on the server.
			if attempt > 0 || !o.tool.restageExpired {
				problem.Message += " Inspect the original cards and revision. To restage the original files, retry with --restage-expired."
				return problem
			}
			state.Pending = nil
		}
		completed := canvasToolBatch{}
		if archive != nil {
			completed.Request, completed.Receipt = state.Pending, receipt
		}
		if problem := state.completeCanvasToolBatch(batch, key, receipt); problem != nil {
			return problem
		}
		state.Batches[index] = completed
		if problem := file.writeJSON(state, canvasToolStateWriteError); problem != nil {
			return problem
		}
	}
	return nil
}

func (c *client) prepareCanvasToolBatch(ctx context.Context, o options, batch *canvasToolBatch, entries map[string]*zip.File) (json.RawMessage, *failure) {
	operations := make([]map[string]any, 0, len(batch.Operations))
	for _, op := range batch.Operations {
		opID, _ := op["op_id"].(string)
		upload, ok := batch.Uploads[opID]
		if ok {
			id, problem := c.stageCanvasToolUpload(ctx, o, upload, entries)
			if problem != nil {
				return nil, problem
			}
			copy := make(map[string]any, len(op)+1)
			for key, value := range op {
				copy[key] = value
			}
			copy["upload_id"] = id
			op = copy
		}
		operations = append(operations, op)
	}
	raw, err := json.Marshal(operations)
	if err != nil {
		return nil, fail("invalid_spec", "Cannot encode the saved canvas edit batch.")
	}
	return raw, nil
}

func (c *client) stageCanvasToolUpload(ctx context.Context, o options, upload canvasToolUpload, entries map[string]*zip.File) (string, *failure) {
	src := upload.Path
	if upload.Entry != "" {
		entry := entries[upload.Entry]
		if entry == nil || extensionMIME[upload.Extension] == "" {
			return "", corruptState()
		}
		dir, err := os.MkdirTemp("", "ifytv-import-")
		if err != nil {
			return "", fail("output_unwritable", "Cannot create a temporary directory for the archive asset.")
		}
		defer os.RemoveAll(dir)
		src = filepath.Join(dir, "media"+upload.Extension)
		if problem := extractZipEntry(entry, src); problem != nil {
			return "", problem
		}
	}
	uo := options{command: "canvas upload", project: o.project, file: src, authorizationID: o.authorizationID}
	staged, problem := c.uploadCanvasAssetMatching(ctx, uo, output{ProjectID: o.project}, upload.SHA256)
	if problem != nil {
		return "", problem
	}
	return staged.CanvasUpload.UploadID, nil
}

func (c *client) submitCanvasToolBatch(ctx context.Context, project, path, key string, body []byte, revision uint64, batch *canvasToolBatch, replay bool) (*canvasAgentReceipt, bool, *failure) {
	var receipt canvasAgentReceipt
	var problem *failure
	if replay {
		problem = c.json(ctx, http.MethodGet, path+"/"+key, nil, "", true, &receipt, http.StatusOK)
		if problem != nil && problem.Code != "canvas_operation_not_found" {
			return nil, false, problem
		}
	}
	recovered := replay && problem == nil
	if !recovered {
		problem = c.json(ctx, http.MethodPost, path, body, key, true, &receipt, http.StatusOK, http.StatusCreated)
		if problem != nil {
			// The current operation API uses task_not_found for an expired staging ID.
			// Limit that broad code to exact replays with a confirmed missing receipt.
			missingUpload := replay && (problem.HTTPStatus == http.StatusGone && problem.Code == "canvas_reference_expired" ||
				problem.HTTPStatus == http.StatusNotFound && problem.Code == "task_not_found")
			return nil, missingUpload, problem
		}
	}
	if (recovered || receipt.RequestSHA256 != "") && receipt.RequestSHA256 != digest(body) {
		return nil, false, fail("idempotency_conflict", "The site has a different edit under this request ID. Inspect the canvas before continuing.")
	}
	if len(receipt.Results) != len(batch.Operations) || receipt.Revision < revision {
		return nil, false, invalidCanvasAgentReply()
	}
	expected := make(map[string]bool, len(batch.Operations))
	for _, op := range batch.Operations {
		id, _ := op["op_id"].(string)
		expected[id] = true
	}
	if problem := validateCanvasEditReceipt(&receipt, project, key, expected); problem != nil {
		return nil, false, problem
	}
	return &receipt, false, nil
}

func (state *canvasToolState) completeCanvasToolBatch(batch *canvasToolBatch, key string, receipt *canvasAgentReceipt) *failure {
	if len(batch.Cards) > 0 {
		var request struct {
			Operations []struct {
				OpID     string `json:"op_id"`
				UploadID string `json:"upload_id"`
			} `json:"operations"`
		}
		if json.Unmarshal(state.Pending, &request) != nil {
			return corruptState()
		}
		var cards []canvasToolCard
		for _, pending := range batch.Cards {
			card := pending.Card
			for _, op := range request.Operations {
				if op.OpID == pending.OpID {
					card.UploadID = op.UploadID
					break
				}
			}
			card.AssetID = attachedAssetID(receipt, pending.OpID)
			if card.AssetID == "" || !validUUID(card.UploadID) {
				return invalidCanvasAgentReply()
			}
			cards = append(cards, card)
		}
		if state.SelectNode != "" {
			state.Batches = append(state.Batches, canvasToolBatch{Operations: []map[string]any{
				{"op_id": "select", "type": "asset.select", "node_id": state.SelectNode, "asset_id": cards[0].AssetID},
			}})
			state.SelectNode = ""
		}
		state.Result.Cards = append(state.Result.Cards, cards...)
	}
	state.Result.Edits = append(state.Result.Edits, canvasToolEdit{
		RequestID: key, Revision: receipt.Revision, Ops: len(batch.Operations),
	})
	state.Result.Revision = receipt.Revision
	state.Pending = nil
	return nil
}
