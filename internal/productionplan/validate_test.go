package productionplan

import (
	"errors"
	"strings"
	"testing"
)

const validPlan = `{
	"episode_id":"003D9550-C1BB-4892-84FF-307FB7A2E5B6",
	"plan_version":9007199254740993,
	"ratio":"9:16",
	"scenes":[
		{"scene_id":"home","order":0,"script":"Mara reads a letter."},
		{"scene_id":"駅","order":1,"script":"She leaves for the station."}
	],
	"entities":[
		{"entity_id":"mara","kind":"character","version":2,"baseline_asset_ids":[],"voice_id":"voice-model-42","description":"Blue coat"},
		{"entity_id":"station","kind":"location","version":1,"baseline_asset_ids":["11111111-2222-3333-4444-555555555555"],"description":"Train station"}
	],
	"shots":[
		{"shot_id":"shot-1","scene_id":"home","order":0,"duration_ms":6000,"description":"Close-up",
		 "target_node_id":"node-1",
		 "reference_bindings":[
			{"entity_id":"mara","version":2,"kind":"image","slot":1,"from_step_id":"portrait","output_slot":"image"},
			{"entity_id":"mara","version":2,"kind":"speech","slot":1,"from_step_id":"voice","output_slot":"audio"}
		 ],
		 "lines":[{"line_id":"line-1","character_id":"mara","text":"I am coming.","start_ms":0,"end_ms":1600},
		          {"line_id":"line-2","character_id":"mara","text":"Wait for me.","start_ms":2000,"end_ms":3200}]
		},
		{"shot_id":"shot-2","scene_id":"駅","order":0,"duration_ms":4000,"description":"Wide shot",
		 "target_node_id":"node-2",
		 "reference_bindings":[{"entity_id":"station","version":1,"kind":"image","slot":1,"asset_id":"11111111-2222-3333-4444-555555555555"}],
		 "lines":[]}
	],
	"steps":[
		{"step_id":"video","kind":"video","shot_id":"shot-1","depends_on":["voice"],"config":{"provider_specific_option":true},"output_slots":["video"]},
		{"step_id":"portrait","kind":"image","entity_id":"mara","depends_on":[],"config":{},"output_slots":["image"]},
		{"step_id":"voice","kind":"speech","shot_id":"shot-1","line_id":"line-1","depends_on":["portrait"],"config":{},"output_slots":["audio"]}
	]
}`

func TestValidateSummarizesPlanAndAllowsForwardAndTransitiveReferences(t *testing.T) {
	data := append([]byte{0xef, 0xbb, 0xbf}, []byte(validPlan)...)
	got, err := Validate(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{
		EpisodeID: "003d9550-c1bb-4892-84ff-307fb7a2e5b6", PlanVersion: 9007199254740993, Ratio: "9:16",
		SceneCount: 2, EntityCount: 2, ShotCount: 2, StepCount: 3, DurationMS: 10000,
	}
	if got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}
}

func TestValidateAllowsTextOnlyDrafts(t *testing.T) {
	got, err := Validate([]byte(`{
		"episode_id":"003d9550-c1bb-4892-84ff-307fb7a2e5b6","plan_version":1,"ratio":"16:9",
		"scenes":[{"scene_id":"first","order":1,"script":"A draft"}],
		"entities":[],"shots":[],"steps":[]
	}`))
	if err != nil || got.SceneCount != 1 || got.ShotCount != 0 || got.DurationMS != 0 {
		t.Fatalf("draft summary = %+v, error = %v", got, err)
	}
}

func TestValidateReportsInvalidPlanFields(t *testing.T) {
	tests := []struct{ name, old, new, path string }{
		{"missing array", `"entities":`, `"other_entities":`, "entities"},
		{"null array", `"lines":[]`, `"lines":null`, "shots[1].lines"},
		{"invalid UUID", "003D9550-C1BB-4892-84FF-307FB7A2E5B6", "secret-not-an-id", "episode_id"},
		{"unsafe canvas node", `"target_node_id":"node-2"`, `"target_node_id":"a/b"`, "shots[1].target_node_id"},
		{"duplicate canvas node", `"target_node_id":"node-2"`, `"target_node_id":"node-1"`, "shots[1].target_node_id"},
		{"scene order", `"scene_id":"駅","order":1`, `"scene_id":"駅","order":0`, "scenes[1].order"},
		{"shot order", `"shot_id":"shot-2","scene_id":"駅","order":0`, `"shot_id":"shot-2","scene_id":"home","order":0`, "shots[1].order"},
		{"unknown scene", `"shot_id":"shot-2","scene_id":"駅"`, `"shot_id":"shot-2","scene_id":"absent"`, "shots[1].scene_id"},
		{"noninteger time", `"end_ms":1600`, `"end_ms":1600.5`, "shots[0].lines[0].end_ms"},
		{"line outside shot", `"end_ms":1600`, `"end_ms":6001`, "shots[0].lines[0].end_ms"},
		{"overlapping lines", `"start_ms":2000`, `"start_ms":1599`, "shots[0].lines[1].start_ms"},
		{"duplicate line ID", `"line_id":"line-2"`, `"line_id":"line-1"`, "shots[0].lines[1].line_id"},
		{"invalid dialogue character", `"character_id":"mara"`, `"character_id":"station"`, "shots[0].lines[0].character_id"},
		{"slot gap", `"kind":"image","slot":1`, `"kind":"image","slot":2`, "shots[0].reference_bindings[0].slot"},
		{"entity version mismatch", `"version":2,"kind":"image"`, `"version":3,"kind":"image"`, "shots[0].reference_bindings[0].version"},
		{"ambiguous asset source", `"from_step_id":"portrait"`, `"asset_id":"11111111-2222-3333-4444-555555555555","from_step_id":"portrait"`, "shots[0].reference_bindings[0].asset_id"},
		{"output slot not declared", `"output_slot":"image"`, `"output_slot":"unavailable"`, "shots[0].reference_bindings[0].output_slot"},
		{"wrong output kind", `"from_step_id":"portrait","output_slot":"image"`, `"from_step_id":"voice","output_slot":"audio"`, "shots[0].reference_bindings[0].from_step_id"},
		{"missing consumer dependency", `"depends_on":["voice"]`, `"depends_on":[]`, "shots[0].reference_bindings[0].from_step_id"},
		{"unknown dependency", `"depends_on":["voice"]`, `"depends_on":["absent"]`, "steps[0].depends_on[0]"},
		{"duplicate dependency", `"depends_on":["voice"]`, `"depends_on":["voice","voice"]`, "steps[0].depends_on[1]"},
		{"cycle", `"depends_on":["portrait"]`, `"depends_on":["video"]`, "steps[2].depends_on[0]"},
		{"unknown step entity", `"kind":"image","entity_id":"mara"`, `"kind":"image","entity_id":"absent"`, "steps[1].entity_id"},
		{"duplicate output slot", `"output_slots":["image"]`, `"output_slots":["image","image"]`, "steps[1].output_slots[1]"},
		{"config must be an object", `"config":{}`, `"config":[]`, "steps[1].config"},
		{"duplicate input key", `"duration_ms":6000`, `"duration_ms":6000,"duration_ms":6000`, "shots[0].duration_ms"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(validPlan, tt.old) {
				t.Fatal("test fixture does not contain the old value")
			}
			_, err := Validate([]byte(strings.Replace(validPlan, tt.old, tt.new, 1)))
			expectPath(t, err, tt.path)
			if strings.Contains(err.Error(), "secret-not-an-id") {
				t.Fatalf("validator echoed supplied content: %v", err)
			}
		})
	}
}

func TestValidateRejectsInvalidEncodingAndExcessSize(t *testing.T) {
	for _, data := range [][]byte{
		[]byte{0xff},
		[]byte("null"),
		[]byte(validPlan + validPlan),
		[]byte(strings.Repeat(" ", 4<<20) + validPlan),
	} {
		_, err := Validate(data)
		expectPath(t, err, "$")
	}
}

func TestValidateDoesNotEchoUnknownDuplicateKeys(t *testing.T) {
	const opaque = "private-opaque-value"
	data := strings.Replace(validPlan, `"provider_specific_option":true`, `"`+opaque+`":true,"`+opaque+`":true`, 1)
	_, err := Validate([]byte(data))
	expectPath(t, err, "steps[0].config")
	if strings.Contains(err.Error(), opaque) {
		t.Fatalf("validator echoed supplied content: %v", err)
	}
}

func expectPath(t *testing.T, err error, want string) {
	t.Helper()
	var field *FieldError
	if !errors.As(err, &field) || field.Path != want {
		t.Fatalf("error = %v, want FieldError at %s", err, want)
	}
}
