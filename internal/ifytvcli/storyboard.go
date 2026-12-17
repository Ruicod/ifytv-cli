package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type storyboardReport struct {
	OperationCount int      `json:"operation_count"`
	OperationTypes []string `json:"required_operations"`
	Missing        []string `json:"missing,omitempty"`
}

func storyboardRevisionChanged() *failure {
	return fail("canvas_revision_changed", "The canvas changed. Review the current revision and reconcile the draft before submitting a new batch.")
}

func (c *client) storyboard(ctx context.Context, o options, result output, project string) (output, *failure) {
	raw := o.agentCanvas.storyboardSpec
	if raw == nil {
		var problem *failure
		raw, problem = readWorkflowSpec(o.spec, "invalid_storyboard")
		if problem != nil {
			return result, problem
		}
	}
	ops, problem := parseCanvasOperations(raw)
	if problem != nil {
		return result, problem
	}
	report, problem := checkStoryboard(ops)
	if problem != nil {
		return result, problem
	}
	result.Storyboard = report
	result, problem = c.readCanvasAccess(ctx, o, result, project)
	if problem != nil {
		return result, problem
	}
	p := result.CanvasAccess.Permissions
	if !*p.Read {
		report.Missing = append(report.Missing, "read")
	}
	for _, op := range report.OperationTypes {
		if op == "asset.attach" {
			if !*p.Attach {
				report.Missing = append(report.Missing, "canvas_attach")
			}
		} else if !*p.Edit && !slices.Contains(report.Missing, "canvas_edit") {
			report.Missing = append(report.Missing, "canvas_edit")
		}
		if !slices.Contains(p.OperationTypes, op) {
			report.Missing = append(report.Missing, op)
		}
	}
	if len(report.Missing) > 0 {
		return result, fail("storyboard_permission_denied", "Missing canvas permissions or operations: "+strings.Join(report.Missing, ", ")+". No draft submitted.")
	}
	changed := result.CanvasAccess.Revision != o.revision
	if !o.agentCanvas.apply {
		if changed {
			return result, storyboardRevisionChanged()
		}
		result.Status = "ready"
		return result, nil
	}
	// A lost reply can look like a concurrent edit. Only recover a matching
	// receipt at a different revision. Never rebase or post the old batch.
	return c.canvasEditReceipt(ctx, o, result, project+"/operations", ops, changed)
}

// This is intentionally narrower than the general canvas edit API. Never
// infer new permissions from operation types added by a future server.
var storyboardFields = map[string][]string{
	"group.create":      {"group_id", "parent_group_id", "title", "position", "size"},
	"node.create":       {"node_id", "kind", "group_id", "title", "text", "prompt", "position", "size", "settings"},
	"connection.create": {"connection_id", "source_node_id", "target_node_id", "source_port", "target_port"},
	"asset.attach":      {"node_id", "asset_id", "upload_id"},
}

var storyboardSettings = map[string][]string{
	"text":  {"model", "textCount", "fontSize", "reasoningEffort", "scriptCard"},
	"image": {"model", "size", "quality", "count", "background", "generationType", "imageStyle", "imagePreset", "panorama"},
	"audio": {"model", "audioVoice", "audioCardMode", "audioFormat", "audioSpeed", "audioEmotion", "audioVolume", "audioPitch", "audioPolyphone", "audioInstructions", "lyrics", "voiceText", "playbackRate"},
	"video": {"model", "size", "vquality", "seconds", "videoCardMode", "cliVideoMode", "generateAudio", "watermark", "faceCheck"},
}

func storyboardID(id string) bool {
	return nodePattern.MatchString(id) && id != "__proto__" && id != "prototype" && id != "constructor"
}

func checkStoryboard(ops json.RawMessage) (*storyboardReport, *failure) {
	var rows []json.RawMessage
	if json.Unmarshal(ops, &rows) != nil || len(rows) == 0 || len(rows) > maxCanvasAgentOperations {
		return nil, fail("invalid_storyboard", "Supply a batch of 1 to 64 draft operations.")
	}
	report := &storyboardReport{OperationCount: len(rows)}
	created := make(map[string]string)
	taken := make(map[string]bool)
	for i, row := range rows {
		invalid := func(reason string) (*storyboardReport, *failure) {
			return nil, fail("invalid_storyboard", fmt.Sprintf("operations[%d]: %s", i, reason))
		}
		f, ok := mcpFields(row)
		field := func(name string) string {
			value, _ := mcpReadString(f[name])
			return value
		}
		op, node, kind := field("type"), field("node_id"), field("kind")
		allowed := storyboardFields[op]
		if !ok || allowed == nil || !nodePattern.MatchString(field("op_id")) {
			return invalid("Use only draft groups, cards, references and links with unique keys.")
		}
		for name, value := range f {
			if string(value) == "null" || (name != "op_id" && name != "type" && !slices.Contains(allowed, name)) {
				return invalid("Unexpected or null field for " + op + ".")
			}
		}
		if entity, ok := strings.CutSuffix(op, ".create"); ok {
			name := entity + "_id"
			id := field(name)
			if entity != "connection" || f[name] != nil {
				if !storyboardID(id) || taken[id] {
					return invalid("Use distinct, valid IDs for groups, cards and connections.")
				}
				taken[id] = true
			}
		}
		switch op {
		case "node.create":
			if storyboardSettings[kind] == nil {
				return invalid("Create a text, image, audio or video card.")
			}
			created[node] = kind
			if kind != "text" && f["text"] != nil {
				return invalid("Only text cards accept text. Use prompt for other card types.")
			}
			if !validStoryboardSettings(f["settings"], kind) {
				return invalid("Use draft settings for this card type. New video cards require settings.seconds from 1 to 15.")
			}
		case "asset.attach":
			if created[node] == "" || created[node] == "text" {
				return invalid("Attach media to a new media card in this batch.")
			}
			if (f["asset_id"] != nil) == (f["upload_id"] != nil) || !validUUID(field("asset_id")+field("upload_id")) {
				return invalid("Use exactly one project asset_id or staged upload_id.")
			}
		case "connection.create":
			from, to := field("source_node_id"), field("target_node_id")
			if !storyboardID(from) || from == to || created[to] == "" {
				return invalid("Link a distinct source to a new target card in this batch.")
			}
		}
		if !slices.Contains(report.OperationTypes, op) {
			report.OperationTypes = append(report.OperationTypes, op)
		}
	}
	return report, nil
}

func validStoryboardSettings(raw json.RawMessage, kind string) bool {
	needsSeconds := kind == "video"
	if raw == nil {
		return !needsSeconds
	}
	fields, ok := mcpFields(raw)
	if !ok || (needsSeconds && fields["seconds"] == nil) {
		return false
	}
	for key, value := range fields {
		if !slices.Contains(storyboardSettings[kind], key) || string(value) == "null" {
			return false
		}
		if key == "seconds" {
			seconds, quoted := mcpReadString(value)
			if !quoted {
				seconds = string(value)
			}
			n, err := strconv.Atoi(seconds)
			if err != nil || n < 1 || n > 15 || strconv.Itoa(n) != seconds {
				return false
			}
		}
	}
	return true
}
