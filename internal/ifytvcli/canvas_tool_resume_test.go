package ifytvcli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type toolResumePost struct {
	key  string
	body []byte
}

// toolResumeSite models the site's operation receipts independently of whether
// the client receives the response to a particular POST.
type toolResumeSite struct {
	mu              sync.Mutex
	base            *toolTestSite
	posts           []toolResumePost
	lookups         []string
	receipts        map[string][]byte
	dropAfterApply  int
	dropBeforeApply int
	missingUploadAt int
}

func (s *toolResumeSite) handle(t *testing.T) http.HandlerFunc {
	t.Helper()
	base := s.base.handle(t)
	operations := canvasAgentTestProject + "/operations"
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, operations+"/"):
			key := strings.TrimPrefix(r.URL.Path, operations+"/")
			s.lookups = append(s.lookups, key)
			if receipt := s.receipts[key]; receipt != nil {
				jsonReply(w, http.StatusOK, string(receipt))
			} else {
				jsonReply(w, http.StatusNotFound, `{"error":{"code":"canvas_operation_not_found"}}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == operations:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read edit body: %v", err)
				http.Error(w, "unreadable body", http.StatusBadRequest)
				return
			}
			key := r.Header.Get("Idempotency-Key")
			s.posts = append(s.posts, toolResumePost{key, body})
			post := len(s.posts)
			if post == s.dropBeforeApply {
				http.Error(w, "upstream unavailable", http.StatusBadGateway)
				return
			}
			if post == s.missingUploadAt {
				jsonReply(w, http.StatusNotFound, `{"error":{"code":"task_not_found"}}`)
				return
			}
			if receipt := s.receipts[key]; receipt != nil {
				var stored canvasAgentReceipt
				_ = json.Unmarshal(receipt, &stored)
				if stored.RequestSHA256 != digest(body) {
					jsonReply(w, http.StatusConflict, `{"error":{"code":"idempotency_conflict"}}`)
					return
				}
				jsonReply(w, http.StatusOK, string(receipt))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			captured := httptest.NewRecorder()
			base(captured, r)
			var receipt canvasAgentReceipt
			if err := json.Unmarshal(captured.Body.Bytes(), &receipt); captured.Code != http.StatusOK || err != nil {
				t.Errorf("invalid mock receipt: HTTP %d %v", captured.Code, err)
				http.Error(w, "invalid mock receipt", http.StatusInternalServerError)
				return
			}
			receipt.RequestSHA256 = digest(body)
			response, err := json.Marshal(receipt)
			if err != nil {
				t.Errorf("encode mock receipt: %v", err)
				http.Error(w, "invalid mock receipt", http.StatusInternalServerError)
				return
			}
			s.receipts[key] = response
			if post == s.dropAfterApply {
				http.Error(w, "upstream response lost", http.StatusBadGateway)
				return
			}
			jsonReply(w, http.StatusOK, string(response))
		default:
			base(w, r)
		}
	}
}

func TestCanvasToolResumesAfterLostAttachReceipt(t *testing.T) {
	dir := t.TempDir()
	source := toolTestPNG(t, filepath.Join(dir, "source.png"), 64, 32)
	out := filepath.Join(dir, "resized.png")
	nodes := `[{"id":"img-1","kind":"image","title":"海报","position":{"x":100,"y":50}}]`
	site := &toolResumeSite{
		base:     &toolTestSite{revision: 7, snapshot: snapshotTestPage(7, true, "[]", nodes, "[]", "")},
		receipts: make(map[string][]byte), dropAfterApply: 1,
	}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	args := []string{"canvas", "tool", "resize", "--project", projectID, "--node", "img-1", "--in", source,
		"--out", out, "--attach", "new", "--revision", "7", "--request-id", cloudEpisodeRequest,
		"--authorization-id", pin, "--json"}
	run := func(options ...string) invocation {
		return invoke(context.Background(), append(slices.Clone(args), options...)...)
	}
	run("--long-edge", "80").result(t, false)
	original, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	site.mu.Lock()
	site.base.snapshot = snapshotTestPage(8, true, "[]", nodes, "[]", "")
	site.mu.Unlock()

	result := run("--long-edge", "80").result(t, true)
	tool := result["canvas_tool"].(map[string]any)
	cards := tool["cards"].([]any)
	edits := tool["edits"].([]any)
	if len(cards) != 1 || cards[0].(map[string]any)["asset_id"] != "11111111-2222-4333-8444-000000000002" ||
		len(edits) != 1 || edits[0].(map[string]any)["request_id"] != cloudEpisodeRequest || tool["revision"] != float64(8) {
		t.Fatalf("incomplete recovered operation: %v", tool)
	}
	current, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(original, current) {
		t.Fatalf("original output changed on resume: %v", err)
	}
	expectError(t, run("--long-edge", "96").result(t, false), "idempotency_conflict")
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.posts) != 1 || site.base.uploads != 1 || len(site.base.ops) != 3 ||
		!slices.Contains(site.lookups, cloudEpisodeRequest) {
		t.Fatalf("recovery should only look up the committed edit, got %d posts, %d uploads, %d ops, lookups %v",
			len(site.posts), site.base.uploads, len(site.base.ops), site.lookups)
	}
}

func TestCanvasToolReplaceResumesSelectionAfterLostAttachReceipt(t *testing.T) {
	dir := t.TempDir()
	source := toolTestPNG(t, filepath.Join(dir, "source.png"), 64, 32)
	// Older cards may display media that the device snapshot cannot reference.
	nodes := `[{"id":"img-1","kind":"image","title":"海报"}]`
	site := &toolResumeSite{
		base:     &toolTestSite{revision: 11, snapshot: snapshotTestPage(11, true, "[]", nodes, "[]", "")},
		receipts: make(map[string][]byte), dropAfterApply: 1,
	}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	args := []string{"canvas", "tool", "resize", "--long-edge", "80", "--project", projectID, "--node", "img-1", "--in", source,
		"--out", filepath.Join(dir, "resized.png"), "--attach", "replace", "--revision", "11", "--request-id", cloudEpisodeRequest,
		"--authorization-id", pin, "--json"}
	invoke(context.Background(), args...).result(t, false)

	site.mu.Lock()
	site.base.snapshot = snapshotTestPage(12, true, "[]", nodes, "[]", "")
	site.mu.Unlock()
	result := invoke(context.Background(), args...).result(t, true)
	tool := result["canvas_tool"].(map[string]any)
	if tool["revision"] != float64(13) || len(tool["edits"].([]any)) != 2 {
		t.Fatalf("replacement did not finish both batches: %v", tool)
	}

	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.posts) != 2 || site.base.uploads != 1 || len(site.base.ops) != 2 ||
		site.base.ops[0]["type"] != "asset.attach" || site.base.ops[1]["type"] != "asset.select" ||
		site.base.ops[1]["asset_id"] != "11111111-2222-4333-8444-000000000001" ||
		site.posts[1].key != derivedKey(cloudEpisodeRequest, 1) || !slices.Contains(site.lookups, cloudEpisodeRequest) {
		t.Fatalf("replacement must recover the attachment before selecting it: edits %v, uploads %d, lookups %v",
			site.base.ops, site.base.uploads, site.lookups)
	}
}

func TestCanvasToolRestagesRejectedUpload(t *testing.T) {
	dir := t.TempDir()
	nodes := `[{"id":"img-1","kind":"image","title":"海报"}]`
	site := &toolResumeSite{
		base:            &toolTestSite{revision: 7, snapshot: snapshotTestPage(7, true, "[]", nodes, "[]", "")},
		receipts:        make(map[string][]byte),
		dropBeforeApply: 1,
		missingUploadAt: 2,
	}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	args := []string{"canvas", "tool", "resize", "--long-edge", "80", "--project", projectID, "--node", "img-1",
		"--in", toolTestPNG(t, filepath.Join(dir, "source.png"), 64, 32), "--out", filepath.Join(dir, "out.png"),
		"--attach", "new", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json"}
	invoke(context.Background(), args...).result(t, false)
	invoke(context.Background(), append(slices.Clone(args), "--restage-expired")...).result(t, true)
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.posts) != 3 || site.base.uploads != 2 || len(site.base.ops) != 3 || len(site.lookups) != 1 ||
		site.posts[0].key != site.posts[2].key || !bytes.Equal(site.posts[0].body, site.posts[1].body) ||
		bytes.Equal(site.posts[1].body, site.posts[2].body) {
		t.Fatalf("expected receipt lookup, exact replay, then fresh staging with the same key: posts %v, uploads %d, lookups %v",
			site.posts, site.base.uploads, site.lookups)
	}
}

func writeTextCanvasArchive(t *testing.T, dest string, count int) {
	t.Helper()
	var nodes []map[string]any
	for i := range count {
		nodes = append(nodes, map[string]any{"id": fmt.Sprintf("text-%d", i), "type": "text", "title": fmt.Sprintf("Shot %d", i),
			"position": map[string]int{"x": i * 500, "y": 0}, "width": 200, "height": 150,
			"metadata": map[string]any{"content": fmt.Sprintf("Line %d", i)}})
	}
	project := map[string]any{"id": "original-canvas", "title": "Archive", "nodes": nodes, "connections": []any{}}
	index := map[string]any{"app": webExportApp, "version": webExportVersion,
		"projects": []map[string]any{{"project": project, "files": []any{}}}}
	file, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	entry, err := archive.Create("projects.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(entry).Encode(index); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCanvasToolImportResumesUncommittedBatch(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "canvas.zip")
	nodeCount := maxCanvasAgentOperations + 1
	writeTextCanvasArchive(t, archive, nodeCount)
	site := &toolResumeSite{
		base:     &toolTestSite{revision: 17, snapshot: snapshotTestPage(17, true, "[]", "[]", "[]", "")},
		receipts: make(map[string][]byte), dropBeforeApply: 2,
	}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	args := []string{"canvas", "tool", "import", "--in", archive, "--project", projectID, "--revision", "17",
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json"}
	invoke(context.Background(), args...).result(t, false)

	site.mu.Lock()
	var existing []string
	for _, op := range site.base.ops {
		existing = append(existing, fmt.Sprintf(`{"id":%q,"kind":"text","title":%q}`, op["node_id"], op["title"]))
	}
	site.base.snapshot = snapshotTestPage(18, true, "[]", "["+strings.Join(existing, ",")+"]", "[]", "")
	site.mu.Unlock()
	if len(existing) != maxCanvasAgentOperations {
		t.Fatalf("first batch did not commit before interruption: %d nodes", len(existing))
	}

	result := invoke(context.Background(), args...).result(t, true)
	tool := result["canvas_tool"].(map[string]any)
	if got := tool["archive"].(map[string]any)["nodes"]; got != float64(nodeCount) {
		t.Fatalf("recovered archive reports %v nodes, want %d", got, nodeCount)
	}
	if tool["revision"] != float64(19) || len(tool["edits"].([]any)) != 2 {
		t.Fatalf("missing receipt for either import batch: %v", tool)
	}
	site.mu.Lock()
	defer site.mu.Unlock()
	if len(site.posts) != 3 || len(site.base.ops) != nodeCount {
		t.Fatalf("expected 2 applied batches and 1 retry, got %d posts and %d ops", len(site.posts), len(site.base.ops))
	}
	failed, retried := site.posts[1], site.posts[2]
	if failed.key != retried.key || failed.key == site.posts[0].key || !bytes.Equal(failed.body, retried.body) ||
		!slices.Contains(site.lookups, failed.key) {
		t.Fatalf("second batch was not looked up and replayed unchanged: %q vs %q, lookups %v", failed.key, retried.key, site.lookups)
	}
}
