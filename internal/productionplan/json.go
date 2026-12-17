package productionplan

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// FieldError identifies the invalid part of the plan without printing its contents.
type FieldError struct {
	Path    string
	Message string
}

func (e *FieldError) Error() string {
	return e.Path + ": " + e.Message
}

func invalid(path, message string) *FieldError {
	return &FieldError{Path: path, Message: message}
}

func indexed(path string, i int) string {
	return fmt.Sprintf("%s[%d]", path, i)
}

type object struct {
	path   string
	fields map[string]json.RawMessage
	err    *FieldError
}

// Parse every structured record separately so field errors retain array indices.
// The complete document is checked for valid JSON before any record is parsed.
func parseObject(raw json.RawMessage, path string) object {
	value := object{path: path, fields: make(map[string]json.RawMessage)}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		value.err = invalid(path, "must be a JSON object")
		return value
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	_, _ = dec.Token()
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			value.err = invalid(path, "must be a JSON object")
			return value
		}
		if _, exists := value.fields[key]; exists {
			// Report recognized schema fields by name. Arbitrary extension
			// keys are user data and may themselves contain private content.
			duplicatePath := path
			if knownPlanField(key) {
				duplicatePath = value.fieldPath(key)
			}
			value.err = invalid(duplicatePath, "appears more than once in the same object")
			return value
		}
		var field json.RawMessage
		if err := dec.Decode(&field); err != nil {
			value.err = invalid(path, "contains invalid JSON")
			return value
		}
		value.fields[key] = field
	}
	return value
}

func knownPlanField(key string) bool {
	switch key {
	case "episode_id", "plan_version", "ratio", "workflow", "canvas_phase", "scenes", "entities", "shots", "steps",
		"scene_id", "order", "script", "entity_id", "kind", "version", "baseline_asset_ids",
		"voice_id", "description", "shot_id", "duration_ms", "target_node_id", "reference_bindings",
		"lines", "generation_spec", "line_id", "character_id", "text", "start_ms", "end_ms",
		"audio_asset_id", "step_id", "depends_on", "config", "output_slots", "slot", "asset_id",
		"from_step_id", "output_slot":
		return true
	default:
		return false
	}
}

func (o *object) fieldPath(key string) string {
	if o.path == "$" {
		return key
	}
	return o.path + "." + key
}

func readField[T any](o *object, key string, optional bool) T {
	var result T
	if o.err != nil {
		return result
	}
	raw, exists := o.fields[key]
	if !exists {
		if !optional {
			o.err = invalid(o.fieldPath(key), "is required")
		}
		return result
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &result) != nil {
		o.err = invalid(o.fieldPath(key), "has the wrong JSON type or numeric range")
	}
	return result
}

func required[T any](o *object, key string) T {
	return readField[T](o, key, false)
}

func optional[T any](o *object, key string) T {
	return readField[T](o, key, true)
}

func checkObjectField(o *object, key string, allowMissing bool) {
	if data := readField[json.RawMessage](o, key, allowMissing); o.err == nil && data != nil {
		o.err = parseObject(data, o.fieldPath(key)).err
	}
}
