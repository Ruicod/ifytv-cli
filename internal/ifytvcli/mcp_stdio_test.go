package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const mcpInitializeFixture = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}}`
const mcpInitializedFixture = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
const mcpModernMetaFixture = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"fixture","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`

type mcpTestMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

func runMCPFixture(t *testing.T, lines ...string) []mcpTestMessage {
	t.Helper()
	var output bytes.Buffer
	if err := ServeMCP(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &output, "fixture-version"); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(output.String(), "\n")
	if raw == "" {
		return nil
	}
	var messages []mcpTestMessage
	for _, line := range strings.Split(raw, "\n") {
		var msg mcpTestMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Fatalf("invalid protocol line %q (%v)", line, err)
		}
		messages = append(messages, msg)
	}
	return messages
}

func TestMCPStdioNegotiatesLegacyAndListsNarrowTools(t *testing.T) {
	messages := runMCPFixture(t,
		`{"jsonrpc":"2.0","id":0,"method":"tools/list"}`,
		mcpInitializeFixture,
		mcpInitializedFixture,
		`{"jsonrpc":"2.0","method":"notifications/test"}`,
		`{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/list","params":{}}`,
	)
	if len(messages) != 3 || messages[0].Error.Code == 0 || string(messages[2].ID) != "9007199254740993" {
		t.Fatalf("unexpected legacy session: %+v", messages)
	}
	var info struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(messages[1].Result, &info); err != nil ||
		info.ProtocolVersion != "2025-11-25" || info.ServerInfo.Name != "ifytv" ||
		info.ServerInfo.Version != "fixture-version" || info.Capabilities["tools"] == nil {
		t.Fatalf("unexpected initialization: %s (%v)", messages[1].Result, err)
	}
	var list struct {
		Tools []struct {
			Name        string          `json:"name"`
			Annotations map[string]bool `json:"annotations"`
			InputSchema struct {
				Type                 string                     `json:"type"`
				Properties           map[string]json.RawMessage `json:"properties"`
				Required             []string                   `json:"required"`
				AdditionalProperties *bool                      `json:"additionalProperties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(messages[2].Result, &list); err != nil || len(list.Tools) != 8 {
		t.Fatalf("unexpected tools list: %s (%v)", messages[2].Result, err)
	}
	allowed := map[string]bool{"capabilities_search": true, "capabilities_get": true, "canvas_inspect": true,
		"canvas_list": true, "canvas_access": true,
		"episode_status": true, "episode_quote": true, "episode_validate": true}
	for _, tool := range list.Tools {
		if !allowed[tool.Name] || tool.InputSchema.Type != "object" || tool.InputSchema.AdditionalProperties == nil ||
			*tool.InputSchema.AdditionalProperties || (tool.Name != "episode_validate" && tool.InputSchema.Properties["authorization_id"] == nil) {
			t.Fatalf("unexpected tool definition: %+v", tool)
		}
		if readOnly, ok := tool.Annotations["readOnlyHint"]; !ok || readOnly != (tool.Name != "episode_quote") {
			t.Fatalf("incorrect read-only hint for %s: %v", tool.Name, tool.Annotations)
		}
		delete(allowed, tool.Name)
	}
}

func TestMCPStdioSupportsVersionedRequestsWithoutHandshake(t *testing.T) {
	messages := runMCPFixture(t,
		`{"jsonrpc":"2.0","id":"discover","method":"server/discover","params":{`+mcpModernMetaFixture+`}}`,
		`{"jsonrpc":"2.0","id":"modern","method":"tools/list","params":{`+mcpModernMetaFixture+`}}`,
		`{"jsonrpc":"2.0","id":"unsupported","method":"tools/list","params":{`+strings.Replace(mcpModernMetaFixture, "2026-07-28", "2099-01-01", 1)+`}}`,
		`{"jsonrpc":"2.0","id":"unversioned","method":"tools/list","params":{}}`,
	)
	if len(messages) != 4 || messages[2].Error.Code != -32022 || !bytes.Contains(messages[2].Error.Data, []byte("2099-01-01")) ||
		messages[3].Error.Code != -32602 {
		t.Fatalf("unexpected version negotiation: %+v", messages)
	}
	for _, msg := range messages[:2] {
		var result map[string]json.RawMessage
		if err := json.Unmarshal(msg.Result, &result); err != nil || string(result["resultType"]) != `"complete"` {
			t.Fatalf("missing current result type: %s (%v)", msg.Result, err)
		}
	}
	if !bytes.Contains(messages[0].Result, []byte(`"supportedVersions":["2026-07-28"`)) ||
		!bytes.Contains(messages[0].Result, []byte(`"io.modelcontextprotocol/serverInfo"`)) {
		t.Fatalf("missing modern discovery data: %s", messages[0].Result)
	}
}

func TestMCPStdioRejectsMalformedAndUnauthorizedToolInputs(t *testing.T) {
	var hits atomic.Int32
	testSite(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	t.Setenv("IFYTV_API_KEY", "")
	messages := runMCPFixture(t, mcpInitializeFixture, mcpInitializedFixture,
		`{"jsonrpc":"2.0","id":2,"method":`,
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"query":"unexpected"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"episode_resume","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"capabilities_search","arguments":{"token":"secret-not-a-cli-argument"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"capabilities_search","arguments":{"authorization_id":"--help"}}}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"episode_resume","arguments":{}}}`,
	)
	if len(messages) != 7 {
		t.Fatalf("got %d responses instead of 7", len(messages))
	}
	for idx, code := range []int{-32700, -32600, -32602, -32602} {
		if messages[idx+1].Error.Code != code {
			t.Fatalf("wrong error at index %d: %+v", idx+1, messages[idx+1])
		}
	}
	for _, reply := range messages[5:] {
		if !bytes.Contains(reply.Result, []byte(`"isError":true`)) ||
			bytes.Contains(reply.Result, []byte("secret-not-a-cli-argument")) {
			t.Fatalf("unexpected tool input error: %s", reply.Result)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("invalid MCP requests reached the site")
	}
}

func TestMCPStdioValidatesInlinePlanOffline(t *testing.T) {
	messages := runMCPFixture(t, mcpInitializeFixture, mcpInitializedFixture,
		`{"jsonrpc":"2.0","id":"draft","method":"tools/call","params":{"name":"episode_validate","arguments":{"plan":{"episode_id":"003d9550-c1bb-4892-84ff-307fb7a2e5b6","plan_version":1,"ratio":"16:9","scenes":[{"scene_id":"first","order":1,"script":"A draft"}],"entities":[],"shots":[],"steps":[]}}}}`,
	)
	if len(messages) != 2 || !bytes.Contains(messages[1].Result, []byte(`"structuredContent":{"episode_plan":{`)) ||
		!bytes.Contains(messages[1].Result, []byte(`"scene_count":1`)) {
		t.Fatalf("unexpected local plan result: %+v", messages)
	}
}

func TestMCPStdioUsesPinnedCLIWithLiteralInputs(t *testing.T) {
	var searches atomic.Int32
	testSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/device/start":
			jsonReply(w, 200, challengeJSON)
		case "/api/v1/auth/device/token":
			deviceReply(w, deviceToken, productionTestScope)
		case capabilityCatalogPath:
			searches.Add(1)
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+deviceToken ||
				r.URL.Query().Get("q") != "--json" {
				t.Errorf("unexpected tool request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			jsonReply(w, 200, `{"items":[],"catalog_version":"test-version"}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	t.Setenv("IFYTV_API_KEY", "")
	authResult(t, authCommand("login"), true, "authorization_required")
	pin := digest([]byte(deviceSecret))
	authResult(t, authCommand("wait", "--authorization-id", pin, "--timeout", "5s"), true, "authenticated")
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":"search","method":"tools/call","params":{"name":"capabilities_search","arguments":{"authorization_id":%q,"query":"--json"}}}`, pin)
	messages := runMCPFixture(t, mcpInitializeFixture, mcpInitializedFixture, call)
	if len(messages) != 2 || searches.Load() != 1 || !bytes.Contains(messages[1].Result, []byte(`"capability_catalog"`)) ||
		bytes.Contains(messages[1].Result, []byte(deviceToken)) {
		t.Fatalf("unexpected pinned tool call result: %+v", messages)
	}
}

func TestMCPStdioCancelsPendingToolWithoutWritingAReply(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	testSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/device/start":
			jsonReply(w, 200, challengeJSON)
		case "/api/v1/auth/device/token":
			deviceReply(w, deviceToken, productionTestScope)
		case capabilityCatalogPath:
			close(started)
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-time.After(5 * time.Second):
				t.Error("the upstream capability query was not cancelled")
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	t.Setenv("IFYTV_API_KEY", "")
	authResult(t, authCommand("login"), true, "authorization_required")
	pin := digest([]byte(deviceSecret))
	authResult(t, authCommand("wait", "--authorization-id", pin, "--timeout", "5s"), true, "authenticated")

	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	var output bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- ServeMCP(context.Background(), reader, &output, "fixture-version") }()
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":"abort","method":"tools/call","params":{"name":"capabilities_search","arguments":{"authorization_id":%q}}}`, pin)
	for _, line := range []string{mcpInitializeFixture, mcpInitializedFixture, call} {
		if _, err := fmt.Fprintln(writer, line); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("tool invocation did not reach the site")
	}
	if _, err := fmt.Fprintln(writer, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"abort"}}`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("tool invocation did not stop")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":1`) {
		t.Fatalf("cancelled invocation emitted a response: %s", output.String())
	}
}

func TestMCPStdioBoundsOversizedInput(t *testing.T) {
	var output bytes.Buffer
	oversized := strings.Repeat("x", (4<<20)+100) + "\n"
	if err := ServeMCP(context.Background(), strings.NewReader(oversized), &output, "fixture-version"); err == nil {
		t.Fatal("oversized MCP input was accepted")
	}
	if output.Len() != 0 {
		t.Fatalf("unexpected response to oversized frame: %q", output.String())
	}
}
