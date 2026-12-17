package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const nativeWorkflowFixture = "canvas-native-v1"

func TestCanvasNativeDraftRequiresServerPreflight(t *testing.T) {
	var plans, checks atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case cloudEpisodePath + "/validate":
			checks.Add(1)
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"valid":true,"errors":[]}`, projectID))
		case cloudEpisodePath:
			plans.Add(1)
			jsonReply(w, 201, cloudRunFixture("planned", "execute"))
		default:
			t.Error("unexpected request:", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	spec := writeSpec(t, t.TempDir(), map[string]any{
		"episode_id": cloudEpisodeID, "plan_version": 1, "ratio": "9:16",
		"workflow": nativeWorkflowFixture, "canvas_phase": "draft",
		"scenes":   []any{map[string]any{"scene_id": "sc01", "order": 1, "script": "雨夜的第一声钟。"}},
		"entities": []any{}, "shots": []any{}, "steps": []any{},
	})
	result := invoke(context.Background(), "episode", "plan", "--project", projectID,
		"--revision", strconv.FormatUint(cloudEpisodeRev, 10), "--spec", spec, "--request-id",
		cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "canvas_workflow_unavailable")
	if checks.Load() != 1 || plans.Load() != 0 {
		t.Fatalf("legacy site admitted a native plan: checks=%d plans=%d", checks.Load(), plans.Load())
	}
}

func TestCanvasNativePlanReturnsNativeCardIDs(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case cloudEpisodePath + "/validate":
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"valid":true,"errors":[],"workflow":%q,"canvas_phase":"draft"}`, projectID, nativeWorkflowFixture))
		case cloudEpisodePath:
			var body struct {
				Plan struct {
					Workflow string `json:"workflow"`
				} `json:"plan"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Plan.Workflow != nativeWorkflowFixture {
				t.Error("the native draft profile was not sent with the plan")
			}
			base := strings.TrimSuffix(cloudRunFixture("planned", "fix_input"), "}")
			jsonReply(w, 201, base+`,"workflow":"canvas-native-v1","canvas_phase":"draft","canvas_layout":{
				"groups":{"script":"g-script","characters":"g-characters","storyboard":"g-storyboard","images":"g-images","video":"g-video","post":"g-post"},
				"script_node_ids":["text-sc01"],"storyboard_node_ids":{"s01":"text-s01"}}}`)
		default:
			t.Error("unexpected request:", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	spec := writeSpec(t, t.TempDir(), map[string]any{
		"episode_id": cloudEpisodeID, "plan_version": 1, "ratio": "9:16",
		"workflow": nativeWorkflowFixture, "canvas_phase": "draft",
		"scenes":   []any{map[string]any{"scene_id": "sc01", "order": 1, "script": "雨夜的第一声钟。"}},
		"entities": []any{}, "shots": []any{map[string]any{
			"shot_id": "s01", "scene_id": "sc01", "order": 1, "duration_ms": 5000,
			"description": "钟声响起。", "reference_bindings": []any{}, "lines": []any{},
		}}, "steps": []any{},
	})
	result := invoke(context.Background(), "episode", "plan", "--project", projectID,
		"--revision", strconv.FormatUint(cloudEpisodeRev, 10), "--spec", spec, "--request-id",
		cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	run, ok := result["episode_run"].(map[string]any)
	if !ok || run["canvas_phase"] != "draft" || run["canvas_layout"] == nil {
		t.Fatalf("the native card layout was lost: %v", result)
	}
}

func TestCanvasNativeResumeRejectsLegacyRunBeforePost(t *testing.T) {
	var reads, posts atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloudEpisodePath+"/"+cloudEpisodeRunID && r.Method == http.MethodGet {
			reads.Add(1)
			jsonReply(w, 200, cloudRunFixture("planned", "execute"))
			return
		}
		posts.Add(1)
		http.NotFound(w, r)
	})
	result := invoke(context.Background(), "episode", "resume", "--project", projectID, "--run-id",
		cloudEpisodeRunID, "--revision", strconv.FormatUint(cloudEpisodeRev, 10), "--plan-hash",
		cloudEpisodeHash, "--request-id", cloudEpisodeRequest, "--canvas-native",
		"--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "canvas_workflow_unavailable")
	if reads.Load() != 1 || posts.Load() != 0 {
		t.Fatalf("resume contacted a legacy mutation: reads=%d posts=%d", reads.Load(), posts.Load())
	}
}

func TestCanvasNativeSavesBlockedCardsWithoutAllowingGeneration(t *testing.T) {
	const modelIssue = `{"path":"steps[0].config.model","code":"model_not_available","message":"Model is unavailable."}`
	var invalidRef atomic.Bool
	var saves, generationPosts atomic.Int32
	detail := cloudEpisodePath + "/" + cloudEpisodeRunID
	steps := `[{"step_id":"clip","kind":"video","shot_id":"s01","node_id":"video-s01","status":"blocked","output_asset_ids":[]},
		{"step_id":"render","kind":"render","node_id":"video-render","status":"waiting_dependencies","output_asset_ids":[]},
		{"step_id":"publish","kind":"publish","node_id":"video-final","status":"waiting_dependencies","output_asset_ids":[]}]`
	receipt := strings.TrimSuffix(strings.Replace(cloudRunFixture("blocked", "fix_input"), `"steps":[]`, `"steps":`+steps, 1), "}") +
		`,"workflow":"canvas-native-v1","canvas_phase":"production","canvas_layout":{
			"groups":{"script":"g-script","characters":"g-characters","storyboard":"g-storyboard","images":"g-images","video":"g-video","post":"g-post"},
			"script_node_ids":["text-sc01"],"storyboard_node_ids":{"s01":"text-s01"},"publish_node_id":"video-final"},"plan_issues":[` + modelIssue + `]}`
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + cloudEpisodePath + "/validate":
			issues := modelIssue
			if invalidRef.Load() {
				issues += `,{"path":"steps[0].config.reference_asset_ids[0]","code":"invalid_reference"}`
			}
			jsonReply(w, http.StatusOK, fmt.Sprintf(`{"project_id":%q,"valid":false,"errors":[%s],"workflow":%q,"canvas_phase":"production"}`, projectID, issues, nativeWorkflowFixture))
		case "POST " + cloudEpisodePath:
			saves.Add(1)
			jsonReply(w, http.StatusCreated, receipt)
		case "GET " + detail:
			jsonReply(w, http.StatusOK, receipt)
		case "POST " + detail + "/quote", "POST " + detail + "/resume":
			generationPosts.Add(1)
			http.Error(w, "unsafe request", http.StatusBadRequest)
		default:
			t.Error("unexpected request:", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	step := func(id, kind string, deps []string) map[string]any {
		return map[string]any{"step_id": id, "kind": kind, "depends_on": deps, "output_slots": []string{"asset"}, "config": map[string]any{}}
	}
	clip := step("clip", "video", []string{})
	clip["shot_id"] = "s01"
	spec := writeSpec(t, t.TempDir(), map[string]any{
		"episode_id": cloudEpisodeID, "plan_version": 1, "ratio": "16:9",
		"workflow": nativeWorkflowFixture, "canvas_phase": "production",
		"scenes":   []any{map[string]any{"scene_id": "sc01", "order": 1, "script": "门快关了。"}},
		"entities": []any{}, "shots": []any{map[string]any{
			"shot_id": "s01", "scene_id": "sc01", "order": 1, "duration_ms": 10000,
			"description": "他们跑向大门。", "reference_bindings": []any{}, "lines": []any{},
		}},
		"steps": []any{clip, step("render", "render", []string{"clip"}), step("publish", "publish", []string{"render"})},
	})
	common := []string{"--project", projectID, "--authorization-id", pin, "--json"}
	validate := append([]string{"episode", "validate", "--spec", spec}, common...)
	plan := append([]string{"episode", "plan", "--spec", spec, "--revision", strconv.FormatUint(cloudEpisodeRev, 10), "--request-id", cloudEpisodeRequest}, common...)
	expectError(t, invoke(context.Background(), validate...).result(t, false), "invalid_episode_plan")
	invalidRef.Store(true)
	expectError(t, invoke(context.Background(), plan...).result(t, false), "invalid_episode_plan")
	if saves.Load() != 0 {
		t.Fatal("an invalid asset reference reached plan save")
	}
	invalidRef.Store(false)
	result := invoke(context.Background(), plan...).result(t, true)
	run, _ := result["episode_run"].(map[string]any)
	if saves.Load() != 1 || run["status"] != "blocked" || run["canvas_layout"] == nil || run["plan_issues"] == nil {
		t.Fatalf("blocked card save did not preserve the layout and issues: %v", result)
	}
	quote := append([]string{"episode", "quote", "--run-id", cloudEpisodeRunID, "--plan-hash", cloudEpisodeHash, "--canvas-native"}, common...)
	resume := append([]string{"episode", "resume", "--run-id", cloudEpisodeRunID, "--plan-hash", cloudEpisodeHash,
		"--canvas-native", "--revision", strconv.FormatUint(cloudEpisodeRev+1, 10), "--request-id", cloudEpisodeQuoteID}, common...)
	expectError(t, invoke(context.Background(), quote...).result(t, false), "canvas_workflow_not_ready")
	expectError(t, invoke(context.Background(), resume...).result(t, false), "canvas_workflow_not_ready")
	if generationPosts.Load() != 0 {
		t.Fatal("blocked plan reached a quote or resume mutation")
	}
}

func TestCanvasNativeResumeConfirmsAllCardsAndKeepsProfile(t *testing.T) {
	var reads, posts atomic.Int32
	var conflict atomic.Bool
	detail := cloudEpisodePath + "/" + cloudEpisodeRunID
	firstSteps := `[{"step_id":"s01-video","kind":"video","shot_id":"s01","node_id":"video-s01","status":"succeeded","output_asset_ids":[]}]`
	lastSteps := `[{"step_id":"render","kind":"render","node_id":"video-render","status":"waiting_dependencies","output_asset_ids":[]},
		{"step_id":"publish","kind":"publish","node_id":"video-final","status":"waiting_dependencies","output_asset_ids":[]}]`
	run := func(steps, cursor string) string {
		body := strings.TrimSuffix(strings.Replace(cloudRunFixture("planned", "execute"), `"steps":[]`, `"steps":`+steps, 1), "}")
		return body + `,"workflow":"canvas-native-v1","canvas_phase":"production","canvas_layout":{
			"groups":{"script":"g-script","characters":"g-characters","storyboard":"g-storyboard","images":"g-images","video":"g-video","post":"g-post"},
			"script_node_ids":["text-sc01"],"storyboard_node_ids":{"s01":"text-s01"},"publish_node_id":"video-final"},"next_cursor":` + strconv.Quote(cursor) + "}"
	}
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + detail:
			reads.Add(1)
			if r.URL.Query().Get("cursor") == "page-two" {
				if conflict.Load() {
					jsonReply(w, 200, run(strings.Replace(lastSteps, "video-render", "text-sc01", 1), ""))
				} else {
					jsonReply(w, 200, run(lastSteps, ""))
				}
				return
			}
			jsonReply(w, 200, run(firstSteps, "page-two"))
		case "POST " + detail + "/resume":
			posts.Add(1)
			var body map[string]json.RawMessage
			if json.NewDecoder(r.Body).Decode(&body) != nil || string(body["workflow"]) != strconv.Quote(nativeWorkflowFixture) ||
				r.Header.Get("Idempotency-Key") != cloudEpisodeRequest {
				t.Error("the resume request did not bind the native profile and original key")
			}
			jsonReply(w, 202, run(firstSteps, "page-two"))
		default:
			t.Error("unexpected request:", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	args := []string{"episode", "resume", "--project", projectID, "--run-id", cloudEpisodeRunID, "--revision", strconv.FormatUint(cloudEpisodeRev, 10),
		"--plan-hash", cloudEpisodeHash, "--request-id", cloudEpisodeRequest, "--canvas-native", "--authorization-id", pin, "--json"}
	conflict.Store(true)
	expectError(t, invoke(context.Background(), args...).result(t, false), "invalid_response")
	if posts.Load() != 0 {
		t.Fatal("a rendering step pointing to a script card reached resume")
	}
	conflict.Store(false)
	invoke(context.Background(), args...).result(t, true)
	if reads.Load() != 4 || posts.Load() != 1 {
		t.Fatalf("expected two complete card checks and one mutation: reads=%d posts=%d", reads.Load(), posts.Load())
	}
}
