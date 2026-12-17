package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func storyboardArgs(t *testing.T, pin, spec string) []string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "scene.json")
	if err := os.WriteFile(file, []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	return []string{"canvas", "storyboard", "--project", projectID, "--authorization-id", pin, "--spec", file, "--revision", fmt.Sprint(cloudEpisodeRev), "--json"}
}

func storyboardAccess(w http.ResponseWriter, revision uint64, edit, attach bool, types ...string) {
	kinds, _ := json.Marshal(types)
	jsonReply(w, 200, fmt.Sprintf(`{"contract":"canvas-agent-v1","project_id":%q,"revision":%d,"permissions":{"read":true,"edit":%t,"attach":%t,"asset_library":true,"workflows":false,"operation_types":%s,"run_media":[]}}`, projectID, revision, edit, attach, kinds))
}

func TestStoryboardOnlySubmitsDraftAndRecoversReceipt(t *testing.T) {
	var posts atomic.Int32
	var saved atomic.Value
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/access":
			storyboardAccess(w, cloudEpisodeRev+uint64(posts.Load()), true, true, "group.create", "node.create", "connection.create", "asset.attach")
		case "POST " + canvasAgentTestProject + "/operations":
			raw, _ := io.ReadAll(r.Body)
			var batch struct {
				Revision   uint64 `json:"expected_revision"`
				Operations []struct {
					ID string `json:"op_id"`
				} `json:"operations"`
			}
			if posts.Add(1) != 1 || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest || json.Unmarshal(raw, &batch) != nil ||
				batch.Revision != cloudEpisodeRev || len(batch.Operations) != 7 || !strings.Contains(string(raw), "说话声") {
				t.Errorf("unexpected write %s", raw)
			}
			var results []map[string]any
			for _, row := range batch.Operations {
				results = append(results, map[string]any{"op_id": row.ID, "affected_ids": []string{row.ID}})
			}
			reply, _ := json.Marshal(map[string]any{"project_id": projectID, "operation_id": cloudEpisodeRequest,
				"revision": cloudEpisodeRev + 1, "request_sha256": digest(raw), "results": results})
			saved.Store(string(reply))
			jsonReply(w, 201, string(reply))
		case "GET " + canvasAgentTestProject + "/operations/" + cloudEpisodeRequest:
			jsonReply(w, 200, saved.Load().(string))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	spec := fmt.Sprintf(`{"operations":[
		{"type":"group.create","op_id":"g","group_id":"s1","title":"场次一"},
		{"type":"node.create","op_id":"t","node_id":"t","group_id":"s1","kind":"text","text":"远处传来说话声。"},
		{"type":"node.create","op_id":"i","node_id":"i","kind":"image","prompt":"夜色"},
		{"type":"node.create","op_id":"a","node_id":"a","kind":"audio","settings":{"audioVoice":"voice01","voiceText":"快走"}},
		{"type":"asset.attach","op_id":"ref","node_id":"i","asset_id":%q},
		{"type":"node.create","op_id":"v","node_id":"v","kind":"video","settings":{"seconds":"15","size":"16:9","vquality":"720p","model":"demo"}},
		{"type":"connection.create","op_id":"line","connection_id":"edge-1","source_node_id":"i","target_node_id":"v"}
	]}`, assetID)
	args := storyboardArgs(t, pin, spec)
	check := invoke(context.Background(), args...).result(t, true)
	perms := check["canvas_access"].(map[string]any)["permissions"].(map[string]any)
	if posts.Load() != 0 || check["status"] != "ready" || check["canvas_edit"] != nil || perms["asset_library"] != true || perms["workflows"] != false {
		t.Fatalf("bad preview: %v", check)
	}
	args = append(args, "--apply", "--request-id", cloudEpisodeRequest)
	for range 2 {
		got := invoke(context.Background(), args...).result(t, true)
		if got["status"] != "succeeded" || got["canvas_edit"] == nil || posts.Load() != 1 {
			t.Fatalf("failed to recover: %v", got)
		}
	}
	mismatch := append(storyboardArgs(t, pin, strings.Replace(spec, "夜色", "日光", 1)), "--apply", "--request-id", cloudEpisodeRequest)
	expectError(t, invoke(context.Background(), mismatch...).result(t, false), "idempotency_conflict")
}

func TestStoryboardRejectsUnsafeBatchesBeforeRequests(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unsafe operation sent %s", r.URL)
	})
	for _, op := range []string{
		`"type":"node.remove","node_id":"old"`,
		`"type":"project.template","template":true`,
		`"type":"operation.undo"`,
		`"type":"node.create","node_id":"n","kind":"skill"`,
		`"type":"node.create","node_id":"__proto__","kind":"text"`,
		`"type":"group.create","group_id":"g"},{"op_id":"second","type":"node.create","node_id":"g","kind":"text"`,
		`"type":"node.create","node_id":"n","kind":"image"},{"op_id":"second","type":"connection.create","connection_id":"n","source_node_id":"i","target_node_id":"n"`,
		`"type":"node.create","node_id":"v","kind":"video"`,
		`"type":"asset.select","node_id":"old","asset_id":"` + assetID + `"`,
		`"type":"node.create","node_id":"n","kind":"text","type":"node.remove"`,
		`"type":"node.create","node_id":"n","kind":"text","TYPE":"node.remove"`,
		`"type":"node.create","node_id":"n","kind":"video","settings":{"seconds":16}`,
		`"type":"node.create","node_id":"n","kind":"video","settings":{"seconds":10,"seconds":0}`,
		`"type":"node.create","node_id":"n","kind":"video","settings":{"seconds":"4.2"}`,
		`"type":"node.create","node_id":"n","kind":"text","settings":{"autoRun":true}`,
		`"type":"node.update","node_id":"old","text":"替换"`,
		`"type":"asset.attach","node_id":"old","upload_id":"` + assetID + `"`,
		`"type":"connection.create","source_node_id":"a","target_node_id":"old"`,
	} {
		args := append(storyboardArgs(t, pin, `{"operations":[{"op_id":"first",`+op+`}]}`), "--apply", "--request-id", cloudEpisodeRequest)
		expectError(t, invoke(context.Background(), args...).result(t, false), "invalid_storyboard")
	}
}

func TestStoryboardChecksEffectivePermissionsAndWriteOptIn(t *testing.T) {
	var allowEdit atomic.Bool
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != canvasAgentTestProject+"/access" {
			t.Errorf("unexpected request %s", r.URL)
		}
		storyboardAccess(w, cloudEpisodeRev, allowEdit.Load(), false, "node.update", "node.create", "asset.attach")
	})
	args := storyboardArgs(t, pin, `{"operations":[{"op_id":"t","type":"node.create","kind":"text","node_id":"new","text":"新台词"}]}`)
	expectError(t, invoke(context.Background(), args...).result(t, false), "storyboard_permission_denied")
	allowEdit.Store(true)
	invoke(context.Background(), args...).result(t, true)
	for _, op := range []string{`"type":"group.create","group_id":"s1"`, `"type":"node.create","kind":"audio","node_id":"a"},{"op_id":"ref","type":"asset.attach","node_id":"a","upload_id":"` + assetID + `"`} {
		args := append(storyboardArgs(t, pin, `{"operations":[{"op_id":"x",`+op+`}]}`), "--apply", "--request-id", cloudEpisodeRequest)
		expectError(t, invoke(context.Background(), args...).result(t, false), "storyboard_permission_denied")
	}
	expectError(t, invoke(context.Background(), append(args, "--apply")...).result(t, false), "usage")
	expectError(t, invoke(context.Background(), append(args, "--request-id", cloudEpisodeRequest)...).result(t, false), "usage")
	expectError(t, invoke(context.Background(), append(args, "--allow-updates")...).result(t, false), "usage")
}

func TestStoryboardStaleRevisionDoesNotWrite(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/access":
			storyboardAccess(w, cloudEpisodeRev+1, true, false, "node.create")
		case "GET " + canvasAgentTestProject + "/operations/" + cloudEpisodeRequest:
			jsonReply(w, 404, `{"error":{"code":"canvas_operation_not_found","message":"missing receipt"}}`)
		default:
			t.Errorf("unexpected write or unrelated read %s %s", r.Method, r.URL)
		}
	})
	args := storyboardArgs(t, pin, `{"operations":[{"op_id":"t","type":"node.create","kind":"text","node_id":"t","text":"新台词"}]}`)
	expectError(t, invoke(context.Background(), args...).result(t, false), "canvas_revision_changed")
	expectError(t, invoke(context.Background(), append(args, "--apply", "--request-id", cloudEpisodeRequest)...).result(t, false), "canvas_revision_changed")
}

func TestStoryboardExamplePush(t *testing.T) {
	var writes atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/access":
			storyboardAccess(w, cloudEpisodeRev, true, false, "group.create", "node.create", "connection.create")
		case "POST " + canvasAgentTestProject + "/operations":
			writes.Add(1)
			var data struct {
				Operations []map[string]any `json:"operations"`
			}
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &data); err != nil {
				t.Error(err)
				return
			}
			counts := map[string]int{}
			ids := map[string]bool{}
			var results []map[string]any
			for _, op := range data.Operations {
				typ, _ := op["type"].(string)
				counts[typ]++
				switch typ {
				case "group.create":
					ids[op["group_id"].(string)] = true
				case "node.create":
					if !ids[op["group_id"].(string)] {
						t.Error("missing scene group")
					}
					counts[op["kind"].(string)]++
					ids[op["node_id"].(string)] = true
				case "connection.create":
					if !ids[op["source_node_id"].(string)] || !ids[op["target_node_id"].(string)] {
						t.Error("missing link endpoint")
					}
				default:
					t.Errorf("unexpected operation %s", typ)
				}
				results = append(results, map[string]any{"op_id": op["op_id"], "affected_ids": []string{op["op_id"].(string)}})
			}
			if counts["group.create"] != 3 || counts["connection.create"] != 7 || counts["text"] != 5 ||
				counts["image"] != 3 || counts["audio"] != 1 || counts["video"] != 2 {
				t.Errorf("unexpected storyboard layout %v", counts)
			}
			reply, _ := json.Marshal(map[string]any{"project_id": projectID, "operation_id": cloudEpisodeRequest,
				"revision": cloudEpisodeRev + 1, "request_sha256": digest(body), "results": results})
			jsonReply(w, 200, string(reply))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	result := invoke(context.Background(), "canvas", "storyboard", "--spec", filepath.Join("..", "..", "docs", "storyboard-example.json"), "--project", projectID, "--revision", fmt.Sprint(cloudEpisodeRev), "--authorization-id", pin, "--request-id", cloudEpisodeRequest, "--apply", "--json").result(t, true)
	if writes.Load() != 1 || !strings.HasSuffix(fmt.Sprint(result["project_url"]), "/canvas/cloud/"+projectID) {
		t.Fatalf("missing delivery URL: %v", result)
	}
}
