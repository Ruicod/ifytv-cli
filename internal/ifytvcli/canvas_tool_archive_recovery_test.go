package ifytvcli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const importTestMediaKey = "media:audio-1"
const importTestMediaPath = "projects/source/files/media_audio-1.mp4"

// The upload fixture exercises filename and MIME classification, without a
// dependency on FFmpeg or a remote media service.
var importTestM4A = []byte("\x00\x00\x00\x18ftypM4A \x00\x00\x02\x00isommp42")

func importTestArchive(t *testing.T, textNodes int, withAudio bool, media []byte, declaredBytes int) string {
	t.Helper()
	zero, width, title := 0.0, 200.0, "Card"
	project := webProject{ID: "source", Title: "Project", Nodes: []webNode{}, Connections: []webConnection{}}
	for i := 0; i < textNodes; i++ {
		project.Nodes = append(project.Nodes, webNode{ID: fmt.Sprintf("text-%d", i), Type: "text", Title: &title,
			Position: &webPosition{&zero, &zero}, Width: &width, Height: &width, Metadata: map[string]any{"content": "Text"}})
	}
	files := []webExportAsset{}
	if withAudio {
		project.Nodes = append(project.Nodes, webNode{ID: "audio-1", Type: "audio", Title: &title,
			Position: &webPosition{&zero, &zero}, Width: &width, Height: &width, Metadata: map[string]any{"storageKey": importTestMediaKey}})
		size := float64(declaredBytes)
		files = append(files, webExportAsset{StorageKey: importTestMediaKey, Path: importTestMediaPath, MIMEType: "audio/mp4", Bytes: &size})
	}
	filename := filepath.Join(t.TempDir(), "canvas.zip")
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("projects.json")
	if err == nil {
		err = json.NewEncoder(w).Encode(webExportFile{App: webExportApp, Version: "3", Projects: []webExportItem{{Project: project, Files: files}}})
	}
	if err == nil && media != nil {
		w, err = z.Create(importTestMediaPath)
		if err == nil {
			_, err = w.Write(media)
		}
	}
	if zerr, ferr := z.Close(), f.Close(); err != nil || zerr != nil || ferr != nil {
		t.Fatalf("write ZIP: %v %v %v", err, zerr, ferr)
	}
	return filename
}

func importTestCommand(archive, pin string, target ...string) []string {
	return append([]string{"canvas", "tool", "import", "--in", archive, "--authorization-id", pin,
		"--request-id", cloudEpisodeRequest, "--json"}, target...)
}

func importTestUpload(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	reader, err := r.MultipartReader()
	if err != nil {
		t.Error(err)
		http.Error(w, "bad multipart", 400)
		return
	}
	part, err := reader.NextPart()
	if err != nil {
		t.Error(err)
		http.Error(w, "missing part", 400)
		return
	}
	body, err := io.ReadAll(part)
	if err != nil || filepath.Ext(part.FileName()) != ".m4a" || part.Header.Get("Content-Type") != "audio/mp4" || !bytes.Equal(body, importTestM4A) {
		t.Errorf("staged MIME %q, filename %q, bytes %d, error %v", part.Header.Get("Content-Type"), part.FileName(), len(body), err)
	}
	jsonReply(w, 200, fmt.Sprintf(`{"url":%q,"media_type":"audio","upload_id":%q}`, "http://"+r.Host+productionTestUploads+"/"+assetID, assetID))
}

func TestCanvasToolImportChecksRevisionBeforeWrites(t *testing.T) {
	archive := importTestArchive(t, 0, true, importTestM4A, len(importTestM4A))
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == canvasAgentTestProject+"/snapshot" {
			jsonReply(w, 200, snapshotTestPage(7, true, "[]", "[]", "[]", ""))
			return
		}
		t.Errorf("stale revision reached %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	args := importTestCommand(archive, pin, "--project", projectID, "--revision", "6")
	expectError(t, invoke(context.Background(), args...).result(t, false), "canvas_revision_changed")
}

func TestCanvasToolImportRejectsIncompleteMediaBeforeWrites(t *testing.T) {
	for _, tc := range []struct {
		name  string
		media []byte
		bytes int
	}{
		{"missing", nil, len(importTestM4A)},
		{"size-mismatch", importTestM4A, len(importTestM4A) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := importTestArchive(t, 1, true, tc.media, tc.bytes)
			pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == canvasAgentTestProject+"/snapshot" {
					jsonReply(w, 200, snapshotTestPage(7, true, "[]", "[]", "[]", ""))
					return
				}
				t.Errorf("invalid archive reached %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			})
			args := importTestCommand(archive, pin, "--project", projectID)
			expectError(t, invoke(context.Background(), args...).result(t, false), "invalid_canvas_archive")
		})
	}
}

func TestCanvasToolImportRecoversLostBatchAndRestoresM4A(t *testing.T) {
	archive := importTestArchive(t, maxCanvasAgentOperations, true, importTestM4A, len(importTestM4A))
	path := canvasAgentTestProject + "/operations"
	revision := uint64(7)
	bodies, receipts := map[string][]byte{}, map[string]string{}
	uploads := 0
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == canvasAgentTestProject+"/snapshot":
			jsonReply(w, 200, snapshotTestPage(revision, true, "[]", "[]", "[]", ""))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, path+"/"):
			if receipt := receipts[strings.TrimPrefix(r.URL.Path, path+"/")]; receipt != "" {
				jsonReply(w, 200, receipt)
			} else {
				jsonReply(w, 404, `{"error":{"code":"canvas_operation_not_found"}}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == productionTestUploads:
			uploads++
			importTestUpload(t, w, r)
		case r.Method == http.MethodPost && r.URL.Path == path:
			key := r.Header.Get("Idempotency-Key")
			body, _ := io.ReadAll(r.Body)
			if original := bodies[key]; original != nil {
				if !bytes.Equal(body, original) {
					t.Errorf("request %s changed bytes on replay", key)
					jsonReply(w, 409, `{"error":{"code":"idempotency_conflict"}}`)
					return
				}
				jsonReply(w, 200, receipts[key])
				return
			}
			var batch struct {
				Revision   uint64 `json:"expected_revision"`
				Operations []struct {
					ID       string `json:"op_id"`
					UploadID string `json:"upload_id"`
				} `json:"operations"`
			}
			if err := json.Unmarshal(body, &batch); err != nil || batch.Revision != revision || len(batch.Operations) == 0 {
				t.Errorf("unusable batch: %s, error %v", body, err)
				jsonReply(w, 409, `{"error":{"code":"canvas_revision_changed"}}`)
				return
			}
			var results []canvasAgentOperationResult
			for _, op := range batch.Operations {
				results = append(results, canvasAgentOperationResult{OpID: op.ID, AffectedIDs: []string{}})
			}
			if len(bodies) == 1 && (len(batch.Operations) != 2 || batch.Operations[1].UploadID != assetID) {
				t.Errorf("second batch omitted original M4A upload: %s", body)
			}
			revision++
			receipt, _ := json.Marshal(canvasAgentReceipt{ProjectID: projectID, OperationID: key, Revision: revision, RequestSHA256: digest(body), Results: results})
			bodies[key], receipts[key] = body, string(receipt)
			if len(bodies) == 1 {
				jsonReply(w, 502, `{}`)
				return
			}
			jsonReply(w, 200, string(receipt))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	args := importTestCommand(archive, pin, "--project", projectID, "--revision", "7")
	invoke(context.Background(), args...).result(t, false)
	for i := 0; i < 2; i++ {
		got := invoke(context.Background(), args...).result(t, true)
		tool := got["canvas_tool"].(map[string]any)
		if tool["revision"] != float64(9) || len(tool["edits"].([]any)) != 2 {
			t.Fatalf("did not retain both original receipts: %v", tool)
		}
	}
	if len(bodies) != 2 || uploads != 1 || receipts[cloudEpisodeRequest] == "" {
		t.Fatalf("committed batches %d, uploads %d, original receipt saved %v", len(bodies), uploads, receipts[cloudEpisodeRequest] != "")
	}
	scope := digest([]byte(os.Getenv("IFYTV_BASE_URL") + "\x00" + productionTestScope))
	file, problem := lockState(context.Background(), "canvas-tools", scope, digest([]byte(cloudEpisodeRequest)))
	if problem != nil {
		t.Fatal(problem)
	}
	state, problem := file.loadCanvasTool()
	file.unlock()
	if problem != nil || state == nil || len(state.Batches) != 2 {
		t.Fatalf("saved import state did not contain two batches: %v", problem)
	}
	for index, batch := range state.Batches {
		key := derivedKey(cloudEpisodeRequest, index)
		if batch.Receipt == nil || batch.Receipt.RequestSHA256 != digest(bodies[key]) || !bytes.Equal(batch.Request, bodies[key]) {
			t.Fatalf("durable batch %d lost its original request or receipt", index)
		}
	}
	changed := importTestCommand(importTestArchive(t, 1, false, nil, 0), pin, "--project", projectID, "--revision", "7")
	expectError(t, invoke(context.Background(), changed...).result(t, false), "idempotency_conflict")
}

func TestCanvasToolImportKeepsDestinationAfterLostCreateReceipt(t *testing.T) {
	archive := importTestArchive(t, 1, false, nil, 0)
	var creationKey string
	var creationBody []byte
	creates, edits := 0, 0
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/cli/projects/personal":
			creates++
			key := r.Header.Get("Idempotency-Key")
			body, _ := io.ReadAll(r.Body)
			if creates == 1 {
				creationKey, creationBody = key, body
				jsonReply(w, 502, `{}`)
				return
			}
			if key != creationKey || !bytes.Equal(creationBody, body) {
				t.Errorf("project creation replay changed key or destination: %s", body)
				jsonReply(w, 409, `{"error":{"code":"idempotency_conflict"}}`)
				return
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"workspace_id":%q,"workspace_kind":"personal"}`, projectID, assetID))
		case "GET " + canvasAgentTestProject + "/snapshot":
			jsonReply(w, 200, snapshotTestPage(7, true, "[]", "[]", "[]", ""))
		case "POST " + canvasAgentTestProject + "/operations":
			edits++
			body, _ := io.ReadAll(r.Body)
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":8,"request_sha256":%q,"results":[{"op_id":"n1","affected_ids":[]}]}`,
				projectID, cloudEpisodeRequest, digest(body)))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	args := importTestCommand(archive, pin, "--run", "Original import")
	invoke(context.Background(), args...).result(t, false)
	changed := importTestCommand(archive, pin, "--run", "Different canvas")
	expectError(t, invoke(context.Background(), changed...).result(t, false), "idempotency_conflict")
	for i := 0; i < 2; i++ {
		if got := invoke(context.Background(), args...).result(t, true); got["project_id"] != projectID {
			t.Fatalf("expected the original canvas, got %v", got)
		}
	}
	if creates != 2 || edits != 1 {
		t.Fatalf("expected original create plus exact retry and one edit, got %d creates and %d edits", creates, edits)
	}
}

func TestCanvasToolImportStopsAtExpiredPendingUpload(t *testing.T) {
	archive := importTestArchive(t, maxCanvasAgentOperations, true, importTestM4A, len(importTestM4A))
	path := canvasAgentTestProject + "/operations"
	var pending []byte
	uploads, completed := 0, 0
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/snapshot":
			jsonReply(w, 200, snapshotTestPage(7, true, "[]", "[]", "[]", ""))
		case "POST " + productionTestUploads:
			uploads++
			importTestUpload(t, w, r)
		case "GET " + path + "/" + derivedKey(cloudEpisodeRequest, 1):
			jsonReply(w, 404, `{"error":{"code":"canvas_operation_not_found"}}`)
		case "POST " + path:
			key := r.Header.Get("Idempotency-Key")
			body, _ := io.ReadAll(r.Body)
			if key == cloudEpisodeRequest {
				completed++
				var results []canvasAgentOperationResult
				for i := 1; i <= maxCanvasAgentOperations; i++ {
					results = append(results, canvasAgentOperationResult{OpID: fmt.Sprintf("n%d", i), AffectedIDs: []string{}})
				}
				receipt, _ := json.Marshal(canvasAgentReceipt{ProjectID: projectID, OperationID: key, Revision: 8, RequestSHA256: digest(body), Results: results})
				jsonReply(w, 200, string(receipt))
				return
			}
			if pending == nil {
				pending = body
				jsonReply(w, 502, `{}`)
				return
			}
			if !bytes.Equal(body, pending) || key != derivedKey(cloudEpisodeRequest, 1) {
				t.Errorf("expired batch retried with different bytes or key: %s", body)
			}
			jsonReply(w, 410, `{"error":{"code":"canvas_reference_expired"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	args := importTestCommand(archive, pin, "--project", projectID)
	invoke(context.Background(), args...).result(t, false)
	got := invoke(context.Background(), args...).result(t, false)
	expectError(t, got, "canvas_reference_expired")
	tool := got["canvas_tool"].(map[string]any)
	if tool["revision"] != float64(8) || uploads != 1 || completed != 1 {
		t.Fatalf("expired batch lost prior progress or staged again: %v, uploads %d, applied %d", tool, uploads, completed)
	}
}
