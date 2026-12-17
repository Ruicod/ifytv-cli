package ifytvcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

const (
	mcpCurrentVersion  = "2026-07-28"
	mcpLegacyVersion   = "2025-11-25"
	mcpMaxMessageBytes = 4 << 20
	mcpMaxOutputBytes  = 1 << 20
	mcpMaxActiveCalls  = 4
	mcpMaxCallsPerMin  = 120
	mcpCallTimeout     = time.Minute
)

const (
	mcpProtocolVersion = "io.modelcontextprotocol/protocolVersion"
	mcpClientInfo      = "io.modelcontextprotocol/clientInfo"
	mcpClientCaps      = "io.modelcontextprotocol/clientCapabilities"
	mcpServerInfo      = "io.modelcontextprotocol/serverInfo"
)

var mcpSupportedVersions = []string{mcpCurrentVersion, mcpLegacyVersion, "2025-06-18", "2025-03-26", "2024-11-05"}
var mcpVersionPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
var mcpIntegerPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *map[string]any `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpPendingCall struct {
	cancel context.CancelFunc
}

type mcpSession struct {
	out     io.Writer
	version string
	tools   []mcpTool
	pinned  bool

	legacyVersion string
	legacyReady   bool

	mu          sync.Mutex
	writeErr    error
	calls       map[string]*mcpPendingCall
	active      int
	windowStart time.Time
	windowCalls int
	wait        sync.WaitGroup
}

// ServeMCP runs IFYTV's optional, newline-delimited stdio protocol. The caller
// owns the streams and decides how to report I/O errors.
func ServeMCP(ctx context.Context, input io.Reader, output io.Writer, version string, args ...string) error {
	if version == "" {
		version = "dev"
	}
	session := mcpSession{out: output, version: version, tools: mcpTools(), calls: make(map[string]*mcpPendingCall)}
	if len(args) != 0 {
		tools, err := storyboardMCPTools(args)
		if err != nil {
			return err
		}
		session.tools, session.pinned = tools, true
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), mcpMaxMessageBytes)
	for ctx.Err() == nil && scanner.Scan() {
		if err := session.handleLine(ctx, scanner.Bytes()); err != nil {
			session.cancelAll()
			session.wait.Wait()
			return err
		}
	}
	err := scanner.Err()
	if err != nil || ctx.Err() != nil {
		session.cancelAll()
	}
	session.wait.Wait()
	if err != nil {
		return fmt.Errorf("read MCP message: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return session.writeErr
}

func (s *mcpSession) cancelAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, call := range s.calls {
		delete(s.calls, key)
		call.cancel()
	}
}

func (s *mcpSession) handleLine(ctx context.Context, line []byte) error {
	if !utf8.Valid(line) || !json.Valid(line) {
		return s.send(nil, nil, &mcpRPCError{Code: -32700, Message: "Parse error"})
	}
	fields, ok := mcpFields(line)
	id := fields["id"]
	key, validID := mcpRequestKey(id)
	method, validMethod := mcpReadString(fields["method"])
	protocol, _ := mcpReadString(fields["jsonrpc"])
	if !ok || protocol != "2.0" || !validMethod || method == "" ||
		fields["result"] != nil || fields["error"] != nil || (id != nil && !validID) {
		if !validID {
			id = nil
		}
		return s.send(id, nil, &mcpRPCError{Code: -32600, Message: "Invalid Request"})
	}
	params, meta, validParams := mcpRequestParams(fields["params"])
	if id == nil {
		if validParams {
			s.notification(method, params)
		}
		return nil
	}
	if !validParams {
		return s.invalidParams(id)
	}
	requested := meta[mcpProtocolVersion]
	modern := requested != nil || meta[mcpClientCaps] != nil || meta[mcpClientInfo] != nil || method == "server/discover"
	if modern {
		version, valid := mcpReadString(requested)
		if !valid || !mcpVersionPattern.MatchString(version) || !jsonObject(meta[mcpClientCaps]) ||
			(meta[mcpClientInfo] != nil && !validMCPInfo(meta[mcpClientInfo])) {
			return s.invalidParams(id)
		}
		if version != mcpCurrentVersion {
			err := &mcpRPCError{Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": mcpSupportedVersions, "requested": version}}
			return s.send(id, nil, err)
		}
	}

	server := map[string]string{"name": "ifytv", "version": s.version}
	capabilities := map[string]any{"tools": map[string]bool{"listChanged": false}}
	switch method {
	case "initialize":
		return s.initialize(id, params, modern, server, capabilities)
	case "server/discover":
		if len(params) != 0 {
			return s.invalidParams(id)
		}
		return s.sendResult(id, true, map[string]any{"supportedVersions": mcpSupportedVersions, "capabilities": capabilities})
	case "ping":
		if len(params) != 0 {
			return s.invalidParams(id)
		}
		return s.sendResult(id, modern, map[string]any{})
	}
	if !modern && !s.legacyReady {
		return s.send(id, nil, &mcpRPCError{Code: -32602, Message: "Send protocol metadata or complete MCP initialization first"})
	}
	switch method {
	case "tools/list":
		if len(params) != 0 {
			return s.invalidParams(id)
		}
		return s.sendResult(id, modern, map[string]any{"tools": mcpToolsList(s.tools)})
	case "tools/call":
		return s.callTool(ctx, id, key, modern, params)
	default:
		return s.send(id, nil, &mcpRPCError{Code: -32601, Message: "Method not found"})
	}
}

func mcpRequestParams(raw json.RawMessage) (map[string]json.RawMessage, map[string]json.RawMessage, bool) {
	if raw == nil {
		return nil, nil, true
	}
	fields, ok := mcpFields(raw)
	if !ok {
		return nil, nil, false
	}
	meta := fields["_meta"]
	if meta == nil {
		return fields, nil, true
	}
	delete(fields, "_meta")
	parsed, ok := mcpFields(meta)
	return fields, parsed, ok
}

func (s *mcpSession) initialize(id json.RawMessage, params map[string]json.RawMessage, modern bool, server map[string]string, caps map[string]any) error {
	requested, valid := mcpReadString(params["protocolVersion"])
	if modern || s.legacyVersion != "" || len(params) != 3 || !valid ||
		!mcpVersionPattern.MatchString(requested) || !jsonObject(params["capabilities"]) || !validMCPInfo(params["clientInfo"]) {
		return s.invalidParams(id)
	}
	if !slices.Contains(mcpSupportedVersions[1:], requested) {
		requested = mcpLegacyVersion
	}
	s.legacyVersion = requested
	return s.sendResult(id, false, map[string]any{"protocolVersion": requested, "serverInfo": server, "capabilities": caps})
}

func validMCPInfo(raw json.RawMessage) bool {
	info, ok := mcpFields(raw)
	name, nameOK := mcpReadString(info["name"])
	version, versionOK := mcpReadString(info["version"])
	return ok && nameOK && name != "" && versionOK && version != ""
}

func (s *mcpSession) notification(method string, params map[string]json.RawMessage) {
	switch method {
	case "notifications/initialized":
		if len(params) == 0 && s.legacyVersion != "" {
			s.legacyReady = true
		}
	case "notifications/cancelled":
		key, valid := mcpRequestKey(params["requestId"])
		if !valid {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if call := s.calls[key]; call != nil {
			delete(s.calls, key)
			call.cancel()
		}
	}
}

func (s *mcpSession) invalidParams(id json.RawMessage) error {
	return s.send(id, nil, &mcpRPCError{Code: -32602, Message: "Invalid params"})
}

func (s *mcpSession) sendResult(id json.RawMessage, modern bool, result map[string]any) error {
	s.addResultMetadata(result, modern)
	return s.send(id, result, nil)
}

func (s *mcpSession) addResultMetadata(result map[string]any, modern bool) {
	if modern {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{mcpServerInfo: map[string]string{"name": "ifytv", "version": s.version}}
	} else if s.legacyVersion < "2025-06-18" {
		delete(result, "structuredContent")
	}
}

func (s *mcpSession) send(id json.RawMessage, result map[string]any, problem *mcpRPCError) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sendLocked(id, result, problem)
}

func (s *mcpSession) sendLocked(id json.RawMessage, result map[string]any, problem *mcpRPCError) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	reply := mcpResponse{JSONRPC: "2.0", ID: id, Error: problem}
	if result != nil {
		reply.Result = &result
	}
	data, err := json.Marshal(reply)
	if err != nil || len(data) >= mcpMaxMessageBytes {
		reply.Result = nil
		reply.Error = &mcpRPCError{Code: -32603, Message: "Cannot serialize an MCP response within the size limit"}
		data, err = json.Marshal(reply)
	}
	if err != nil {
		s.writeErr = err
		return err
	}
	n, err := s.out.Write(append(data, '\n'))
	if err == nil && n != len(data)+1 {
		err = io.ErrShortWrite
	}
	s.writeErr = err
	return err
}

func mcpRequestKey(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if value, valid := mcpReadString(raw); valid && len(value) <= 4096 {
		return "s:" + value, true
	}
	if len(raw) <= 64 && mcpIntegerPattern.Match(raw) {
		value := string(raw)
		if value == "-0" {
			value = "0"
		}
		return "n:" + value, true
	}
	return "", false
}

func mcpReadString(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var value string
	err := json.Unmarshal(raw, &value)
	return value, err == nil
}

// mcpFields retains exact JSON integers and rejects repeated object keys
// rather than letting a later property silently replace an earlier argument.
func mcpFields(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if !jsonObject(raw) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return nil, false
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		keyToken, err := d.Token()
		key, ok := keyToken.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, false
		}
		fields[key] = value
	}
	if _, err := d.Token(); err != nil {
		return nil, false
	}
	return fields, true
}

type mcpToolArg struct {
	name, flag, kind, description string
	required                      bool
	choices                       []string
}

type mcpTool struct {
	name, description string
	command           []string
	arguments         []mcpToolArg
}

func mcpTextArg(name, description string, required bool) mcpToolArg {
	return mcpToolArg{name: name, flag: strings.ReplaceAll(name, "_", "-"), kind: "string",
		description: description, required: required}
}

func mcpTools() []mcpTool {
	auth := mcpTextArg("authorization_id", "ID of the device authorization already approved in the browser.", true)
	project := mcpTextArg("project", "Canvas project UUID or canvas URL from the configured IFYTV site.", true)
	cursor := mcpTextArg("cursor", "Opaque continuation cursor returned by an earlier call.", false)
	kind := mcpTextArg("kind", "Capability kind.", false)
	kind.choices = []string{"model", "node", "template", "voice"}
	requiredKind := kind
	requiredKind.required = true
	operation := mcpTextArg("operation", "Original operation for request-ID lookup.", false)
	operation.choices = []string{"plan", "resume", "render", "publish"}
	return []mcpTool{
		{"capabilities_search", "Search capabilities allowed by the current device authorization.",
			[]string{"capabilities", "search"}, []mcpToolArg{auth, kind, mcpTextArg("query", "Search text.", false),
				mcpTextArg("accepts", "Accepted input media type.", false), mcpTextArg("produces", "Output media type.", false),
				cursor, {name: "limit", flag: "limit", kind: "integer", description: "Maximum number of catalog entries to return."}}},
		{"capabilities_get", "Read a capability's versioned input and output schemas.",
			[]string{"capabilities", "get"}, []mcpToolArg{auth, requiredKind, mcpTextArg("id", "Exact capability ID from the catalog.", true)}},
		{"canvas_inspect", "Read a canvas snapshot and its revision.",
			[]string{"canvas", "inspect"}, []mcpToolArg{auth, project}},
		{"canvas_list", "Find canvases this device approval may read, by title or workspace.",
			[]string{"canvas", "list"}, []mcpToolArg{auth, cursor, mcpTextArg("query", "Text contained in the canvas title.", false),
				mcpTextArg("workspace", "Workspace UUID to filter by.", false)}},
		{"canvas_access", "Read what this device may edit, attach and generate in one canvas.",
			[]string{"canvas", "access"}, []mcpToolArg{auth, project}},
		{"episode_status", "Read episode progress or recover an existing request receipt.",
			[]string{"episode", "status"}, []mcpToolArg{auth, project, cursor, mcpTextArg("run_id", "Existing run UUID.", false),
				mcpTextArg("episode_id", "Episode UUID to filter the run list.", false),
				mcpTextArg("request_id", "Previously submitted request UUID.", false), operation}},
		{"episode_quote", "Create a cost estimate for the current plan without starting generation.",
			[]string{"episode", "quote"}, []mcpToolArg{auth, project, mcpTextArg("run_id", "Existing run UUID.", true),
				mcpTextArg("plan_hash", "SHA-256 of the current plan.", true),
				{name: "step_ids", flag: "step-id", kind: "array", description: "Optional step IDs to quote."}}},
		{"episode_validate", "Validate an inline episode plan and its dependencies locally.",
			nil, []mcpToolArg{{name: "plan", kind: "object", description: "Inline IFYTV episode plan JSON.", required: true}}},
	}
}

func mcpToolsList(tools []mcpTool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		properties := make(map[string]any, len(tool.arguments))
		required := []string{}
		for _, arg := range tool.arguments {
			properties[arg.name] = arg.schema()
			if arg.required {
				required = append(required, arg.name)
			}
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required}
		writesDraft := tool.name == "storyboard_apply"
		out = append(out, map[string]any{"name": tool.name, "description": tool.description, "inputSchema": schema,
			"annotations": map[string]bool{"readOnlyHint": tool.name != "episode_quote" && !writesDraft,
				"destructiveHint": false, "openWorldHint": tool.command != nil}})
	}
	return out
}

func (a mcpToolArg) schema() map[string]any {
	schema := map[string]any{"type": a.kind, "description": a.description}
	switch a.kind {
	case "uuid":
		schema["type"], schema["pattern"] = "string", uuidPattern.String()
	case "object":
		if a.name == "spec" {
			schema["required"], schema["additionalProperties"] = []string{"operations"}, false
			schema["properties"] = storyboardMCPSpecProperties(a.choices)
		}
	case "string":
		schema["minLength"], schema["maxLength"] = 1, 4096
		if a.name == "authorization_id" {
			schema["pattern"] = "^[0-9a-f]{64}$"
		}
		if a.choices != nil {
			schema["enum"] = a.choices
		}
	case "integer":
		schema["minimum"] = 1
		if a.name == "revision" {
			schema["maximum"] = ^uint64(0)
		} else {
			schema["maximum"] = maxCapabilityPageSize
		}
	case "array":
		schema["items"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128}
		schema["minItems"], schema["maxItems"], schema["uniqueItems"] = 1, 512, true
	}
	return schema
}

type mcpInvocation struct {
	flags          []string
	plan           json.RawMessage
	storyboardSpec json.RawMessage
	pinned         bool
}

func (t mcpTool) invocation(raw json.RawMessage) (mcpInvocation, bool) {
	var invoke mcpInvocation
	var values map[string]json.RawMessage
	if raw != nil {
		var ok bool
		values, ok = mcpFields(raw)
		if !ok {
			return invoke, false
		}
	}
	invoke.flags = append(append([]string{}, t.command...), "--json")
	for _, a := range t.arguments {
		value := values[a.name]
		if value == nil {
			if a.required {
				return invoke, false
			}
			continue
		}
		delete(values, a.name)
		if a.kind == "object" {
			if !jsonObject(value) {
				return invoke, false
			}
			switch a.name {
			case "plan":
				invoke.plan = value
			case "spec":
				invoke.storyboardSpec = value
			default:
				return invoke, false
			}
			continue
		}
		args, ok := a.flagValues(value)
		if !ok {
			return invoke, false
		}
		for _, value := range args {
			// The flag name is static. Always pass value as data after the equals sign.
			invoke.flags = append(invoke.flags, "--"+a.flag+"="+value)
		}
	}
	return invoke, len(values) == 0
}

func (a mcpToolArg) flagValues(data json.RawMessage) ([]string, bool) {
	switch a.kind {
	case "uuid":
		value, ok := mcpReadString(data)
		return []string{value}, ok && validUUID(value)
	case "string":
		value, ok := mcpReadString(data)
		if !ok || value == "" || !validProductionCursor(value) ||
			(a.name == "authorization_id" && !validRunScope(value)) ||
			(a.choices != nil && !slices.Contains(a.choices, value)) {
			return nil, false
		}
		return []string{value}, true
	case "integer":
		value, err := strconv.ParseUint(string(data), 10, 64)
		if err != nil || value < 1 || (a.name != "revision" && value > maxCapabilityPageSize) {
			return nil, false
		}
		return []string{strconv.FormatUint(value, 10)}, true
	case "array":
		var values []string
		if json.Unmarshal(data, &values) != nil || len(values) == 0 || len(values) > 512 {
			return nil, false
		}
		seen := make(map[string]bool, len(values))
		for _, value := range values {
			if seen[value] || !nodePattern.MatchString(value) {
				return nil, false
			}
			seen[value] = true
		}
		return values, true
	default:
		return nil, false
	}
}

func (s *mcpSession) callTool(ctx context.Context, id json.RawMessage, key string, modern bool, params map[string]json.RawMessage) error {
	name, ok := mcpReadString(params["name"])
	delete(params, "name")
	rawArgs := params["arguments"]
	delete(params, "arguments")
	if !ok || name == "" || len(params) != 0 || (rawArgs != nil && !jsonObject(rawArgs)) {
		return s.invalidParams(id)
	}
	for _, tool := range s.tools {
		if tool.name == name {
			invoke, valid := tool.invocation(rawArgs)
			if !valid {
				return s.sendResult(id, modern, mcpToolFailure("invalid_tool_arguments", "Supply only the arguments and types listed by the tool schema."))
			}
			invoke.pinned = s.pinned
			return s.startTool(ctx, id, key, modern, invoke)
		}
	}
	return s.send(id, nil, &mcpRPCError{Code: -32602, Message: "Unknown tool"})
}

func (s *mcpSession) startTool(ctx context.Context, id json.RawMessage, key string, modern bool, invoke mcpInvocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.calls[key] != nil {
		return s.sendLocked(id, nil, &mcpRPCError{Code: -32600, Message: "Request ID is already in use"})
	}
	now := time.Now()
	if now.Sub(s.windowStart) >= time.Minute {
		s.windowStart, s.windowCalls = now, 0
	}
	if s.active >= mcpMaxActiveCalls || s.windowCalls >= mcpMaxCallsPerMin {
		result := mcpToolFailure("rate_limited", "The MCP server is busy. Wait before trying the tool again.")
		s.addResultMetadata(result, modern)
		return s.sendLocked(id, result, nil)
	}
	s.windowCalls++
	callCtx, cancel := context.WithTimeout(ctx, mcpCallTimeout)
	call := &mcpPendingCall{cancel: cancel}
	s.calls[key] = call
	s.active++
	s.wait.Add(1)
	// Scanner storage is reused on the next frame. Own the response ID.
	id = bytes.Clone(id)
	go func() {
		defer s.wait.Done()
		defer cancel()
		result := invoke.run(callCtx, s.version)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.active--
		if s.calls[key] == call {
			delete(s.calls, key)
			s.addResultMetadata(result, modern)
			_ = s.sendLocked(id, result, nil)
		}
	}()
	return nil
}

func (invoke mcpInvocation) run(ctx context.Context, version string) map[string]any {
	if invoke.plan != nil {
		validated, err := productionplan.Validate(invoke.plan)
		if err != nil {
			return mcpToolFailure("invalid_episode_plan", err.Error())
		}
		data, err := json.Marshal(map[string]any{"episode_plan": validated})
		if err != nil {
			return mcpToolFailure("internal_error", "Cannot serialize the validated plan summary.")
		}
		return mcpToolResult(data, false)
	}
	var stdout mcpOutputBuffer
	var exitCode int
	if invoke.storyboardSpec != nil {
		exitCode = executeWithStoryboardSpec(ctx, invoke.flags, &stdout, io.Discard, version, invoke.storyboardSpec)
	} else {
		exitCode = Execute(ctx, invoke.flags, &stdout, io.Discard, version)
	}
	if stdout.overflow {
		return mcpToolFailure("output_too_large", "This result is too large for MCP. Use a smaller query or the CLI.")
	}
	data := bytes.TrimSpace(stdout.buffer.Bytes())
	if !jsonObject(data) || !json.Valid(data) {
		return mcpToolFailure("internal_error", "The tool did not return a valid CLI result.")
	}
	if invoke.pinned {
		filtered, err := storyboardMCPResult(data)
		if err != nil {
			return mcpToolFailure("internal_error", "Cannot read the storyboard result.")
		}
		data = filtered
	}
	return mcpToolResult(data, exitCode != 0)
}

func mcpToolFailure(code, message string) map[string]any {
	data, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
	return mcpToolResult(data, true)
}

func mcpToolResult(data json.RawMessage, failed bool) map[string]any {
	return map[string]any{
		"content":           []map[string]string{{"type": "text", "text": string(data)}},
		"structuredContent": data, "isError": failed,
	}
}

type mcpOutputBuffer struct {
	buffer   bytes.Buffer
	overflow bool
}

func (w *mcpOutputBuffer) Write(p []byte) (int, error) {
	if len(p) > mcpMaxOutputBytes-w.buffer.Len() {
		w.overflow = true
		return 0, errors.New("MCP result exceeds the output limit")
	}
	return w.buffer.Write(p)
}
