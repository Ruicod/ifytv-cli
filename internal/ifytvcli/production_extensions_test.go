package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEpisodeValidateOfflineDoesNotNeedAnAccount(t *testing.T) {
	t.Setenv("IFYTV_BASE_URL", "not a site")
	plan := map[string]any{"episode_id": cloudEpisodeID, "plan_version": 1, "ratio": "9:16",
		"scenes": []any{}, "entities": []any{}, "shots": []any{}, "steps": []any{}}
	path := writeSpec(t, t.TempDir(), plan)
	result := invoke(context.Background(), "episode", "validate", "--spec", path, "--json").result(t, true)
	if result["status"] != "ready" || result["episode_plan"].(map[string]any)["episode_id"] != cloudEpisodeID {
		t.Fatalf("missing offline plan summary: %v", result)
	}
}

func TestEpisodePreflightUsesBoundProjectAndReportsInvalidFields(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != cloudEpisodePath+"/validate" ||
			r.Header.Get("Idempotency-Key") != "" {
			t.Error("plan preflight must use the read-only validation route")
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"valid":false,"errors":[{"path":"steps[0].config.model","code":"model_not_available"}]}`, projectID))
	})
	path := writeSpec(t, t.TempDir(), map[string]any{"episode_id": cloudEpisodeID, "plan_version": 1,
		"ratio": "9:16", "scenes": []any{}, "entities": []any{}, "shots": []any{}, "steps": []any{}})
	result := invoke(context.Background(), "episode", "validate", "--spec", path,
		"--project", projectID, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "invalid_episode_plan")
	report, ok := result["episode_preflight"].(map[string]any)
	if !ok || report["valid"] != false || len(report["errors"].([]any)) != 1 {
		t.Fatalf("field errors not returned: %v", result)
	}
}

func TestEpisodeReviewSeparatesUnverifiedDialogueFromFailure(t *testing.T) {
	const checkPath = cloudEpisodePath + "/" + cloudEpisodeRunID + "/checks/" + cloudEpisodeQuoteID
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != checkPath {
			t.Error("review status should only retrieve the existing check")
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"run_id":%q,"check_id":%q,"asset_id":%q,"timeline_hash":%q,"status":"succeeded","items":[{"line_id":"line01","shot_id":"shot01","type":"voice","status":"unverified","evidence_asset_ids":[]}]}`, projectID, cloudEpisodeRunID, cloudEpisodeQuoteID, assetID, cloudEpisodeHash))
	})
	result := invoke(context.Background(), "episode", "review", "--project", projectID, "--run-id",
		cloudEpisodeRunID, "--check-id", cloudEpisodeQuoteID, "--authorization-id", pin, "--json").result(t, true)
	checks := result["episode_review"].(map[string]any)["items"].([]any)
	if checks[0].(map[string]any)["status"] != "unverified" {
		t.Fatalf("unsupported verification was treated as a pass: %v", result)
	}
}

func TestLibraryAttachChecksPinnedVersion(t *testing.T) {
	const path = "/api/v1/cli/projects/" + projectID + "/library/邮差/attach"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
			t.Error("attach must target the exact shared version and key")
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"item":{"entity_id":"邮差","kind":"character","name":"邮差","version":2,"aliases":[],"description":"Yellow scarf","baseline_asset_ids":[%q]}}`, projectID, assetID))
	})
	result := invoke(context.Background(), "library", "attach", "--project", projectID, "--entity", "邮差",
		"--version", "1", "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "invalid_response")
	if result["library_asset"] != nil {
		t.Fatalf("a different asset version was adopted: %v", result)
	}
}

func TestEpisodeReviseRejectsRevisionOfAnotherEpisodeInSameProject(t *testing.T) {
	var patched atomic.Int32
	old := cloudRunFixture("succeeded", "done")
	old = strings.TrimSuffix(old, "}") + fmt.Sprintf(`,"artifact":{"asset_id":%q,"node_id":"final"}}`, assetID)
	replacement := cloudRunFixture("planned", "execute")
	replacement = strings.ReplaceAll(replacement, cloudEpisodeID, assetID)
	replacement = strings.ReplaceAll(replacement, cloudEpisodeHash, strings.Repeat("b", 64))
	replacement = strings.ReplaceAll(replacement, `"plan_version":1`, `"plan_version":2`)
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + cloudEpisodePath + "/" + cloudEpisodeRunID:
			jsonReply(w, 200, old)
		case "PATCH " + cloudEpisodePath + "/" + cloudEpisodeRunID + "/edits":
			patched.Add(1)
			jsonReply(w, 200, `{"run":`+replacement+`,"invalidated_steps":["s01-video"],"reused_steps":[]}`)
		default:
			t.Error("unexpected revision request", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	path := writeSpec(t, t.TempDir(), map[string]any{"changes": []any{
		map[string]any{"op": "patch_shot", "target_id": "s01", "value": map[string]any{"description": "Keep the original scene"}},
	}})
	result := invoke(context.Background(), "episode", "revise", "--project", projectID, "--run-id", cloudEpisodeRunID,
		"--revision", strconv.FormatUint(cloudEpisodeRev-1, 10), "--plan-hash", cloudEpisodeHash, "--spec", path,
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "invalid_response")
	if result["episode_run"] != nil || patched.Load() != 1 {
		t.Fatalf("revision was not tied to the original episode: %v", result)
	}
}

func TestEpisodePlanRecoversPreviouslyAcceptedDraftAfterValidatorUpgrade(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != cloudEpisodePath+"/"+cloudEpisodeRunID {
			t.Error("previously accepted draft should only be read")
			http.NotFound(w, r)
			return
		}
		jsonReply(w, 200, cloudRunFixture("planned", "execute"))
	})
	ctx := context.Background()
	path := writeSpec(t, t.TempDir(), map[string]any{
		"episode_id": cloudEpisodeID, "plan_version": 1, "ratio": "9:16", "scenes": []any{map[string]any{"scene_id": "scene1"}},
		"entities": []any{}, "shots": []any{}, "steps": []any{},
	})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(struct {
		ExpectedRevision uint64          `json:"expected_revision"`
		Plan             json.RawMessage `json:"plan"`
	}{cloudEpisodeRev, raw})
	if err != nil {
		t.Fatal(err)
	}
	scope := digest([]byte(os.Getenv("IFYTV_BASE_URL") + "\x00" + productionTestScope))
	name := digest([]byte(projectID + "\x00plan\x00" + cloudEpisodeRequest))
	record, problem := lockState(ctx, "production-requests", scope, name)
	if problem != nil {
		t.Fatal(problem)
	}
	problem = record.writeJSON(productionRequestRecord{
		Version: 1, RequestHash: digest(append([]byte(cloudEpisodePath+"\x00"), payload...)),
		RunID: cloudEpisodeRunID, EpisodeID: cloudEpisodeID, PlanVersion: 1, PlanHash: cloudEpisodeHash,
	}, "test")
	record.unlock()
	if problem != nil {
		t.Fatal(problem)
	}
	invoke(ctx, "episode", "plan", "--project", projectID, "--revision", strconv.FormatUint(cloudEpisodeRev, 10),
		"--spec", path, "--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	expectError(t, invoke(ctx, "episode", "validate", "--spec", path, "--json").result(t, false), "invalid_episode_plan")
}

func TestEpisodeEventsFollowsOriginalRunSequence(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != cloudEpisodePath+"/"+cloudEpisodeRunID+"/events" ||
			r.URL.Query().Get("after_seq") != "32" || r.URL.Query().Get("limit") != "12" {
			t.Error("unexpected incremental event request", r.URL)
		}
		jsonReply(w, 200, `{"events":[{"seq":33,"type":"step.running","step_id":"s1-video","delta":{"status":"running"}}],"next_seq":33,"snapshot_required":false}`)
	})
	result := invoke(context.Background(), "episode", "events", "--project", projectID, "--run-id", cloudEpisodeRunID,
		"--after-seq", "32", "--limit", "12", "--authorization-id", pin, "--json").result(t, true)
	page := result["episode_events"].(map[string]any)
	if page["next_seq"] != float64(33) || page["snapshot_required"] != false {
		t.Fatalf("invalid event continuation: %v", result)
	}
}

func TestEpisodeRenderStatusReturnsBoundAssetAndTimelineForReview(t *testing.T) {
	const route = cloudEpisodePath + "/" + cloudEpisodeRunID + "/renders/" + cloudEpisodeQuoteID
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != route {
			t.Error("unexpected render request", r.URL)
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"run_id":%q,"render_id":%q,"asset_id":%q,"timeline_hash":%q,"status":"succeeded","duration_ms":30000}`,
			projectID, cloudEpisodeRunID, cloudEpisodeQuoteID, assetID, cloudEpisodeHash))
	})
	result := invoke(context.Background(), "episode", "render-status", "--project", projectID, "--run-id", cloudEpisodeRunID,
		"--render-id", cloudEpisodeQuoteID, "--authorization-id", pin, "--json").result(t, true)
	r := result["episode_render"].(map[string]any)
	if r["asset_id"] != assetID || r["timeline_hash"] != cloudEpisodeHash || r["status"] != "succeeded" {
		t.Fatalf("the render reply did not provide the evidence IDs: %v", result)
	}
}
