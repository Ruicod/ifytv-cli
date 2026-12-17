package ifytvcli

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"slices"
)

var storyboardMCPOperations = []string{"group.create", "node.create", "connection.create", "asset.attach"}

// storyboardMCPTools builds a separate allowlist. A model can only supply the
// declared tool arguments. Approval and the target project belong to the host.
func storyboardMCPTools(args []string) ([]mcpTool, error) {
	usage := errors.New("usage: ifytv mcp --storyboard --project UUID|URL --authorization-id ID")
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var storyboard bool
	var project, pin string
	flags.BoolFunc("storyboard", "", func(value string) error {
		if value != "true" || storyboard {
			return usage
		}
		storyboard = true
		return nil
	})
	flags.Func("project", "", func(value string) error {
		id, problem := projectTarget(value)
		if problem != nil || project != "" {
			return usage
		}
		project = id
		return nil
	})
	flags.Func("authorization-id", "", func(value string) error {
		if pin != "" || !validRunScope(value) {
			return usage
		}
		pin = value
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 || !storyboard || project == "" || pin == "" {
		return nil, usage
	}

	auth := "--authorization-id=" + pin
	canvas := func(command string) []string {
		return []string{"canvas", command, auth, "--project=" + project}
	}
	draft := append(canvas("storyboard"), "--spec=-")
	const policy = "Create drafts only. Links and attachments must target new cards created earlier in this batch."
	revision := mcpToolArg{name: "revision", flag: "revision", kind: "integer", required: true,
		description: "Exact revision from canvas_access. Keep it unchanged for a retry."}
	spec := mcpToolArg{name: "spec", kind: "object", required: true, choices: storyboardMCPOperations,
		description: "Inline canvas-agent-v1 operations. Use stable group_id and node_id values. For links use source_node_id and target_node_id. Attach one asset_id or upload_id to a node_id. " + policy}
	request := mcpToolArg{name: "request_id", flag: "request-id", kind: "uuid", required: true,
		description: "Unique UUID per batch. Reuse the original UUID for receipt lookup or an identical retry."}
	return []mcpTool{
		{"canvas_access", "Read the selected canvas revision and permissions available through this draft MCP session only. Full device grants and canvas contents are excluded.",
			canvas("access"), nil},
		{"canvas_models", "List published canvas models for draft settings. This does not authorize generation.",
			[]string{"canvas", "models"}, nil},
		{"storyboard_voices", "Look up available voice IDs without generating audio. Leave the voice unmatched if access is denied.",
			[]string{"capabilities", "search", auth, "--kind=voice"}, []mcpToolArg{
				mcpTextArg("query", "Voice search text.", false),
				mcpTextArg("cursor", "Continuation cursor returned by the preceding voice search.", false),
				{name: "limit", flag: "limit", kind: "integer", description: "Maximum number of voices to return."},
			}},
		{"canvas_edit_status", "Recover the receipt for a draft batch using its original request ID.",
			canvas("edit-status"), []mcpToolArg{request}},
		{"storyboard_check", "Check the proposed batch and project permissions without writing or generating.",
			draft, []mcpToolArg{revision, spec}},
		{"storyboard_apply", "Push drafts to the selected canvas. Return the project URL for the user to continue in the browser. " + policy,
			append(draft, "--apply"), []mcpToolArg{revision, spec, request}},
	}, nil
}

// Only report the permissions available through this MCP session. The host's
// actual device grant can be broader. Keep approval identifiers out of both
// structuredContent and the plain text fallback on success and failure.
func storyboardMCPResult(data json.RawMessage) (json.RawMessage, error) {
	fields, ok := mcpFields(data)
	if !ok {
		return nil, errors.New("invalid CLI result")
	}
	delete(fields, "authorization_id")
	delete(fields, "authorization_url")
	delete(fields, "user_code")
	if raw := fields["canvas_access"]; raw != nil {
		var access canvasAgentAccess
		if err := json.Unmarshal(raw, &access); err != nil {
			return nil, err
		}
		p := access.Permissions
		if p.Read == nil || p.Edit == nil || p.Attach == nil {
			return nil, errors.New("missing canvas permissions")
		}
		allowed := []string{}
		if *p.Read && *p.Edit {
			for _, op := range storyboardMCPOperations {
				if !slices.Contains(p.OperationTypes, op) || (op == "asset.attach" && !*p.Attach) {
					continue
				}
				if (op == "asset.attach" || op == "connection.create") && !slices.Contains(p.OperationTypes, "node.create") {
					continue
				}
				allowed = append(allowed, op)
			}
		}
		filtered, err := json.Marshal(map[string]any{
			"project_id": access.ProjectID, "contract": access.Contract, "revision": access.Revision,
			"permission_scope": "storyboard_mcp", "permissions": map[string]any{
				"read": *p.Read, "edit": len(allowed) > 0, "attach": slices.Contains(allowed, "asset.attach"),
				"operation_types": allowed,
			},
		})
		if err != nil {
			return nil, err
		}
		fields["canvas_access"] = filtered
	}
	return json.Marshal(fields)
}

func storyboardMCPSpecProperties(operations []string) map[string]any {
	fields := map[string]any{
		"op_id":    map[string]any{"type": "string", "pattern": nodePattern.String(), "description": "Unique within this batch."},
		"type":     map[string]any{"type": "string", "enum": operations},
		"kind":     map[string]any{"type": "string", "enum": []string{"text", "image", "audio", "video"}, "description": "Required for node.create."},
		"node_id":  map[string]any{"type": "string", "pattern": nodePattern.String()},
		"text":     map[string]any{"type": "string", "description": "Script or dialogue on a text card."},
		"prompt":   map[string]any{"type": "string", "description": "Draft generation prompt."},
		"position": map[string]any{"type": "object", "required": []string{"x", "y"}},
		"size":     map[string]any{"type": "object", "required": []string{"width", "height"}},
		"settings": map[string]any{"type": "object", "description": "New video cards require settings.seconds from 1 to 15. Use model, size, vquality for video and audioVoice, voiceText for narration."},
	}
	for _, operation := range operations {
		for _, name := range storyboardFields[operation] {
			if fields[name] == nil {
				fields[name] = map[string]any{"type": "string"}
			}
		}
	}
	return map[string]any{"operations": map[string]any{
		"type": "array", "minItems": 1, "maxItems": maxCanvasAgentOperations,
		"items": map[string]any{
			"type": "object", "required": []string{"op_id", "type"},
			"properties": fields, "additionalProperties": false,
		},
	}}
}
