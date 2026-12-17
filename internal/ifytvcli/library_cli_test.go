package ifytvcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const workflowTestID = "wf_abc-1"

func TestAssetsSameContentWaitsForLocalUpload(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IFYTV_STATE_DIR", dir)
	content := []byte("same-content upload concurrency test")
	file := productionTestFile(t, filepath.Join(dir, "sample.txt"), content)
	var requests atomic.Int32
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		jsonReply(w, http.StatusCreated, `{"id":"completed-asset"}`)
	})
	first, problem := lockState(context.Background(), "asset-uploads", c.runScope, digest(content))
	if problem != nil {
		t.Fatal(problem)
	}
	defer first.unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	o := options{file: file}
	if _, problem := c.uploadLibraryAsset(ctx, o, output{}); problem == nil || problem.Code != "timeout" || requests.Load() != 0 {
		t.Fatalf("second upload reached the server before the first finished: failure=%+v requests=%d", problem, requests.Load())
	}
	first.unlock()
	if _, problem := c.uploadLibraryAsset(context.Background(), o, output{}); problem != nil || requests.Load() != 1 {
		t.Fatalf("upload did not proceed after the lock was released: failure=%+v requests=%d", problem, requests.Load())
	}
}

func TestAssetsCommandsUseDeviceLibraryRoutes(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "hero.png")
	if err := os.WriteFile(image, []byte("\x89PNG\r\n\x1a\nfake"), 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/cli/assets":
			if r.URL.Query().Get("scope") != "mine" || r.URL.Query().Get("limit") != "60" {
				t.Errorf("list query %q", r.URL.RawQuery)
			}
			jsonReply(w, 200, `{"assets":[],"total":0}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/assets":
			body, _ := io.ReadAll(r.Body)
			q := r.URL.Query()
			if r.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(string(body), "\x89PNG") ||
				q.Get("title") != "封面" || strings.Join(q["tag"], ",") != "a,b" {
				t.Errorf("upload %q %q", r.Header.Get("Content-Type"), r.URL.RawQuery)
			}
			jsonReply(w, 201, `{"id":"`+assetID+`","kind":"image"}`)
		case r.Method == "PATCH" && r.URL.Path == "/api/v1/cli/assets/"+assetID:
			var patch map[string]any
			if json.NewDecoder(r.Body).Decode(&patch) != nil || patch["title"] != "新" || patch["folder_id"] != "" {
				t.Errorf("patch %v", patch)
			}
			jsonReply(w, 200, `{"id":"`+assetID+`"}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/cli/assets/"+assetID+"/download":
			w.Header().Set("Content-Length", "5")
			io.WriteString(w, "bytes")
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/projects/"+projectID+"/library-assets":
			jsonReply(w, 200, `{"project_id":"`+projectID+`","asset_id":"`+assetID+`","kind":"image"}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/projects/"+projectID+"/operations":
			var batch struct {
				Contract         string           `json:"contract"`
				ExpectedRevision uint64           `json:"expected_revision"`
				Operations       []map[string]any `json:"operations"`
			}
			if json.NewDecoder(r.Body).Decode(&batch) != nil || batch.ExpectedRevision != 7 || len(batch.Operations) != 1 ||
				batch.Operations[0]["type"] != "asset.attach" || batch.Operations[0]["asset_id"] != assetID ||
				r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Errorf("attach batch %+v", batch)
			}
			jsonReply(w, 200, `{"project_id":"`+projectID+`","operation_id":"`+cloudEpisodeRequest+`","revision":8,"results":[{"op_id":"attach","affected_ids":["hero"]}],"duplicate":false}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/cli/asset-folders":
			jsonReply(w, 403, `{"error":{"code":"asset_library_scope_required","message":"x"}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
	ctx := context.Background()
	out := invoke(ctx, "assets", "list", "--authorization-id", pin, "--json").result(t, true)
	if _, ok := out["asset_library"].(map[string]any); !ok {
		t.Fatalf("list output %v", out)
	}
	out = invoke(ctx, "assets", "upload", "--file", image, "--title", "封面", "--tag", "a", "--tag", "b", "--authorization-id", pin, "--json").result(t, true)
	if out["duplicate"] != false {
		t.Fatalf("upload output %v", out)
	}
	invoke(ctx, "assets", "update", "--asset", assetID, "--title", "新", "--folder", "root", "--authorization-id", pin, "--json").result(t, true)
	dest := filepath.Join(dir, "out.png")
	out = invoke(ctx, "assets", "download", "--asset", assetID, "--out", dest, "--authorization-id", pin, "--json").result(t, true)
	if data, _ := os.ReadFile(dest); string(data) != "bytes" || out["bytes"] != float64(5) {
		t.Fatalf("download %v %q", out, data)
	}
	out = invoke(ctx, "assets", "insert", "--project", projectID, "--asset", assetID, "--node", "hero", "--revision", "7",
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if edit, _ := out["canvas_edit"].(map[string]any); edit["revision"] != float64(8) {
		t.Fatalf("insert %v", out)
	}
	out = invoke(ctx, "assets", "folders", "--authorization-id", pin, "--json").result(t, false)
	expectError(t, out, "asset_library_scope_required")
	if msg := out["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "asset library") {
		t.Fatalf("scope hint %q", msg)
	}
}

func TestAssetsUploadReusesAssetByContent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hero.png")
	original := []byte("\x89PNG\r\n\x1a\noriginal")
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	assets := make(map[string]string)
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cli/assets" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(body)
		hash := r.URL.Query().Get("content_hash")
		if hash != hex.EncodeToString(sum[:]) {
			t.Errorf("content_hash = %q, want SHA-256 of uploaded bytes", hash)
		}
		status := http.StatusCreated
		mu.Lock()
		id, duplicate := assets[hash]
		if hash != "" && duplicate {
			status = http.StatusOK
		} else {
			id = fmt.Sprintf("asset-%d", len(assets)+1)
			assets[hash] = id
		}
		mu.Unlock()
		jsonReply(w, status, fmt.Sprintf(`{"id":%q}`, id))
	})
	upload := func() (string, any) {
		t.Helper()
		out := invoke(context.Background(), "assets", "upload", "--file", file, "--authorization-id", pin, "--json").result(t, true)
		item, _ := out["asset_library"].(map[string]any)
		id, _ := item["id"].(string)
		return id, out["duplicate"]
	}
	first, firstDuplicate := upload()
	second, secondDuplicate := upload()
	if first == "" || firstDuplicate != false || second != first || secondDuplicate != true {
		t.Fatalf("same bytes created %q (%v), then %q (%v)", first, firstDuplicate, second, secondDuplicate)
	}
	if err := os.WriteFile(file, []byte("\x89PNG\r\n\x1a\ndifferent"), 0600); err != nil {
		t.Fatal(err)
	}
	third, thirdDuplicate := upload()
	if third == "" || third == first || thirdDuplicate != false {
		t.Fatalf("different bytes delivered %q (%v), first asset was %q", third, thirdDuplicate, first)
	}
}

func TestAssetsCommandsValidateLocally(t *testing.T) {
	ctx := context.Background()
	for _, args := range [][]string{
		{"assets", "list", "--scope", "team"},
		{"assets", "update", "--asset", assetID},
		{"assets", "update", "--asset", "nope", "--title", "x"},
		{"assets", "insert", "--project", projectID, "--asset", assetID, "--node", "hero"},
		{"assets", "folder-update", "--folder", "root", "--name", "x"},
		{"workflow", "get", "--workflow", "bad.id"},
		{"workflow", "apply", "--workflow", workflowTestID, "--project", projectID},
		{"workflow", "share", "--workflow", workflowTestID, "--email", "a@example.test", "--remove", assetID},
		{"workflow", "asset", "--asset", assetID, "--out", "x"},
	} {
		args = append(args, "--authorization-id", strings.Repeat("a", 64), "--json")
		expectError(t, invoke(ctx, args...).result(t, false), "usage")
	}
}

func TestWorkflowApplyPlacesCardsAndReturnsPlan(t *testing.T) {
	// 70 text cards chained through a skill card force two operation batches.
	nodes := []map[string]any{{"kind": "text", "title": "脚本", "prompt": "写", "model": "m1"},
		{"kind": "skill", "title": "技能"},
		{"kind": "image", "title": "分镜", "prompt": "画", "assets": map[string]any{"ref": "/api/v1/workflows/assets/asset_" + assetID}}}
	connections := []map[string]int{{"from": 0, "to": 1}, {"from": 1, "to": 2}}
	for i := 3; i < 70; i++ {
		nodes = append(nodes, map[string]any{"kind": "text", "title": "t"})
	}
	payload, _ := json.Marshal(map[string]any{"id": workflowTestID, "version": 3, "payload": map[string]any{"nodes": nodes, "connections": connections, "inputs": []any{}}})
	var mu sync.Mutex
	var keys []string
	var revisions []uint64
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/workflows/"+workflowTestID+"/use":
			if key := r.Header.Get("Idempotency-Key"); key != cloudEpisodeRequest {
				t.Errorf("workflow use key = %q, want %q", key, cloudEpisodeRequest)
			}
			jsonReply(w, 200, string(payload))
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/projects/"+projectID+"/operations":
			var batch struct {
				ExpectedRevision uint64           `json:"expected_revision"`
				Operations       []map[string]any `json:"operations"`
			}
			if json.NewDecoder(r.Body).Decode(&batch) != nil || len(batch.Operations) > 64 {
				t.Errorf("batch too large or invalid")
			}
			key := r.Header.Get("Idempotency-Key")
			mu.Lock()
			keys, revisions = append(keys, key), append(revisions, batch.ExpectedRevision)
			mu.Unlock()
			results := make([]map[string]any, len(batch.Operations))
			for i, op := range batch.Operations {
				if op["type"] == "node.create" && op["kind"] == "skill" {
					t.Error("skill card placed on canvas")
				}
				if op["title"] == "脚本" && (op["text"] != "写" || op["prompt"] != "写") {
					t.Errorf("script card did not preserve its body and prompt: %v", op)
				}
				if op["title"] == "分镜" && (op["prompt"] != "画" || op["text"] != nil) {
					t.Errorf("storyboard prompt was not placed on the image card: %v", op)
				}
				results[i] = map[string]any{"op_id": op["op_id"], "affected_ids": []string{}}
			}
			reply, _ := json.Marshal(map[string]any{"project_id": projectID, "operation_id": key, "revision": batch.ExpectedRevision + 1, "results": results})
			jsonReply(w, 200, string(reply))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
	out := invoke(context.Background(), "workflow", "apply", "--workflow", workflowTestID, "--project", projectID, "--revision", "10",
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if len(keys) != 2 || keys[0] != cloudEpisodeRequest || !validUUID(keys[1]) || keys[1] == keys[0] || revisions[0] != 10 || revisions[1] != 11 {
		t.Fatalf("batches keys=%v revisions=%v", keys, revisions)
	}
	apply := out["workflow_apply"].(map[string]any)
	if apply["version"] != float64(3) {
		t.Errorf("workflow version = %v, want 3", apply["version"])
	}
	if apply["revision"] != float64(12) || len(apply["node_ids"].([]any)) != 69 || len(apply["skipped"].([]any)) != 1 {
		t.Fatalf("apply %v", apply)
	}
	stages := apply["stages"].([]any)
	if len(stages) != 2 || len(stages[1].([]any)) != 1 {
		t.Fatalf("stages %v", stages)
	}
	pending := apply["pending_assets"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["asset_id"] != "asset_"+assetID {
		t.Fatalf("pending %v", pending)
	}
	if chunkKey(cloudEpisodeRequest, 1) != keys[1] {
		t.Fatal("chunk key must be deterministic for retries")
	}
}

func TestWorkflowShareScopeMessage(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/cli/workflows/"+workflowTestID+"/publish" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		jsonReply(w, 403, `{"error":{"code":"share_scope_required","message":"x"}}`)
	})
	out := invoke(context.Background(), "workflow", "publish", "--workflow", workflowTestID, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, out, "share_scope_required")
}
