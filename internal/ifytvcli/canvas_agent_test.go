package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const canvasAgentTestProject = "/api/v1/cli/projects/" + projectID

func TestCanvasAccessReportsDeviceScopesForOneProject(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != canvasAgentTestProject+"/access" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"contract":"canvas-agent-v1","revision":%d,"permissions":{"read":true,"edit":true,"attach":false,"run_media":["image"],"operation_types":["node.create","node.update"]}}`, projectID, cloudEpisodeRev))
	})
	result := invoke(context.Background(), "canvas", "access", "--project", projectID, "--authorization-id", pin, "--json").result(t, true)
	access := result["canvas_access"].(map[string]any)
	perms := access["permissions"].(map[string]any)
	if access["revision"].(float64) != float64(cloudEpisodeRev) || perms["edit"] != true || perms["attach"] != false ||
		len(perms["operation_types"].([]any)) != 2 {
		t.Fatalf("project permissions were not returned: %v", result)
	}
}

func TestCanvasAccessRejectsAnotherContract(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"contract":"canvas-agent-v2","revision":3,"permissions":{"read":true,"edit":true,"attach":true,"run_media":[],"operation_types":[]}}`, projectID))
	})
	result := invoke(context.Background(), "canvas", "access", "--project", projectID, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "invalid_response")
}

func TestCanvasListFiltersByTitleAndReportsMissingRoute(t *testing.T) {
	var missing atomic.Bool
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if missing.Load() {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/cli/projects" || r.URL.Query().Get("q") != "第六集" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
		}
		jsonReply(w, 200, fmt.Sprintf(`{"items":[{"project_id":%q,"workspace_id":%q,"title":"第六集"}],"next_cursor":"next"}`, projectID, assetID))
	})
	result := invoke(context.Background(), "canvas", "list", "--query", "第六集", "--authorization-id", pin, "--json").result(t, true)
	page := result["canvas_projects"].(map[string]any)
	if page["next_cursor"] != "next" || page["items"].([]any)[0].(map[string]any)["project_id"] != projectID {
		t.Fatalf("project page not returned: %v", result)
	}
	missing.Store(true)
	result = invoke(context.Background(), "canvas", "list", "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "canvas_agent_unavailable")
}

func TestCanvasEditSendsOneAtomicBatchUnderTheRequestKey(t *testing.T) {
	var posts atomic.Int32
	var first atomic.Value
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + canvasAgentTestProject + "/operations":
			body, _ := io.ReadAll(r.Body)
			if posts.Add(1) == 1 {
				first.Store(string(body))
			} else if first.Load() != string(body) {
				t.Error("a repeated edit must replay identical request bytes")
			}
			var batch struct {
				Contract   string            `json:"contract"`
				Revision   uint64            `json:"expected_revision"`
				Operations []json.RawMessage `json:"operations"`
			}
			if json.Unmarshal(body, &batch) != nil || batch.Contract != "canvas-agent-v1" || batch.Revision != cloudEpisodeRev ||
				len(batch.Operations) != 2 || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Errorf("unexpected batch %s", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[{"op_id":"card","affected_ids":["script-01"]},{"op_id":"link","affected_ids":["script-to-shot"]}],"duplicate":%t,"request_sha256":%q}`,
				projectID, cloudEpisodeRequest, cloudEpisodeRev+1, posts.Load() > 1, cloudEpisodeHash))
		case "GET " + canvasAgentTestProject + "/operations/" + cloudEpisodeRequest:
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[],"duplicate":false}`, projectID, cloudEpisodeRequest, cloudEpisodeRev+1))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	spec := writeSpec(t, t.TempDir(), map[string]any{"operations": []any{
		map[string]any{"op_id": "card", "type": "node.create", "node_id": "script-01", "kind": "text", "text": "夜。邮差站在门外。"},
		map[string]any{"op_id": "link", "type": "connection.create", "connection_id": "script-to-shot", "source_node_id": "script-01", "target_node_id": "video-014"},
	}})
	args := []string{"canvas", "edit", "--project", projectID, "--revision", fmt.Sprint(cloudEpisodeRev), "--spec", spec,
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json"}
	result := invoke(context.Background(), args...).result(t, true)
	receipt := result["canvas_edit"].(map[string]any)
	if result["status"] != "succeeded" || receipt["duplicate"] != false || len(receipt["results"].([]any)) != 2 {
		t.Fatalf("edit receipt not returned: %v", result)
	}
	if again := invoke(context.Background(), args...).result(t, true); again["canvas_edit"].(map[string]any)["duplicate"] != true {
		t.Fatalf("replay was not reported: %v", again)
	}
	status := invoke(context.Background(), "canvas", "edit-status", "--project", projectID, "--request-id", cloudEpisodeRequest,
		"--authorization-id", pin, "--json").result(t, true)
	if status["canvas_edit"].(map[string]any)["operation_id"] != cloudEpisodeRequest {
		t.Fatalf("receipt lookup failed: %v", status)
	}
}

func TestCanvasEditRejectsMalformedBatchesBeforeAnyRequest(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	})
	for name, spec := range map[string]map[string]any{
		"empty":        {"operations": []any{}},
		"duplicate id": {"operations": []any{map[string]any{"op_id": "a", "type": "node.remove"}, map[string]any{"op_id": "a", "type": "node.remove"}}},
		"mixed undo":   {"operations": []any{map[string]any{"op_id": "a", "type": "operation.undo"}, map[string]any{"op_id": "b", "type": "node.remove"}}},
		"extra field":  {"operations": []any{map[string]any{"op_id": "a", "type": "node.remove"}}, "expected_revision": 1},
	} {
		path := writeSpec(t, t.TempDir(), spec)
		result := invoke(context.Background(), "canvas", "edit", "--project", projectID, "--revision", "3", "--spec", path,
			"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
		if result["error"].(map[string]any)["code"] != "invalid_canvas_operations" {
			t.Errorf("%s: %v", name, result)
		}
	}
}

func TestCanvasEditKeepsProjectConsentLinkAndRevisionConflict(t *testing.T) {
	var status atomic.Int32
	status.Store(403)
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		code := "cli_grant_required"
		if status.Load() == 409 {
			code = "canvas_revision_changed"
		}
		jsonReply(w, int(status.Load()), fmt.Sprintf(`{"error":{"code":%q,"message":"x"}}`, code))
	})
	spec := writeSpec(t, t.TempDir(), map[string]any{"operations": []any{map[string]any{"op_id": "a", "type": "node.remove", "node_id": "n"}}})
	args := []string{"canvas", "edit", "--project", projectID, "--revision", "3", "--spec", spec,
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json"}
	denied := invoke(context.Background(), args...).result(t, false)
	expectError(t, denied, "cli_grant_required")
	if link, _ := denied["authorization_url"].(string); !strings.HasSuffix(link, "/cli?project="+projectID) {
		t.Fatalf("missing project consent link: %v", denied)
	}
	status.Store(409)
	expectError(t, invoke(context.Background(), args...).result(t, false), "canvas_revision_changed")
}

func TestCanvasUploadStagesALocalFileForAttach(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != productionTestUploads {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		jsonReply(w, 200, fmt.Sprintf(`{"url":%q,"media_type":"image","upload_id":%q}`, "http://"+r.Host+productionTestUploads+"/"+assetID, assetID))
	})
	file := productionTestFile(t, filepath.Join(t.TempDir(), "front.png"), productionTestPNG(t))
	result := invoke(context.Background(), "canvas", "upload", "--project", projectID, "--file", file, "--authorization-id", pin, "--json").result(t, true)
	upload := result["canvas_upload"].(map[string]any)
	if result["status"] != "staged" || upload["upload_id"] != assetID || upload["kind"] != "image" || upload["media_type"] != "image/png" {
		t.Fatalf("staged upload not returned: %v", result)
	}
	text := productionTestFile(t, filepath.Join(t.TempDir(), "notes.txt"), []byte("x"))
	expectError(t, invoke(context.Background(), "canvas", "upload", "--project", projectID, "--file", text,
		"--authorization-id", pin, "--json").result(t, false), "invalid_reference")
}

func TestCanvasQuoteThenGenerateBindsTheApprovedBudgetToOneCard(t *testing.T) {
	const node = "image-014"
	base := canvasAgentTestProject + "/nodes/" + node
	run := func(status, extra string) string {
		return fmt.Sprintf(`{"run_id":%q,"project_id":%q,"node_id":%q,"kind":"image","status":%q,"asset_ids":[%s],"max_units":15,"duplicate":false}`,
			cloudEpisodeRunID, projectID, node, status, extra)
	}
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method == http.MethodPost && json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid request body")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST " + base + "/quote":
			if r.Header.Get("Idempotency-Key") != "" || body["contract"] != "canvas-agent-v1" || body["model_id"] != "draw/v1" ||
				body["quote_id"] != nil || body["input"].(map[string]any)["prompt"] != "夜色中的邮差" {
				t.Errorf("unexpected quote request %v", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"quote_id":%q,"project_id":%q,"node_id":%q,"model_id":"draw/v1","kind":"image","input_sha256":%q,"currency":"CNY_FEN","revision":%d,"max_units":15,"expires_at":"2026-12-01T00:00:00Z","price":{"resolution":"2K"}}`,
				cloudEpisodeQuoteID, projectID, node, cloudEpisodeHash, cloudEpisodeRev))
		case "POST " + base + "/runs":
			if r.Header.Get("Idempotency-Key") != cloudEpisodeRequest || body["quote_id"] != cloudEpisodeQuoteID ||
				body["currency"] != "CNY_FEN" || body["max_units"] != float64(15) {
				t.Errorf("unexpected run request %v", body)
			}
			jsonReply(w, 202, run("queued", ""))
		case "GET " + base + "/runs":
			if r.URL.Query().Get("request_id") != cloudEpisodeRequest {
				t.Error("lookup must use the original request ID")
			}
			jsonReply(w, 200, run("succeeded", fmt.Sprintf("%q", assetID)))
		case "GET " + base + "/runs/" + cloudEpisodeRunID:
			jsonReply(w, 200, strings.Replace(run("failed", ""), `"duplicate"`, `"error_code":"provider_failed","duplicate"`, 1))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	spec := writeSpec(t, t.TempDir(), map[string]any{"prompt": "夜色中的邮差", "ratio": "9:16"})
	common := []string{"--project", projectID, "--node", node, "--authorization-id", pin, "--json"}
	generation := append([]string{"--revision", fmt.Sprint(cloudEpisodeRev), "--model", "draw/v1", "--spec", spec}, common...)

	quote := invoke(context.Background(), append([]string{"canvas", "quote"}, generation...)...).result(t, true)
	if q := quote["node_quote"].(map[string]any); q["quote_id"] != cloudEpisodeQuoteID || q["max_units"] != float64(15) {
		t.Fatalf("quote not returned: %v", quote)
	}
	started := invoke(context.Background(), append([]string{"canvas", "generate", "--quote-id", cloudEpisodeQuoteID, "--currency", "CNY_FEN",
		"--budget-units", "15", "--request-id", cloudEpisodeRequest}, generation...)...).result(t, true)
	if started["status"] != "queued" || started["node_run"].(map[string]any)["run_id"] != cloudEpisodeRunID {
		t.Fatalf("run not started: %v", started)
	}
	done := invoke(context.Background(), append([]string{"canvas", "run-status", "--request-id", cloudEpisodeRequest}, common...)...).result(t, true)
	if done["status"] != "succeeded" || done["node_run"].(map[string]any)["asset_ids"].([]any)[0] != assetID {
		t.Fatalf("finished run not returned: %v", done)
	}
	failed := invoke(context.Background(), append([]string{"canvas", "run-status", "--run-id", cloudEpisodeRunID}, common...)...).result(t, false)
	expectError(t, failed, "canvas_node_run_failed")
	if failed["error_code"] != "provider_failed" || failed["node_run"] == nil {
		t.Fatalf("failure reason or original run was dropped: %v", failed)
	}
}

func TestCanvasGenerateRequiresAnApprovedQuoteAndBudget(t *testing.T) {
	spec := writeSpec(t, t.TempDir(), map[string]any{"prompt": "x"})
	pin := strings.Repeat("a", 64)
	result := invoke(context.Background(), "canvas", "generate", "--project", projectID, "--node", "image-014", "--revision", "3",
		"--model", "draw/v1", "--spec", spec, "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json")
	if result.code != 2 {
		t.Fatalf("generation without a quote and budget must be a usage error: %v", result)
	}
}

func TestCanvasSnapshotKeepsLayoutAndModelSettings(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"title":"第六集","revision":3,"can_edit":true,
			"groups":[{"id":"g1","title":"分镜","position":{"x":-40,"y":20},"size":{"width":760,"height":480}}],
			"nodes":[{"id":"image-014","kind":"image","group_id":"g1","position":{"x":12.5,"y":40},"size":{"width":472,"height":266},"settings":{"model":"draw/v1","count":1}}],
			"connections":[]}`, projectID))
	})
	result := invoke(context.Background(), "canvas", "inspect", "--project", projectID, "--authorization-id", pin, "--json").result(t, true)
	canvas := result["canvas"].(map[string]any)
	node := canvas["nodes"].([]any)[0].(map[string]any)
	group := canvas["groups"].([]any)[0].(map[string]any)
	if node["position"].(map[string]any)["x"] != 12.5 || node["size"].(map[string]any)["width"] != float64(472) ||
		node["settings"].(map[string]any)["model"] != "draw/v1" || group["position"].(map[string]any)["x"] != float64(-40) {
		t.Fatalf("layout or settings were dropped: %v", canvas)
	}
}

func TestCanvasRenameTrashAndAccountUsage(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "PATCH " + canvasAgentTestProject:
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["contract"] != "canvas-agent-v1" || body["title"] != "第七集" ||
				r.Header.Get("Idempotency-Key") != "" {
				t.Errorf("unexpected rename %v", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"title":"第七集","revision":%d,"trashed":false}`, projectID, cloudEpisodeRev+1))
		case "DELETE " + canvasAgentTestProject:
			if r.URL.Query().Get("expected_revision") != fmt.Sprint(cloudEpisodeRev) {
				t.Error("trash must carry the exact revision")
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"title":"第七集","revision":%d,"trashed":true}`, projectID, cloudEpisodeRev+1))
		case "GET /api/v1/cli/account/usage":
			jsonReply(w, 200, `{"storage":{"tier":"free","used_bytes":10,"limit_bytes":100,"daily_used":1,"daily_limit":20},"audio":{"logged_in":true,"unlimited":false,"daily_limit":5,"used_today":2}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	common := []string{"--project", projectID, "--revision", fmt.Sprint(cloudEpisodeRev), "--authorization-id", pin, "--json"}
	renamed := invoke(context.Background(), append([]string{"canvas", "rename", "--title", "第七集"}, common...)...).result(t, true)
	if change := renamed["canvas_project"].(map[string]any); change["title"] != "第七集" || change["trashed"] != false {
		t.Fatalf("rename receipt not returned: %v", renamed)
	}
	trashed := invoke(context.Background(), append([]string{"canvas", "trash"}, common...)...).result(t, true)
	if trashed["canvas_project"].(map[string]any)["trashed"] != true {
		t.Fatalf("trash receipt not returned: %v", trashed)
	}
	usage := invoke(context.Background(), "account", "usage", "--authorization-id", pin, "--json").result(t, true)
	if usage["account_usage"].(map[string]any)["audio"].(map[string]any)["used_today"] != float64(2) {
		t.Fatalf("usage not returned: %v", usage)
	}
	if missing := invoke(context.Background(), "canvas", "trash", "--project", projectID, "--authorization-id", pin, "--json"); missing.code != 2 {
		t.Fatalf("trash without a revision must be a usage error: %v", missing)
	}
}

func TestCanvasVersionsRestoreAndComments(t *testing.T) {
	const versionID = "0b8f5e64-1f0e-4a5f-9d5e-6c6a2f0b7a21"
	const commentID = "0c4b5f5e-7b3a-4c19-9a55-8e2f0b5d1a11"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/versions":
			jsonReply(w, 200, fmt.Sprintf(`{"versions":[{"id":%q,"project_id":%q,"name":"开场版","creator_name":"Editor","revision":3,"node_count":2,"connection_count":1,"created_at":"2026-01-02T03:04:05Z"}]}`, versionID, projectID))
		case "POST " + canvasAgentTestProject + "/versions/" + versionID + "/restore":
			if r.URL.Query().Get("expected_revision") != fmt.Sprint(cloudEpisodeRev) {
				t.Error("restore must carry the revision the caller read")
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"title":"第六集","revision":%d,"trashed":false}`, projectID, cloudEpisodeRev+1))
		case "GET " + canvasAgentTestProject + "/comments":
			jsonReply(w, 200, fmt.Sprintf(`{"comments":[{"id":%q,"project_id":%q,"author_name":"Editor","content":"第 3 镜的光太暗了","node_id":"video-014","resolved":false,"created_at":"2026-01-02T03:04:05Z"}]}`, commentID, projectID))
		case "POST " + canvasAgentTestProject + "/comments":
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("Idempotency-Key") != cloudEpisodeRequest || !strings.Contains(string(body), "第 3 镜的光太暗了") {
				t.Errorf("unexpected comment request %s", body)
			}
			jsonReply(w, 201, fmt.Sprintf(`{"id":%q,"project_id":%q,"author_name":"Editor","content":"第 3 镜的光太暗了","node_id":"video-014","resolved":false,"created_at":"2026-01-02T03:04:05Z"}`, cloudEpisodeRequest, projectID))
		case "PATCH " + canvasAgentTestProject + "/comments/" + commentID + "/resolve":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"resolved":true`) {
				t.Errorf("unexpected resolve body %s", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"id":%q,"project_id":%q,"author_name":"Editor","content":"第 3 镜的光太暗了","resolved":true,"created_at":"2026-01-02T03:04:05Z"}`, commentID, projectID))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	versions := invoke(context.Background(), "canvas", "versions", "--project", projectID, "--authorization-id", pin, "--json").result(t, true)
	page := versions["canvas_versions"].(map[string]any)["versions"].([]any)
	if len(page) != 1 || page[0].(map[string]any)["name"] != "开场版" {
		t.Fatalf("versions not returned: %v", versions)
	}
	restored := invoke(context.Background(), "canvas", "restore", "--project", projectID, "--version-id", versionID,
		"--revision", fmt.Sprint(cloudEpisodeRev), "--authorization-id", pin, "--json").result(t, true)
	if restored["canvas_project"].(map[string]any)["revision"] != float64(cloudEpisodeRev+1) {
		t.Fatalf("restore receipt not returned: %v", restored)
	}
	comments := invoke(context.Background(), "canvas", "comments", "--project", projectID, "--authorization-id", pin, "--json").result(t, true)
	if len(comments["canvas_comments"].(map[string]any)["comments"].([]any)) != 1 {
		t.Fatalf("comments not returned: %v", comments)
	}
	spec := writeSpec(t, t.TempDir(), map[string]any{"content": "第 3 镜的光太暗了", "node_id": "video-014"})
	created := invoke(context.Background(), "canvas", "comment", "--project", projectID, "--spec", spec,
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if created["canvas_comment"].(map[string]any)["id"] != cloudEpisodeRequest {
		t.Fatalf("comment not returned: %v", created)
	}
	resolved := invoke(context.Background(), "canvas", "comment-resolve", "--project", projectID,
		"--comment-id", commentID, "--resolved", "true", "--authorization-id", pin, "--json").result(t, true)
	if resolved["canvas_comment"].(map[string]any)["resolved"] != true {
		t.Fatalf("resolve receipt not returned: %v", resolved)
	}
	for _, bad := range [][]string{
		{"canvas", "restore", "--project", projectID, "--version-id", versionID, "--authorization-id", pin, "--json"},
		{"canvas", "comment-resolve", "--project", projectID, "--comment-id", commentID, "--authorization-id", pin, "--json"},
		{"canvas", "comment-resolve", "--project", projectID, "--comment-id", commentID, "--resolved", "yes", "--authorization-id", pin, "--json"},
	} {
		if out := invoke(context.Background(), bad...); out.code != 2 {
			t.Fatalf("expected a usage error for %v: %v", bad, out)
		}
	}
}

func TestCanvasChangesListsCollaboratorEdits(t *testing.T) {
	const opID = "6d2a8f0e-2c4b-4f77-9a1d-3b6c5e8f0a22"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != canvasAgentTestProject+"/changes" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return
		}
		if r.URL.Query().Get("after_revision") != fmt.Sprint(cloudEpisodeRev) || r.URL.Query().Get("limit") != "2" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"revision":%d,"next_revision":%d,"has_more":false,
			"changes":[{"revision":%d,"operation_id":%q,"author_name":"Editor","nodes":["script-01"],"connections":[],"created_at":"2026-01-02T03:04:05Z"}]}`,
			projectID, cloudEpisodeRev+1, cloudEpisodeRev+1, cloudEpisodeRev+1, opID))
	})
	result := invoke(context.Background(), "canvas", "changes", "--project", projectID,
		"--after-revision", fmt.Sprint(cloudEpisodeRev), "--limit", "2", "--authorization-id", pin, "--json").result(t, true)
	page := result["canvas_changes"].(map[string]any)
	changes := page["changes"].([]any)
	if len(changes) != 1 || page["next_revision"] != float64(cloudEpisodeRev+1) {
		t.Fatalf("changes not returned: %v", result)
	}
	change := changes[0].(map[string]any)
	if change["author_name"] != "Editor" || change["nodes"].([]any)[0] != "script-01" {
		t.Fatalf("change detail missing: %v", change)
	}
	if out := invoke(context.Background(), "canvas", "changes", "--project", projectID, "--limit", "500",
		"--authorization-id", pin, "--json"); out.code != 2 {
		t.Fatalf("an out-of-range limit must be a usage error: %v", out)
	}
}
