// Package productionplan checks the structure and dependencies of a cloud episode plan offline.
package productionplan

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxBytes is the maximum UTF-8 plan JSON size, excluding an optional BOM.
const MaxBytes = 4 << 20

const (
	CanvasNativeWorkflow = "canvas-native-v1"
	CanvasDraft          = "draft"
	CanvasProduction     = "production"
)

// Summary identifies a validated plan without changing its original JSON.
type Summary struct {
	EpisodeID   string `json:"episode_id"`
	PlanVersion uint64 `json:"plan_version"`
	Workflow    string `json:"workflow,omitempty"`
	CanvasPhase string `json:"canvas_phase,omitempty"`
	Ratio       string `json:"ratio"`
	SceneCount  int    `json:"scene_count"`
	EntityCount int    `json:"entity_count"`
	ShotCount   int    `json:"shot_count"`
	StepCount   int    `json:"step_count"`
	DurationMS  int64  `json:"duration_ms"`
}

var (
	uuidPattern   = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)
	nodeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.:-]{0,127}$`)
)

type entity struct {
	kind    string
	version uint64
}

type line struct {
	shotID      string
	characterID string
}

type shotIndex struct {
	ids      map[string]bool
	lines    map[string]line
	bindings []stepBinding
	duration int64
}

// Validate checks the plan contract independently of a provider. Authorization,
// availability, and validation of provider-specific configuration require the site.
func Validate(data []byte) (Summary, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if len(data) > MaxBytes {
		return Summary{}, invalid("$", "must be at most 4 MiB")
	}
	if !utf8.Valid(data) || !json.Valid(data) {
		return Summary{}, invalid("$", "must be one UTF-8 JSON object")
	}

	root := parseObject(data, "$")
	id := required[string](&root, "episode_id")
	version := required[uint64](&root, "plan_version")
	ratio := required[string](&root, "ratio")
	workflow := optional[string](&root, "workflow")
	phase := optional[string](&root, "canvas_phase")
	scenes := required[[]json.RawMessage](&root, "scenes")
	entities := required[[]json.RawMessage](&root, "entities")
	shots := required[[]json.RawMessage](&root, "shots")
	steps := required[[]json.RawMessage](&root, "steps")
	switch {
	case root.err != nil:
		return Summary{}, root.err
	case !validUUID(id):
		return Summary{}, invalid("episode_id", "must be a nonzero UUID")
	case version == 0:
		return Summary{}, invalid("plan_version", "must be a positive integer")
	case ratio != "9:16" && ratio != "16:9":
		return Summary{}, invalid("ratio", "must be 9:16 or 16:9")
	case workflow != "" && workflow != CanvasNativeWorkflow:
		return Summary{}, invalid("workflow", "must be canvas-native-v1")
	case !ValidCanvasWorkflow(workflow, phase):
		return Summary{}, invalid("canvas_phase", "must be draft or production for canvas-native-v1, and omitted for legacy plans")
	case workflow != "" && len(scenes) == 0:
		return Summary{}, invalid("scenes", "include at least one authored scene for the canvas text cards")
	case phase == CanvasDraft && len(steps) > 0:
		return Summary{}, invalid("steps", "a canvas draft must not schedule generation steps")
	case phase == CanvasProduction && len(shots) == 0:
		return Summary{}, invalid("shots", "a canvas production plan must include at least one shot")
	}

	sceneOrders, err := validateScenes(scenes, workflow != "")
	if err != nil {
		return Summary{}, err
	}
	entityIDs, err := validateEntities(entities)
	if err != nil {
		return Summary{}, err
	}
	shotInfo, err := validateShots(shots, sceneOrders, entityIDs)
	if err != nil {
		return Summary{}, err
	}
	if err := validateSteps(steps, entityIDs, shotInfo, phase == CanvasProduction); err != nil {
		return Summary{}, err
	}
	return Summary{
		EpisodeID: strings.ToLower(id), PlanVersion: version, Ratio: ratio, Workflow: workflow, CanvasPhase: phase,
		SceneCount: len(scenes), EntityCount: len(entities), ShotCount: len(shots),
		StepCount: len(steps), DurationMS: shotInfo.duration,
	}, nil
}

// ValidCanvasWorkflow identifies a legacy plan or a known canvas workflow and
// phase. The same pair is used by plans and their server receipts.
func ValidCanvasWorkflow(workflow, phase string) bool {
	switch workflow {
	case "":
		return phase == ""
	case CanvasNativeWorkflow:
		return phase == CanvasDraft || phase == CanvasProduction
	default:
		return false
	}
}

func validID(id string) bool {
	return id != "" && len(id) <= 256 && strings.IndexFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}

// ValidEntityID reports whether an entity identifier can also be used as a
// single path segment when the entity is attached from the shared library.
func ValidEntityID(id string) bool {
	return utf8.ValidString(id) && validID(id) && id != "." && id != ".." && !strings.ContainsAny(id, "/\\")
}

func validUUID(id string) bool {
	return uuidPattern.MatchString(id) && id != "00000000-0000-0000-0000-000000000000"
}

func validateScenes(scenes []json.RawMessage, requireScript bool) (map[string]uint64, error) {
	orders := make(map[string]uint64, len(scenes))
	var previous uint64
	for i, raw := range scenes {
		o := parseObject(raw, indexed("scenes", i))
		id := required[string](&o, "scene_id")
		order := required[uint64](&o, "order")
		script := required[string](&o, "script")
		if o.err != nil {
			return nil, o.err
		}
		_, exists := orders[id]
		switch {
		case !validID(id) || exists:
			return nil, invalid(o.fieldPath("scene_id"), "must be a unique ID")
		case requireScript && strings.TrimSpace(script) == "":
			return nil, invalid(o.fieldPath("script"), "write the scene text to save on the canvas")
		case i > 0 && order <= previous:
			return nil, invalid(o.fieldPath("order"), "must increase in scene array order")
		}
		orders[id] = order
		previous = order
	}
	return orders, nil
}

func validateEntities(entities []json.RawMessage) (map[string]entity, error) {
	entries := make(map[string]entity, len(entities))
	for i, raw := range entities {
		o := parseObject(raw, indexed("entities", i))
		id := required[string](&o, "entity_id")
		kind := required[string](&o, "kind")
		version := required[uint64](&o, "version")
		assetIDs := required[[]json.RawMessage](&o, "baseline_asset_ids")
		voice := optional[string](&o, "voice_id")
		_ = required[string](&o, "description")
		if o.err != nil {
			return nil, o.err
		}
		_, exists := entries[id]
		switch {
		case !ValidEntityID(id) || exists:
			return nil, invalid(o.fieldPath("entity_id"), "must be a unique ID")
		case kind != "character" && kind != "location" && kind != "prop":
			return nil, invalid(o.fieldPath("kind"), "must be character, location or prop")
		case version == 0:
			return nil, invalid(o.fieldPath("version"), "must be a positive integer")
		case voice != "" && !validID(voice):
			return nil, invalid(o.fieldPath("voice_id"), "must be a valid voice ID")
		}
		assets := make(map[string]bool, len(assetIDs))
		for j, raw := range assetIDs {
			var id string
			if json.Unmarshal(raw, &id) != nil || !validUUID(id) || assets[strings.ToLower(id)] {
				return nil, invalid(indexed(o.fieldPath("baseline_asset_ids"), j), "must be a unique, nonzero asset UUID")
			}
			assets[strings.ToLower(id)] = true
		}
		entries[id] = entity{kind: kind, version: version}
	}
	return entries, nil
}

func validateShots(shots []json.RawMessage, scenes map[string]uint64, entities map[string]entity) (shotIndex, error) {
	index := shotIndex{ids: make(map[string]bool, len(shots)), lines: make(map[string]line)}
	nodes := make(map[string]bool)
	var previousSceneOrder, previousShotOrder uint64
	for i, raw := range shots {
		o := parseObject(raw, indexed("shots", i))
		id := required[string](&o, "shot_id")
		sceneID := required[string](&o, "scene_id")
		order := required[uint64](&o, "order")
		duration := required[int64](&o, "duration_ms")
		_ = required[string](&o, "description")
		nodeID := optional[string](&o, "target_node_id")
		bindings := required[[]json.RawMessage](&o, "reference_bindings")
		lines := required[[]json.RawMessage](&o, "lines")
		checkObjectField(&o, "generation_spec", true)
		if o.err != nil {
			return shotIndex{}, o.err
		}
		sceneOrder, sceneExists := scenes[sceneID]
		switch {
		case !nodeIDPattern.MatchString(id) || index.ids[id]:
			return shotIndex{}, invalid(o.fieldPath("shot_id"), "must be a unique shot ID")
		case !sceneExists:
			return shotIndex{}, invalid(o.fieldPath("scene_id"), "must reference an existing scene")
		case i > 0 && sceneOrder < previousSceneOrder:
			return shotIndex{}, invalid(o.fieldPath("scene_id"), "must follow scene array order")
		case i > 0 && sceneOrder == previousSceneOrder && order <= previousShotOrder:
			return shotIndex{}, invalid(o.fieldPath("order"), "must increase within its scene in shot array order")
		case duration <= 0 || duration > math.MaxInt64-index.duration:
			return shotIndex{}, invalid(o.fieldPath("duration_ms"), "must be positive and fit the total duration")
		case nodeID != "" && (!nodeIDPattern.MatchString(nodeID) || nodes[nodeID]):
			return shotIndex{}, invalid(o.fieldPath("target_node_id"), "must be a unique canvas node ID")
		}
		previousSceneOrder, previousShotOrder = sceneOrder, order
		index.ids[id] = true
		index.duration += duration
		if nodeID != "" {
			nodes[nodeID] = true
		}
		if err := validateLines(&index, id, duration, lines, entities, o.fieldPath("lines")); err != nil {
			return shotIndex{}, err
		}
		if err := validateBindings(&index, id, bindings, entities, o.fieldPath("reference_bindings")); err != nil {
			return shotIndex{}, err
		}
	}
	return index, nil
}

func validateLines(index *shotIndex, shotID string, duration int64, lines []json.RawMessage, entities map[string]entity, path string) error {
	var previousEnd int64
	for i, raw := range lines {
		o := parseObject(raw, indexed(path, i))
		id := required[string](&o, "line_id")
		character := required[string](&o, "character_id")
		text := required[string](&o, "text")
		start := required[int64](&o, "start_ms")
		end := required[int64](&o, "end_ms")
		voice := optional[string](&o, "voice_id")
		audio := optional[string](&o, "audio_asset_id")
		if o.err != nil {
			return o.err
		}
		_, exists := index.lines[id]
		switch {
		case !validID(id) || exists:
			return invalid(o.fieldPath("line_id"), "must be a unique dialogue ID")
		case entities[character].kind != "character":
			return invalid(o.fieldPath("character_id"), "must reference a declared character")
		case strings.TrimSpace(text) == "":
			return invalid(o.fieldPath("text"), "must contain dialogue text")
		case start < previousEnd || start >= duration:
			return invalid(o.fieldPath("start_ms"), "must fall within the shot and at or after the prior line ends")
		case end <= start || end > duration:
			return invalid(o.fieldPath("end_ms"), "must follow start_ms and fit within the shot duration")
		case voice != "" && !validID(voice):
			return invalid(o.fieldPath("voice_id"), "must be a valid voice ID")
		case audio != "" && !validUUID(audio):
			return invalid(o.fieldPath("audio_asset_id"), "must be a nonzero asset UUID")
		}
		index.lines[id] = line{shotID: shotID, characterID: character}
		previousEnd = end
	}
	return nil
}
