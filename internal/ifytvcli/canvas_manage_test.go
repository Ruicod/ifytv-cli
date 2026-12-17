package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const manageTestFolder = "5d2f6c1a-8b7e-4c3d-9a1b-2c3d4e5f6a7b"

func decodeTestBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	var out map[string]any
	if len(body) > 0 && json.Unmarshal(body, &out) != nil {
		t.Errorf("request body is not JSON: %s", body)
	}
	return out
}

func TestCanvasCopyTransferPinAndMove(t *testing.T) {
	copied := "7a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		body := decodeTestBody(t, r)
		switch r.Method + " " + r.URL.Path {
		case "POST " + canvasAgentTestProject + "/copy":
			if r.Header.Get("Idempotency-Key") != cloudEpisodeRequest || body["workspace_id"] != assetID || body["title"] != "副本" {
				t.Errorf("unexpected copy %v %s", body, r.Header.Get("Idempotency-Key"))
			}
			jsonReply(w, 201, fmt.Sprintf(`{"project_id":%q,"source_project_id":%q,"workspace_id":%q,"workspace_kind":"team","title":"副本","duplicate":false}`, copied, projectID, assetID))
		case "POST " + canvasAgentTestProject + "/transfer":
			if body["contract"] != "canvas-agent-v1" || body["expected_revision"] != float64(cloudEpisodeRev) || body["workspace_id"] != assetID {
				t.Errorf("unexpected transfer %v", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"workspace_id":%q,"folder_id":null,"title":"第一集","revision":%d}`, projectID, assetID, cloudEpisodeRev+1))
		case "PUT " + canvasAgentTestProject + "/pin":
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"pinned":%v}`, projectID, body["pinned"]))
		case "PUT " + canvasAgentTestProject + "/folder":
			folder, _ := body["folder_id"].(string)
			if _, present := body["folder_id"]; !present {
				t.Error("folder_id must be sent, null for the root")
			}
			value := "null"
			if folder != "" {
				value = `"` + folder + `"`
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"workspace_id":%q,"folder_id":%s,"title":"第一集","revision":%d}`, projectID, assetID, value, cloudEpisodeRev+1))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	rev := fmt.Sprint(cloudEpisodeRev)
	result := invoke(context.Background(), "canvas", "copy", "--project", projectID, "--workspace", assetID, "--title", "副本", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	manage := result["canvas_manage"].(map[string]any)
	if manage["copy"].(map[string]any)["project_id"] != copied || result["project_id"] != copied || result["status"] != "succeeded" {
		t.Fatalf("copy not reported: %v", result)
	}
	result = invoke(context.Background(), "canvas", "transfer", "--project", projectID, "--workspace", assetID, "--revision", rev, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["placement"].(map[string]any)["workspace_id"] != assetID {
		t.Fatalf("transfer not reported: %v", result)
	}
	result = invoke(context.Background(), "canvas", "pin", "--project", projectID, "--pinned", "false", "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["pin"].(map[string]any)["pinned"] != false {
		t.Fatalf("pin not reported: %v", result)
	}
	result = invoke(context.Background(), "canvas", "move", "--project", projectID, "--revision", rev, "--folder-id", manageTestFolder, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["placement"].(map[string]any)["folder_id"] != manageTestFolder {
		t.Fatalf("move not reported: %v", result)
	}
	result = invoke(context.Background(), "canvas", "move", "--project", projectID, "--revision", rev, "--root", "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["placement"].(map[string]any)["folder_id"] != nil {
		t.Fatalf("root move not reported: %v", result)
	}
}

func TestCanvasManageRejectsBadArgumentsBeforeAnyRequest(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected, got %s %s", r.Method, r.URL.Path)
	})
	for _, args := range [][]string{
		{"canvas", "copy", "--project", projectID},
		{"canvas", "transfer", "--project", projectID, "--revision", "3"},
		{"canvas", "pin", "--project", projectID, "--pinned", "yes"},
		{"canvas", "move", "--project", projectID, "--revision", "3"},
		{"canvas", "move", "--project", projectID, "--revision", "3", "--root", "--folder-id", manageTestFolder},
		{"canvas", "folders"},
		{"canvas", "folder-rename", "--folder-id", "x", "--name", "a"},
		{"canvas", "cover", "--project", projectID, "--revision", "3", "--request-id", cloudEpisodeRequest},
		{"canvas", "cover", "--project", projectID, "--revision", "3", "--request-id", cloudEpisodeRequest, "--automatic", "--node", "a"},
		{"canvas", "template", "--project", projectID, "--revision", "3", "--request-id", cloudEpisodeRequest},
		{"canvas", "restore-trash", "--project", projectID},
		{"canvas", "version", "--project", projectID},
		{"canvas", "version-create", "--project", projectID, "--request-id", cloudEpisodeRequest, "--name", strings.Repeat("长", 54)},
		{"canvas", "comment-delete", "--project", projectID},
		{"canvas", "history", "--project", projectID, "--limit", "500"},
	} {
		args = append(args, "--authorization-id", pin, "--json")
		result := invoke(context.Background(), args...).result(t, false)
		expectError(t, result, "usage")
	}
	expectError(t, invoke(context.Background(), "canvas", "trash-list", "--json").result(t, false), "usage")
}

func TestCanvasFoldersAndTrash(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		body := decodeTestBody(t, r)
		folder := fmt.Sprintf(`{"id":%q,"workspace_id":%q,"name":%q,"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"}`, manageTestFolder, assetID, "成片")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/cli/folders":
			if r.URL.Query().Get("workspace_id") != assetID {
				t.Errorf("missing workspace %s", r.URL.RawQuery)
			}
			jsonReply(w, 200, `{"folders":[`+folder+`]}`)
		case "POST /api/v1/cli/folders":
			if r.Header.Get("Idempotency-Key") != manageTestFolder || body["name"] != "成片" {
				t.Errorf("unexpected create %v", body)
			}
			jsonReply(w, 201, folder)
		case "PATCH /api/v1/cli/folders/" + manageTestFolder:
			jsonReply(w, 200, folder)
		case "DELETE /api/v1/cli/folders/" + manageTestFolder:
			jsonReply(w, 200, fmt.Sprintf(`{"folder_id":%q,"deleted":true}`, manageTestFolder))
		case "GET /api/v1/cli/trash":
			jsonReply(w, 200, fmt.Sprintf(`{"items":[{"project_id":%q,"workspace_id":%q,"title":"旧","revision":5,"deleted_at":"2026-12-01T00:00:00Z"}],"truncated":false}`, projectID, assetID))
		case "POST " + canvasAgentTestProject + "/trash/restore":
			if body["expected_revision"] != float64(5) {
				t.Errorf("unexpected restore %v", body)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"title":"旧","revision":6,"trashed":false}`, projectID))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	result := invoke(context.Background(), "canvas", "folders", "--workspace", assetID, "--authorization-id", pin, "--json").result(t, true)
	if len(result["canvas_manage"].(map[string]any)["folders"].([]any)) != 1 {
		t.Fatalf("folders not listed: %v", result)
	}
	invoke(context.Background(), "canvas", "folder-create", "--workspace", assetID, "--name", "成片", "--request-id", manageTestFolder, "--authorization-id", pin, "--json").result(t, true)
	invoke(context.Background(), "canvas", "folder-rename", "--folder-id", manageTestFolder, "--name", "成片", "--authorization-id", pin, "--json").result(t, true)
	// A reply naming a different folder is rejected.
	result = invoke(context.Background(), "canvas", "folder-rename", "--folder-id", manageTestFolder, "--name", "终版", "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "invalid_response")
	result = invoke(context.Background(), "canvas", "folder-delete", "--folder-id", manageTestFolder, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["deleted"].(map[string]any)["kind"] != "folder" {
		t.Fatalf("delete not reported: %v", result)
	}
	result = invoke(context.Background(), "canvas", "trash-list", "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["trash"].(map[string]any)["items"].([]any)[0].(map[string]any)["revision"] != float64(5) {
		t.Fatalf("trash not listed: %v", result)
	}
	result = invoke(context.Background(), "canvas", "restore-trash", "--project", projectID, "--revision", "5", "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_project"].(map[string]any)["trashed"] != false {
		t.Fatalf("restore not reported: %v", result)
	}
}

func TestCanvasCoverTemplateVersionsCommentDeleteAndHistory(t *testing.T) {
	version := "2c9d8e7f-6a5b-4c3d-8e1f-0a9b8c7d6e5f"
	comment := "3d0e9f8a-7b6c-4d5e-9f2a-1b0c9d8e7f6a"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		body := decodeTestBody(t, r)
		versionReply := fmt.Sprintf(`{"id":%q,"project_id":%q,"name":"定稿","creator_name":"Editor","revision":%d,"node_count":2,"connection_count":0,"created_at":"2026-12-01T00:00:00Z"}`, version, projectID, cloudEpisodeRev)
		switch r.Method + " " + r.URL.Path {
		case "POST " + canvasAgentTestProject + "/operations":
			ops := body["operations"].([]any)
			op := ops[0].(map[string]any)
			if len(ops) != 1 || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Errorf("unexpected batch %v", body)
			}
			switch op["type"] {
			case "project.cover":
				if op["node_id"] != "still" || op["item_id"] != "take-1" {
					t.Errorf("unexpected cover %v", op)
				}
			case "project.template":
				if op["template"] != true {
					t.Errorf("unexpected template %v", op)
				}
			default:
				t.Errorf("unexpected op %v", op)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[{"op_id":%q,"affected_ids":[]}],"duplicate":false}`,
				projectID, cloudEpisodeRequest, cloudEpisodeRev+1, op["op_id"]))
		case "POST " + canvasAgentTestProject + "/versions":
			if r.Header.Get("Idempotency-Key") != version || body["name"] != "定稿" {
				t.Errorf("unexpected version %v", body)
			}
			jsonReply(w, 201, versionReply)
		case "GET " + canvasAgentTestProject + "/versions/" + version:
			jsonReply(w, 200, versionReply)
		case "DELETE " + canvasAgentTestProject + "/comments/" + comment:
			jsonReply(w, 200, fmt.Sprintf(`{"comment_id":%q,"deleted":true}`, comment))
		case "GET " + canvasAgentTestProject + "/generations":
			if r.URL.Query().Get("limit") != "20" {
				t.Errorf("unexpected limit %s", r.URL.RawQuery)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"generations":[{"generation_id":%q,"node_id":"still","kind":"image","status":"succeeded","task_id":"","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z"}],"records":[{"id":"g1","data":{"projectId":%q},"updated_at":"2026-12-01T00:00:00Z"}]}`, projectID, version, projectID))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	rev := fmt.Sprint(cloudEpisodeRev)
	result := invoke(context.Background(), "canvas", "cover", "--project", projectID, "--revision", rev, "--node", "still", "--item-id", "take-1", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_edit"].(map[string]any)["revision"] != float64(cloudEpisodeRev+1) {
		t.Fatalf("cover not applied: %v", result)
	}
	invoke(context.Background(), "canvas", "template", "--project", projectID, "--revision", rev, "--template", "true", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	result = invoke(context.Background(), "canvas", "version-create", "--project", projectID, "--name", "定稿", "--request-id", version, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["version"].(map[string]any)["id"] != version {
		t.Fatalf("version not created: %v", result)
	}
	result = invoke(context.Background(), "canvas", "version", "--project", projectID, "--version-id", version, "--authorization-id", pin, "--json").result(t, true)
	if result["canvas_manage"].(map[string]any)["version"].(map[string]any)["creator_name"] != "Editor" || result["status"] != nil {
		t.Fatalf("version not read: %v", result)
	}
	invoke(context.Background(), "canvas", "comment-delete", "--project", projectID, "--comment-id", comment, "--authorization-id", pin, "--json").result(t, true)
	result = invoke(context.Background(), "canvas", "history", "--project", projectID, "--limit", "20", "--authorization-id", pin, "--json").result(t, true)
	history := result["canvas_manage"].(map[string]any)["history"].(map[string]any)
	if len(history["generations"].([]any)) != 1 || len(history["records"].([]any)) != 1 {
		t.Fatalf("history not read: %v", result)
	}
}
