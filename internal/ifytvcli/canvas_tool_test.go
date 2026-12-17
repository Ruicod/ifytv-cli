package ifytvcli

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func toolTestPNG(t *testing.T, path string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+3] = uint8(i), 255
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCanvasToolLocalCommands(t *testing.T) {
	dir := t.TempDir()
	in := toolTestPNG(t, filepath.Join(dir, "in.png"), 40, 20)
	for _, tc := range []struct {
		name string
		args []string
		w, h int
	}{
		{"rotate", []string{"rotate", "--degrees", "90"}, 20, 40},
		{"crop", []string{"crop", "--rect", "0,0,0.5,0.5"}, 20, 10},
		{"flip", []string{"flip", "--axis", "v"}, 40, 20},
		{"resize", []string{"resize", "--long-edge", "80"}, 80, 40},
		{"pad", []string{"pad", "--width", "100", "--height", "60", "--x", "10", "--y", "5"}, 100, 60},
	} {
		out := filepath.Join(dir, tc.name+".png")
		args := append([]string{"canvas", "tool"}, tc.args...)
		args = append(args, "--in", in, "--out", out, "--json")
		result := invoke(context.Background(), args...).result(t, true)
		tool := result["canvas_tool"].(map[string]any)
		first := tool["outputs"].([]any)[0].(map[string]any)
		if result["status"] != "succeeded" || first["width"] != float64(tc.w) || first["height"] != float64(tc.h) {
			t.Fatalf("%s: %v", tc.name, result)
		}
	}
	split := invoke(context.Background(), "canvas", "tool", "split", "--grid", "1x2", "--in", in, "--out", filepath.Join(dir, "tiles"), "--json").result(t, true)
	if n := len(split["canvas_tool"].(map[string]any)["outputs"].([]any)); n != 2 {
		t.Fatalf("split produced %d tiles", n)
	}
	for name, args := range map[string][]string{
		"unknown tool":      {"canvas", "tool", "sharpen", "--in", in, "--out", "x.png"},
		"foreign flag":      {"canvas", "tool", "rotate", "--axis", "h", "--in", in, "--out", "x.png"},
		"attach w/o canvas": {"canvas", "tool", "rotate", "--degrees", "90", "--attach", "new", "--in", in, "--out", "x.png"},
		"bad degrees":       {"canvas", "tool", "rotate", "--degrees", "45", "--in", in, "--out", "x.png"},
		"missing out":       {"canvas", "tool", "rotate", "--degrees", "90", "--in", in},
	} {
		if r := invoke(context.Background(), append(args, "--json")...).result(t, false); r["error"].(map[string]any)["code"] != "usage" {
			t.Fatalf("%s: %v", name, r)
		}
	}
	expectError(t, invoke(context.Background(), "canvas", "tool", "rotate", "--degrees", "90", "--in", in,
		"--out", filepath.Join(dir, "rotate.png"), "--json").result(t, false), "output_exists")
	if help := invoke(context.Background(), "canvas", "tool", "--help", "--json").result(t, true); !strings.Contains(help["help"].(string), "merge-masked-edit") {
		t.Fatal("canvas tool help missing")
	}
}

// toolTestSite serves a snapshot, one image asset, uploads and edit batches,
// recording each submitted operation.
type toolTestSite struct {
	mu       sync.Mutex
	snapshot string
	assets   map[string][]byte
	ops      []map[string]any
	uploads  int
	revision uint64
}

func (s *toolTestSite) handle(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == canvasAgentTestProject+"/snapshot":
			jsonReply(w, 200, s.snapshot)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, canvasAgentTestProject+"/assets/"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, canvasAgentTestProject+"/assets/"), "/download")
			data := s.assets[id]
			if data == nil {
				http.NotFound(w, r)
				return
			}
			sum := sha256.Sum256(data)
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set(canvasAssetChecksumHeader, hex.EncodeToString(sum[:]))
			w.Write(data)
		case r.Method == http.MethodPost && r.URL.Path == productionTestUploads:
			_, _ = io.Copy(io.Discard, r.Body)
			s.uploads++
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.uploads)
			jsonReply(w, 200, fmt.Sprintf(`{"url":%q,"media_type":"image","upload_id":%q}`, "http://"+r.Host+productionTestUploads+"/"+id, id))
		case r.Method == http.MethodPost && r.URL.Path == canvasAgentTestProject+"/operations":
			var batch struct {
				Revision   uint64           `json:"expected_revision"`
				Operations []map[string]any `json:"operations"`
			}
			body, _ := io.ReadAll(r.Body)
			if json.Unmarshal(body, &batch) != nil || batch.Revision != s.revision || len(batch.Operations) > maxCanvasAgentOperations {
				t.Errorf("bad batch at revision %d: %s", s.revision, body)
			}
			var results []string
			for _, op := range batch.Operations {
				s.ops = append(s.ops, op)
				affected := `[]`
				if op["type"] == "asset.attach" {
					affected = fmt.Sprintf(`[%q,"11111111-2222-4333-8444-%012d"]`, op["node_id"], len(s.ops))
				}
				results = append(results, fmt.Sprintf(`{"op_id":%q,"affected_ids":%s}`, op["op_id"], affected))
			}
			s.revision++
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[%s],"duplicate":false}`,
				projectID, r.Header.Get("Idempotency-Key"), s.revision, strings.Join(results, ",")))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func (s *toolTestSite) opTypes() []string {
	var types []string
	for _, op := range s.ops {
		types = append(types, op["type"].(string))
	}
	return types
}

func TestCanvasToolAttachesResultAsLinkedCard(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile(toolTestPNG(t, filepath.Join(dir, "src.png"), 64, 32))
	site := &toolTestSite{revision: 7, assets: map[string][]byte{assetID: data},
		snapshot: snapshotTestPage(7, true, "[]", fmt.Sprintf(`[{"id":"img-1","kind":"image","title":"海报","position":{"x":100,"y":50},"size":{"width":472,"height":236},"assets":[{"id":%q,"kind":"image","mime_type":"image/png","role":"output","selection":"selected"}]}]`, assetID), "[]", "")}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	result := invoke(context.Background(), "canvas", "tool", "split", "--grid", "1x2", "--project", projectID, "--node", "img-1",
		"--out", filepath.Join(dir, "tiles"), "--attach", "new", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	tool := result["canvas_tool"].(map[string]any)
	if tool["source_asset_id"] != assetID || len(tool["cards"].([]any)) != 2 || tool["revision"] != float64(8) {
		t.Fatalf("attach result: %v", tool)
	}
	want := "node.create asset.attach connection.create node.create asset.attach connection.create"
	if got := strings.Join(site.opTypes(), " "); got != want {
		t.Fatalf("ops %s", got)
	}
	second := site.ops[3]
	if site.ops[2]["source_node_id"] != "img-1" || second["position"].(map[string]any)["x"].(float64) <= 572 || second["kind"] != "image" {
		t.Fatalf("card placement/link wrong: %v", site.ops)
	}
	if tool["edits"].([]any)[0].(map[string]any)["request_id"] != cloudEpisodeRequest {
		t.Fatal("first batch did not use --request-id")
	}

	// Replace keeps the card and selects the new asset in a second batch.
	site.ops = nil
	site.snapshot = strings.Replace(site.snapshot, `"revision":7`, `"revision":8`, 1)
	result = invoke(context.Background(), "canvas", "tool", "rotate", "--degrees", "180", "--project", projectID, "--node", "img-1",
		"--out", filepath.Join(dir, "rot.png"), "--attach", "replace", "--authorization-id", pin, "--json").result(t, true)
	if got := strings.Join(site.opTypes(), " "); got != "asset.attach asset.select" {
		t.Fatalf("replace ops %s", got)
	}
	expectError(t, invoke(context.Background(), "canvas", "tool", "rotate", "--degrees", "90", "--project", projectID, "--node", "missing",
		"--out", filepath.Join(dir, "r2.png"), "--authorization-id", pin, "--json").result(t, false), "node_not_found")
}

func TestCanvasToolExportImportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile(toolTestPNG(t, filepath.Join(dir, "src.png"), 16, 8))
	nodes := fmt.Sprintf(`[{"id":"txt-1","kind":"text","title":"剧本","text":"夜。","group_id":"g1","position":{"x":0,"y":0}},
		{"id":"img-1","kind":"image","title":"图","prompt":"雨夜","position":{"x":400,"y":0},"assets":[{"id":%q,"kind":"image","mime_type":"image/png","role":"output","selection":"selected"}]}]`, assetID)
	site := &toolTestSite{revision: 3, assets: map[string][]byte{assetID: data},
		snapshot: snapshotTestPage(3, true, `[{"id":"g1","title":"组","position":{"x":-20,"y":-20},"size":{"width":800,"height":500}}]`, nodes,
			`[{"id":"c1","source_node_id":"txt-1","target_node_id":"img-1"}]`, "")}
	pin := cloudEpisodeTestSite(t, site.handle(t))
	archive := filepath.Join(dir, "canvas.zip")
	result := invoke(context.Background(), "canvas", "tool", "export", "--project", projectID, "--out", archive, "--authorization-id", pin, "--json").result(t, true)
	info := result["canvas_tool"].(map[string]any)["archive"].(map[string]any)
	if info["files"] != float64(1) || info["groups"] != float64(1) || info["nodes"] != float64(2) {
		t.Fatalf("export summary %v", info)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	var index webExportFile
	for _, f := range zr.File {
		if f.Name == "projects.json" {
			rc, _ := f.Open()
			json.NewDecoder(rc).Decode(&index)
			rc.Close()
		}
	}
	zr.Close()
	if errs := validateWebExport(&index); len(errs) != 0 || index.Projects[0].Files[0].Path != "projects/"+projectID+"/files/image_"+assetID+".png" {
		t.Fatalf("archive not web-compatible: %v %+v", errs, index.Projects[0].Files)
	}

	// Importing into the same canvas renames colliding IDs and rebuilds everything.
	result = invoke(context.Background(), "canvas", "tool", "import", "--in", archive, "--project", projectID, "--authorization-id", pin, "--json").result(t, true)
	if got := strings.Join(site.opTypes(), " "); got != "group.create node.create node.create asset.attach connection.create" {
		t.Fatalf("import ops %s", got)
	}
	text := site.ops[1]
	if text["text"] != "夜。" || text["group_id"] != site.ops[0]["group_id"] || text["node_id"] == "txt-1" || site.ops[4]["target_node_id"] != site.ops[2]["node_id"] {
		t.Fatalf("import mapping wrong: %v", site.ops)
	}

	bad := filepath.Join(dir, "bad.zip")
	f, _ := os.Create(bad)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("projects.json")
	w.Write([]byte(`{"app":"infinite-canvas","version":2,"projects":[]}`))
	zw.Close()
	f.Close()
	expectError(t, invoke(context.Background(), "canvas", "tool", "import", "--in", bad, "--project", projectID, "--authorization-id", pin, "--json").result(t, false), "invalid_canvas_archive")
}
