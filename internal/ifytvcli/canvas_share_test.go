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

func TestCanvasAccessReportsShareAndPurgeOptIns(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"contract":"canvas-agent-v1","revision":3,"permissions":{"read":true,"edit":false,"attach":false,"manage":true,"share":true,"purge":false,"run_media":[],"operation_types":[]}}`, projectID))
	})
	perms := invoke(context.Background(), "canvas", "access", "--project", projectID, "--authorization-id", pin, "--json").result(t, true)["canvas_access"].(map[string]any)["permissions"].(map[string]any)
	if perms["share"] != true || perms["purge"] != false {
		t.Fatalf("share and purge were not reported: %v", perms)
	}
}

func TestCanvasShareCommandsUseTheShareRoutes(t *testing.T) {
	const shareID = "0b0a5d5e-2f0f-4f4e-9f4b-0d6a3b1f2c3d"
	token := strings.Repeat("ab", 32)
	var seen []string
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/members":
			jsonReply(w, 200, `{"visibility":"private","can_manage":true,"created_by":7,"members":[],"available_members":[{"user_id":9,"username":"peer@example.test","display_name":"Peer","workspace_role":"member"}]}`)
		case "POST " + canvasAgentTestProject + "/members":
			if string(body) != `{"role":"viewer","user_id":9}` {
				t.Errorf("unexpected member body %s", body)
			}
			jsonReply(w, 200, `{"user_id":9,"username":"peer@example.test","role":"viewer","workspace_role":"member"}`)
		case "DELETE " + canvasAgentTestProject + "/members/9":
			jsonReply(w, 200, `{"removed":true}`)
		case "PATCH " + canvasAgentTestProject + "/visibility":
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"visibility":"public"}`, projectID))
		case "POST " + canvasAgentTestProject + "/shares":
			if string(body) != `{"allow_copy":true,"expires_in_days":7}` {
				t.Errorf("unexpected share body %s", body)
			}
			jsonReply(w, 201, fmt.Sprintf(`{"id":%q,"project_id":%q,"allow_copy":true,"expires_at":null,"view_count":0,"revoked_at":null,"created_at":"2026-01-01T00:00:00Z","share_path":"/canvas/share/%s"}`, shareID, projectID, token))
		case "GET " + canvasAgentTestProject + "/shares":
			jsonReply(w, 200, fmt.Sprintf(`{"shares":[{"id":%q,"project_id":%q,"allow_copy":true,"expires_at":null,"view_count":2,"revoked_at":null,"created_at":"2026-01-01T00:00:00Z","share_path":"/canvas/share/%s"}]}`, shareID, projectID, token))
		case "PATCH " + canvasAgentTestProject + "/shares/" + shareID:
			jsonReply(w, 200, fmt.Sprintf(`{"id":%q,"project_id":%q,"allow_copy":false,"expires_at":null,"view_count":2,"revoked_at":null,"created_at":"2026-01-01T00:00:00Z"}`, shareID, projectID))
		case "DELETE " + canvasAgentTestProject + "/shares/" + shareID:
			jsonReply(w, 200, `{"revoked":true}`)
		case "POST /api/v1/cli/shares/copy":
			var input map[string]string
			if json.Unmarshal(body, &input) != nil || input["share_token"] != token || input["title"] != "副本" || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Error("copy must send the title and link credential in the body with the original request key")
			}
			jsonReply(w, 201, fmt.Sprintf(`{"project_id":%q,"workspace_id":%q,"workspace_kind":"personal"}`, assetID, projectID))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	run := func(ok bool, args ...string) map[string]any {
		t.Helper()
		return invoke(context.Background(), append(append([]string{"canvas"}, args...), "--authorization-id", pin, "--json")...).result(t, ok)
	}
	members := run(true, "members", "--project", projectID)["canvas_share"].(map[string]any)
	if len(members["available_members"].([]any)) != 1 {
		t.Fatalf("members not returned: %v", members)
	}
	run(true, "member-add", "--project", projectID, "--user-id", "9", "--role", "viewer")
	run(true, "member-remove", "--project", projectID, "--user-id", "9")
	run(true, "visibility", "--project", projectID, "--visibility", "public")
	created := run(true, "share-create", "--project", projectID, "--allow-copy", "true", "--expires-days", "7")["canvas_share"].(map[string]any)
	if !strings.HasSuffix(created["share_url"].(string), "/canvas/share/"+token) {
		t.Fatalf("created link not returned: %v", created)
	}
	listed := run(true, "shares", "--project", projectID)["canvas_share"].(map[string]any)["shares"].([]any)[0].(map[string]any)
	if _, ok := listed["share_path"]; ok {
		t.Fatalf("listed shares must not repeat the link: %v", listed)
	}
	run(true, "share-update", "--project", projectID, "--share-id", shareID, "--allow-copy", "false")
	run(true, "share-revoke", "--project", projectID, "--share-id", shareID)
	copied := run(true, "share-copy", "--token", "https://example.test/canvas/share/"+token, "--title", "副本", "--request-id", cloudEpisodeRequest)
	if copied["project_id"] != assetID || copied["workspace_kind"] != "personal" {
		t.Fatalf("copy receipt not returned: %v", copied)
	}
	if len(seen) != 9 {
		t.Fatalf("unexpected request count %d: %v", len(seen), seen)
	}
}

func TestCanvasShareCommandsRejectIncompleteArguments(t *testing.T) {
	for _, args := range [][]string{
		{"canvas", "visibility", "--project", projectID, "--visibility", "team"},
		{"canvas", "member-add", "--project", projectID, "--user-id", "9"},
		{"canvas", "share-create", "--project", projectID, "--allow-copy", "true"},
		{"canvas", "share-create", "--project", projectID, "--allow-copy", "true", "--expires-days", "3"},
		{"canvas", "share-update", "--project", projectID, "--share-id", "0b0a5d5e-2f0f-4f4e-9f4b-0d6a3b1f2c3d"},
		{"canvas", "share-copy", "--token", "short", "--request-id", cloudEpisodeRequest},
		{"canvas", "purge", "--project", projectID, "--revision", "3"},
		{"canvas", "douyin-publish", "--project", projectID, "--asset", assetID, "--title", strings.Repeat("长", 21)},
		{"canvas", "douyin-status", "--project", projectID},
	} {
		result := invoke(context.Background(), append(args, "--authorization-id", "auth-1", "--json")...).result(t, false)
		expectError(t, result, "usage")
	}
}

func TestCanvasPurgeSendsRevisionAndExactTitle(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodDelete || r.URL.Path != canvasAgentTestProject+"/purge" || q.Get("expected_revision") != "4" || q.Get("confirm_title") != "第七集 终版" {
			t.Errorf("unexpected purge %s %s", r.Method, r.URL.String())
		}
		if q.Get("confirm_title") == "第七集 终版" {
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"purged":true}`, projectID))
			return
		}
		jsonReply(w, 409, `{"error":{"code":"purge_title_mismatch","message":"mismatch"}}`)
	})
	result := invoke(context.Background(), "canvas", "purge", "--project", projectID, "--revision", "4", "--confirm-title", "第七集 终版", "--authorization-id", pin, "--json").result(t, true)
	if result["status"] != "succeeded" || result["canvas_share"].(map[string]any)["purged"] != true {
		t.Fatalf("purge not confirmed: %v", result)
	}
}

func TestCanvasPurgeReportsMissingOptIn(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 403, `{"error":{"code":"canvas_purge_scope_required","message":"请运行 ifytv auth login","details":{"reauthorize_path":"/cli"}}}`)
	})
	result := invoke(context.Background(), "canvas", "purge", "--project", projectID, "--revision", "4", "--confirm-title", "Run", "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "canvas_purge_scope_required")
}

func TestCanvasDouyinPublishAndStatus(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + canvasAgentTestProject + "/douyin/publishes":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["asset_id"] != assetID || body["title"] != "成片" || body["visibility"] != float64(1) || body["allow_download"] != false || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Errorf("unexpected publish %v", body)
			}
			jsonReply(w, 202, fmt.Sprintf(`{"publish_id":12,"project_id":%q,"status":"publishing","title":"成片","visibility":1,"allow_download":false}`, projectID))
		case "GET " + canvasAgentTestProject + "/douyin/publishes":
			if r.URL.Query().Get("request_id") != cloudEpisodeRequest {
				t.Error("status must look up the original request key")
			}
			jsonReply(w, 200, fmt.Sprintf(`{"publish_id":12,"project_id":%q,"status":"success","title":"成片","visibility":1,"allow_download":false,"item_id":"7301"}`, projectID))
		case "GET " + canvasAgentTestProject + "/douyin/publishes/12":
			jsonReply(w, 200, fmt.Sprintf(`{"publish_id":12,"project_id":%q,"status":"success","title":"成片","visibility":1,"allow_download":false,"item_id":"7301"}`, projectID))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	result := invoke(context.Background(), "canvas", "douyin-publish", "--project", projectID, "--asset", assetID, "--title", "成片",
		"--allow-download", "false", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if result["status"] != "publishing" {
		t.Fatalf("publish not accepted: %v", result)
	}
	result = invoke(context.Background(), "canvas", "douyin-status", "--project", projectID, "--publish-id", "12", "--authorization-id", pin, "--json").result(t, true)
	if result["status"] != "success" || result["canvas_share"].(map[string]any)["item_id"] != "7301" {
		t.Fatalf("status not returned: %v", result)
	}
	result = invoke(context.Background(), "canvas", "douyin-status", "--project", projectID, "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	if result["request_id"] != cloudEpisodeRequest || result["status"] != "success" {
		t.Fatalf("original publication not found: %v", result)
	}
}

func TestCanvasDouyinPublishReportsUnboundAccount(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 409, `{"error":{"code":"douyin_not_bound","message":"未绑定抖音","details":{"bind_api":"/api/v1/douyin/qrcode"}}}`)
	})
	result := invoke(context.Background(), "canvas", "douyin-publish", "--project", projectID, "--asset", assetID, "--title", "成片", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "douyin_not_bound")
}

func TestCanvasDouyinPublishKeepsRequestKeyWhenReplyIsLost(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
			t.Error("publication must be sent once with the supplied request ID")
		}
		jsonReply(w, http.StatusGatewayTimeout, `{}`)
	})
	result := invoke(context.Background(), "canvas", "douyin-publish", "--project", projectID, "--asset", assetID, "--title", "成片", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "douyin_publish_uncertain")
	if result["request_id"] != cloudEpisodeRequest {
		t.Fatal("losing the submission response must preserve the original request ID")
	}
}
