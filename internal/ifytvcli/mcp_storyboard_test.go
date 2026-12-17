package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func storyboardMCPArgs(pin string) []string {
	return []string{"--storyboard", "--project", projectID, "--authorization-id", pin}
}

func runStoryboardMCP(t *testing.T, args []string, tool, raw string) mcpTestMessage {
	t.Helper()
	message := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + mcpModernMetaFixture + `}}`
	if tool != "" {
		message = fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{%s,"name":%q,"arguments":%s}}`,
			mcpModernMetaFixture, tool, raw)
	}
	var output bytes.Buffer
	if err := ServeMCP(context.Background(), strings.NewReader(message+"\n"), &output, "fixture", args...); err != nil {
		t.Fatal(err)
	}
	var reply mcpTestMessage
	if err := json.Unmarshal(output.Bytes(), &reply); err != nil || string(reply.ID) != "1" {
		t.Fatalf("unexpected MCP response %s (%v)", &output, err)
	}
	return reply
}

func TestMCPStoryboardRejectsInvalidBindings(t *testing.T) {
	t.Setenv("IFYTV_BASE_URL", "https://fixture.invalid")
	for _, args := range [][]string{
		{"--storyboard"}, {"--storyboard", "--project", projectID},
		{"--project", projectID, "--authorization-id", cloudEpisodeHash},
		{"--storyboard", "--project", "https://foreign.invalid/canvas/cloud/" + projectID, "--authorization-id", cloudEpisodeHash},
		storyboardMCPArgs("not-an-id"),
		append(storyboardMCPArgs(cloudEpisodeHash), "--project", cloudEpisodeID),
		append(storyboardMCPArgs(cloudEpisodeHash), "--authorization-id", productionTestScope),
		append(storyboardMCPArgs(cloudEpisodeHash), "--storyboard"),
		append(storyboardMCPArgs(cloudEpisodeHash), "--allow-updates"),
		append(storyboardMCPArgs(cloudEpisodeHash), "--apply"),
		append(storyboardMCPArgs(cloudEpisodeHash), "unexpected"),
	} {
		var out bytes.Buffer
		err := ServeMCP(context.Background(), strings.NewReader(""), &out, "fixture", args...)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), cloudEpisodeHash) {
			t.Fatalf("invalid startup arguments did not fail closed: %v", err)
		}
	}
}

func TestMCPStoryboardOnlyAdvertisesPinnedTools(t *testing.T) {
	args := storyboardMCPArgs(cloudEpisodeHash)
	result := runStoryboardMCP(t, args, "", "").Result
	var schema struct {
		Tools []struct {
			Name        string
			Annotations map[string]bool
			InputSchema struct {
				Properties           map[string]json.RawMessage
				Required             []string
				AdditionalProperties bool
			}
		}
	}
	want := map[string][]string{
		"canvas_models": {}, "canvas_access": {}, "storyboard_voices": {},
		"canvas_edit_status": {"request_id"}, "storyboard_check": {"revision", "spec"},
		"storyboard_apply": {"request_id", "revision", "spec"},
	}
	if json.Unmarshal(result, &schema) != nil || len(schema.Tools) != len(want) || bytes.Contains(result, []byte(cloudEpisodeHash)) {
		t.Fatalf("invalid storyboard tool list: %s", result)
	}
	for _, tool := range schema.Tools {
		fields, ok := want[tool.Name]
		input := tool.InputSchema
		slices.Sort(input.Required)
		if !ok || input.AdditionalProperties || input.Required == nil || !slices.Equal(input.Required, fields) {
			t.Fatalf("unexpected arguments: %+v", tool)
		}
		if tool.Name == "storyboard_voices" {
			fields = []string{"query", "cursor", "limit"}
		}
		if tool.Name == "storyboard_check" || tool.Name == "storyboard_apply" {
			spec := input.Properties["spec"]
			if !bytes.Contains(spec, []byte(`"node.create"`)) || bytes.Contains(spec, []byte(`"node.update"`)) {
				t.Fatalf("draft schema must only advertise new cards: %s", spec)
			}
		}
		if len(input.Properties) != len(fields) {
			t.Fatalf("unexpected fields on %s", tool.Name)
		}
		for _, name := range fields {
			if input.Properties[name] == nil {
				t.Fatalf("missing field %s on %s", name, tool.Name)
			}
		}
		writes := tool.Name == "storyboard_apply"
		if tool.Annotations["readOnlyHint"] == writes || tool.Annotations["destructiveHint"] {
			t.Fatalf("incorrect hints for %s: %+v", tool.Name, tool.Annotations)
		}
		delete(want, tool.Name)
	}
}

func TestMCPStoryboardRejectsUntrustedOverrides(t *testing.T) {
	var hits atomic.Int32
	testSite(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	t.Setenv("IFYTV_API_KEY", "")
	args := storyboardMCPArgs(cloudEpisodeHash)
	for _, name := range []string{"canvas_list", "canvas_inspect", "canvas_generate", "canvas_edit", "canvas_upload", "episode_quote", "episode_resume", "auth_login"} {
		if reply := runStoryboardMCP(t, args, name, "{}"); reply.Error.Code != -32602 {
			t.Fatalf("unexpected tool %s accepted", name)
		}
	}
	for _, tc := range []struct{ name, input string }{
		{"canvas_access", `{"project":"` + cloudEpisodeID + `"}`},
		{"canvas_access", `{"authorization_id":"` + productionTestScope + `"}`},
		{"canvas_models", `{"base_url":"https://foreign.invalid"}`},
		{"storyboard_voices", `{"kind":"model"}`},
		{"storyboard_voices", `{"query":"voice","limit":101}`},
		{"canvas_edit_status", `{"request_id":"--help"}`},
		{"storyboard_apply", `{"revision":1,"spec":{}}`},
		{"storyboard_apply", `{"revision":1,"spec":{},"allow_updates":true,"request_id":"` + cloudEpisodeRequest + `"}`},
		{"storyboard_check", `{"revision":1,"spec":"/private/data"}`},
		{"storyboard_check", `{"revision":1,"spec":{},"apply":true}`},
		{"storyboard_check", `{"revision":1,"revision":2,"spec":{}}`},
		{"storyboard_check", `{"revision":0,"spec":{}}`},
		{"storyboard_check", `{"revision":1.5,"spec":{}}`},
		{"storyboard_check", `{"revision":18446744073709551616,"spec":{}}`},
	} {
		reply := runStoryboardMCP(t, args, tc.name, tc.input)
		if !bytes.Contains(reply.Result, []byte(`"invalid_tool_arguments"`)) {
			t.Fatalf("unexpected result for %s %s: %s", tc.name, tc.input, reply.Result)
		}
	}
	if reply := runStoryboardMCP(t, nil, "storyboard_apply", "{}"); reply.Error.Code != -32602 {
		t.Fatal("default MCP exposed storyboard writes")
	}
	if hits.Load() != 0 {
		t.Fatal("untrusted MCP inputs reached the site")
	}
}

func TestMCPStoryboardChecksAndAppliesOnlyAtBoundProject(t *testing.T) {
	var writes atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + canvasAgentTestProject + "/access":
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"contract":"canvas-agent-v1","revision":%d,"permissions":{"read":true,"edit":true,"attach":false,"share":true,"run_media":["video"],"operation_types":["node.create","node.update","node.remove"]}}`, projectID, cloudEpisodeRev))
		case "GET " + capabilityCatalogPath:
			q := r.URL.Query()
			if q.Get("kind") != "voice" || q.Get("q") != "--json" || q.Get("cursor") != "--kind=model" || q.Get("limit") != "7" {
				t.Errorf("voice search was not pinned: %s", r.URL)
			}
			jsonReply(w, 200, `{"items":[],"catalog_version":"test-version"}`)
		case "POST " + canvasAgentTestProject + "/operations":
			writes.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("Idempotency-Key") != cloudEpisodeRequest ||
				!bytes.Contains(body, []byte(fmt.Sprintf(`"expected_revision":%d`, cloudEpisodeRev))) ||
				!bytes.Contains(body, []byte(`"text":"夜色"`)) {
				t.Errorf("wrong inline write %s (%v)", body, err)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[{"op_id":"s1","affected_ids":["s1-text"]}],"duplicate":false,"request_sha256":%q}`, projectID, cloudEpisodeRequest, cloudEpisodeRev+1, digest(body)))
		case "GET " + canvasAgentTestProject + "/operations/" + cloudEpisodeRequest:
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[],"duplicate":false}`, projectID, cloudEpisodeRequest, cloudEpisodeRev+1))
		default:
			t.Errorf("unexpected site request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
	args := storyboardMCPArgs(pin)
	args[2] = os.Getenv("IFYTV_BASE_URL") + "/canvas/cloud/" + projectID
	mustSucceed := func(tool, input, want string) {
		t.Helper()
		result := runStoryboardMCP(t, args, tool, input).Result
		if !bytes.Contains(result, []byte(`"isError":false`)) || !bytes.Contains(result, []byte(want)) ||
			bytes.Contains(result, []byte(pin)) || bytes.Contains(result, []byte(deviceToken)) ||
			bytes.Contains(result, []byte("node.update")) || bytes.Contains(result, []byte("node.remove")) ||
			bytes.Contains(result, []byte(`"share":true`)) || bytes.Contains(result, []byte(`"run_media":["video"]`)) {
			t.Fatalf("unexpected %s response %s", tool, result)
		}
		if bytes.Contains(result, []byte(`"canvas_access"`)) &&
			(!bytes.Contains(result, []byte(`"permission_scope":"storyboard_mcp"`)) ||
				!bytes.Contains(result, []byte(fmt.Sprintf(`"revision":%d`, cloudEpisodeRev)))) {
			t.Fatalf("missing restricted permission scope or exact revision: %s", result)
		}
	}
	mustSucceed("canvas_access", "{}", `"operation_types":["node.create"]`)
	mustSucceed("storyboard_voices", `{"query":"--json","cursor":"--kind=model","limit":7}`, `"capability_catalog"`)
	spec := fmt.Sprintf(`"revision":%d,"spec":{"operations":[{"op_id":"s1","type":"node.create","node_id":"s1-text","kind":"text","text":"夜色"}]}`, cloudEpisodeRev)
	mustSucceed("storyboard_check", "{"+spec+"}", `"status":"ready"`)
	key := `"request_id":"` + cloudEpisodeRequest + `"`
	update := strings.Replace(strings.Replace(spec, "node.create", "node.update", 1), `"kind":"text",`, "", 1)
	if reply := runStoryboardMCP(t, args, "storyboard_apply", "{"+update+","+key+"}"); !bytes.Contains(reply.Result, []byte(`"isError":true`)) {
		t.Fatal("storyboard profile allowed updates to an existing card")
	}
	if writes.Load() != 0 {
		t.Fatal("checks must leave the canvas unchanged")
	}
	mustSucceed("storyboard_apply", "{"+spec+","+key+"}", `"status":"succeeded"`)
	mustSucceed("canvas_edit_status", "{"+key+"}", `"canvas_edit"`)
	if writes.Load() != 1 {
		t.Fatalf("expected one draft submission, got %d", writes.Load())
	}
}

func TestMCPStoryboardCannotFallBackToAnotherApproval(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("stale approval used %s", r.URL)
		http.NotFound(w, r)
	})
	for _, envKey := range []string{"", testKey} {
		t.Setenv("IFYTV_API_KEY", envKey)
		result := runStoryboardMCP(t, storyboardMCPArgs(cloudEpisodeHash), "canvas_access", "{}").Result
		if !bytes.Contains(result, []byte(`"authorization_changed"`)) ||
			bytes.Contains(result, []byte(pin)) || bytes.Contains(result, []byte(testKey)) {
			t.Fatalf("invalid authorization did not fail closed: %s", result)
		}
	}
}

func TestMCPStoryboardReadsPublicModelsWithoutDeviceToken(t *testing.T) {
	testSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/canvas/channels" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected public model request %s %s", r.Method, r.URL)
		}
		jsonReply(w, 200, `{"channels":[]}`)
	})
	result := runStoryboardMCP(t, storyboardMCPArgs(cloudEpisodeHash), "canvas_models", "{}").Result
	if !bytes.Contains(result, []byte(`"canvas_model_catalog"`)) {
		t.Fatalf("missing canvas models response %s", result)
	}
}
