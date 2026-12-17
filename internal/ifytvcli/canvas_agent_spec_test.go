package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNormalizeCanvasNodeSpecChecksWebCardOptions(t *testing.T) {
	for spec, ok := range map[string]bool{
		`{"prompt":"p","size":"2048x1152","quality":"high","background":"transparent","count":1}`: true,
		`{"prompt":"p","mask_asset_id":"11111111-1111-4111-8111-111111111111"}`:                   true,
		`{"text":"hi","format":"wav","speed":1.5,"volume":"0.5","pitch":-3,"instructions":"轻声"}`:  true,
		`{"size":"1000x1000"}`: false, `{"size":"4096x1024"}`: false, `{"size":"3072x1008"}`: false,
		`{"quality":"ultra"}`: false, `{"background":"white"}`: false, `{"count":2}`: false,
		`{"mask_asset_id":"mask.png"}`: false, `{"format":"flac"}`: false, `{"speed":5}`: false,
		`{"volume":-1}`: false, `{"pitch":1.5}`: false, `{"pitch":13}`: false, `{"speed":true}`: false,
	} {
		_, problem := normalizeCanvasNodeSpec(json.RawMessage(spec))
		if (problem == nil) != ok {
			t.Errorf("%s: ok=%v, got %v", spec, ok, problem)
		}
	}
	same := json.RawMessage(`{"mode":"omni","prompt":"p"}`)
	if out, _ := normalizeCanvasNodeSpec(same); string(out) != string(same) {
		t.Fatalf("gateway modes must pass through unchanged: %s", out)
	}
	for _, input := range []string{`{"count":1}`, `{"count":"1"}`, `{"count":1.0}`} {
		out, problem := normalizeCanvasNodeSpec(json.RawMessage(input))
		var spec struct {
			Count int `json:"count"`
		}
		if problem != nil || json.Unmarshal(out, &spec) != nil || spec.Count != 1 {
			t.Errorf("%s: site requires integer count 1; got %s (%v)", input, out, problem)
		}
	}
	for card, gateway := range map[string]string{"text": "text_to_video", "motion": "image_to_video", "edit": "omni", "extend": "omni"} {
		out, problem := normalizeCanvasNodeSpec(json.RawMessage(`{"mode":"` + card + `","duration":5}`))
		var fields map[string]any
		if problem != nil || json.Unmarshal(out, &fields) != nil || fields["mode"] != gateway || fields["duration"] != float64(5) {
			t.Fatalf("%s: got %s (%v)", card, out, problem)
		}
	}
}

func TestCanvasQuoteMapsCardModeAndRejectsBadOptionsLocally(t *testing.T) {
	const node = "video-1"
	var calls atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Input map[string]any `json:"input"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Input["mode"] != "image_to_video" {
			t.Errorf("card mode was not mapped: %v", body.Input)
		}
		jsonReply(w, 200, fmt.Sprintf(`{"quote_id":%q,"project_id":%q,"node_id":%q,"model_id":"video/v1","kind":"video","input_sha256":%q,"currency":"CNY_FEN","revision":%d,"max_units":15,"expires_at":"2026-12-01T00:00:00Z"}`,
			cloudEpisodeQuoteID, projectID, node, cloudEpisodeHash, cloudEpisodeRev))
	})
	dir := t.TempDir()
	args := func(spec string) []string {
		return []string{"canvas", "quote", "--project", projectID, "--node", node, "--revision", fmt.Sprint(cloudEpisodeRev),
			"--model", "video/v1", "--spec", spec, "--authorization-id", pin, "--json"}
	}
	invoke(context.Background(), args(writeSpec(t, dir, map[string]any{"mode": "motion", "prompt": "跑", "duration": 5}))...).result(t, true)
	bad := invoke(context.Background(), args(writeSpec(t, t.TempDir(), map[string]any{"prompt": "p", "count": 3}))...).result(t, false)
	expectError(t, bad, "invalid_spec")
	if calls.Load() != 1 {
		t.Fatalf("invalid options must fail before any request, calls=%d", calls.Load())
	}
}

func TestCanvasAnalyzeRunsSkillAnalysisOnOneCard(t *testing.T) {
	const node = "skill-1"
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != canvasAgentTestProject+"/nodes/"+node+"/analyze" ||
			r.Header.Get("Idempotency-Key") != cloudEpisodeRequest || json.NewDecoder(r.Body).Decode(&body) != nil ||
			body["contract"] != "canvas-agent-v1" || body["expected_revision"] != float64(cloudEpisodeRev) {
			t.Errorf("unexpected analyze request %s %s %v", r.Method, r.URL.Path, body)
		}
		jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[],"duplicate":false,"request_sha256":%q,"node_id":%q,"analysis_id":"skill-analysis-1-1","version":1,"model":"mimo","analysis":{"summary":"好","dimensions":[]}}`,
			projectID, cloudEpisodeRequest, cloudEpisodeRev+1, cloudEpisodeHash, node))
	})
	out := invoke(context.Background(), "canvas", "analyze", "--project", projectID, "--node", node, "--revision", fmt.Sprint(cloudEpisodeRev),
		"--request-id", cloudEpisodeRequest, "--authorization-id", pin, "--json").result(t, true)
	analysis, _ := out["skill_analysis"].(map[string]any)
	if out["status"] != "succeeded" || analysis["analysis_id"] != "skill-analysis-1-1" || analysis["analysis"].(map[string]any)["summary"] != "好" {
		t.Fatalf("analysis not returned: %v", out)
	}
	usage := invoke(context.Background(), "canvas", "analyze", "--project", projectID, "--node", node, "--authorization-id", pin, "--json")
	if usage.code != 2 {
		t.Fatalf("analyze without revision and request ID must be a usage error: %v", usage)
	}
}

func TestCapabilitySearchSelectsUpscaleModels(t *testing.T) {
	p := capabilityCatalogOptions{kind: "model", purpose: "upscale"}
	if !strings.Contains(p.searchPath(), "purpose=upscale") || p.validate() != nil {
		t.Fatalf("purpose not sent: %s", p.searchPath())
	}
	if (capabilityCatalogOptions{purpose: "generate"}).validate() == nil {
		t.Fatal("only the upscale purpose is supported")
	}
	available := true
	page := capabilityCatalogPage{CatalogVersion: json.RawMessage(`"v1"`), Items: []capabilityCatalogItem{{
		ID: "video-upscale", Kind: "model", Title: "Upscale", InputTypes: []string{"video/mp4"}, OutputTypes: []string{"video/mp4"},
		Available: &available, Purpose: "upscale"}}}
	if !page.valid(p) || page.valid(capabilityCatalogOptions{kind: "model"}) {
		t.Fatal("upscale items belong only to purpose=upscale searches")
	}
}
