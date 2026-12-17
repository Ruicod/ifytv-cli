package productionplan

import (
	"encoding/json"
	"slices"
)

type stepBinding struct {
	path     string
	shotID   string
	entityID string
	kind     string
	producer string
	output   string
}

func validateBindings(index *shotIndex, shotID string, bindings []json.RawMessage, entities map[string]entity, path string) error {
	slots := make(map[string]uint64, 3)
	for i, raw := range bindings {
		o := parseObject(raw, indexed(path, i))
		entityID := required[string](&o, "entity_id")
		version := required[uint64](&o, "version")
		kind := required[string](&o, "kind")
		slot := required[uint64](&o, "slot")
		asset := optional[string](&o, "asset_id")
		producer := optional[string](&o, "from_step_id")
		output := optional[string](&o, "output_slot")
		if o.err != nil {
			return o.err
		}
		source, exists := entities[entityID]
		switch {
		case !exists:
			return invalid(o.fieldPath("entity_id"), "must reference a declared entity")
		case version != source.version:
			return invalid(o.fieldPath("version"), "must match the declared entity version")
		case kind != "image" && kind != "speech" && kind != "video":
			return invalid(o.fieldPath("kind"), "must be image, speech or video")
		case slot != slots[kind]+1:
			return invalid(o.fieldPath("slot"), "must increase from 1 in each media kind's input order")
		}
		slots[kind] = slot
		if _, hasAsset := o.fields["asset_id"]; hasAsset {
			if _, hasProducer := o.fields["from_step_id"]; hasProducer {
				return invalid(o.fieldPath("asset_id"), "cannot be combined with a step output")
			}
			if _, hasSlot := o.fields["output_slot"]; hasSlot {
				return invalid(o.fieldPath("asset_id"), "cannot be combined with a step output")
			}
			if !validUUID(asset) {
				return invalid(o.fieldPath("asset_id"), "must be a nonzero asset UUID")
			}
			continue
		}
		if !nodeIDPattern.MatchString(producer) {
			return invalid(o.fieldPath("from_step_id"), "must name the step producing the referenced asset")
		}
		if !validID(output) {
			return invalid(o.fieldPath("output_slot"), "must name the referenced step output")
		}
		index.bindings = append(index.bindings, stepBinding{
			path: o.path, shotID: shotID, entityID: entityID, kind: kind,
			producer: producer, output: output,
		})
	}
	return nil
}

type step struct {
	kind     string
	entityID string
	shotID   string
	outputs  map[string]bool
	deps     []int
}

func validateSteps(rows []json.RawMessage, entities map[string]entity, shots shotIndex, nativeProduction bool) error {
	indexes := make(map[string]int, len(rows))
	steps := make([]step, len(rows))
	dependencies := make([][]string, len(rows))
	renderIndex, publishIndex := -1, -1
	for i, raw := range rows {
		o := parseObject(raw, indexed("steps", i))
		id := required[string](&o, "step_id")
		kind := required[string](&o, "kind")
		entityID := optional[string](&o, "entity_id")
		shotID := optional[string](&o, "shot_id")
		lineID := optional[string](&o, "line_id")
		inputs := required[[]json.RawMessage](&o, "depends_on")
		outputs := required[[]json.RawMessage](&o, "output_slots")
		checkObjectField(&o, "config", false)
		if o.err != nil {
			return o.err
		}
		_, hasID := indexes[id]
		_, hasEntity := entities[entityID]
		timedLine, hasLine := shots.lines[lineID]
		switch {
		case !nodeIDPattern.MatchString(id) || hasID:
			return invalid(o.fieldPath("step_id"), "must be a unique step ID")
		case !validStepKind(kind) && !(nativeProduction && kind == "audio"):
			return invalid(o.fieldPath("kind"), "must be image, speech, video, render or publish; native plans also support audio")
		case entityID != "" && !hasEntity:
			return invalid(o.fieldPath("entity_id"), "must reference a declared entity")
		case shotID != "" && !shots.ids[shotID]:
			return invalid(o.fieldPath("shot_id"), "must reference a declared shot")
		case lineID != "" && (!hasLine || (shotID != "" && shotID != timedLine.shotID)):
			return invalid(o.fieldPath("line_id"), "must reference a declared line in the selected shot")
		case lineID != "" && entityID != "" && entityID != timedLine.characterID:
			return invalid(o.fieldPath("entity_id"), "must match the selected line's character")
		}
		if nativeProduction {
			switch kind {
			case "render":
				if renderIndex != -1 {
					return invalid(o.fieldPath("kind"), "use one final cloud render step")
				}
				renderIndex = i
			case "publish":
				if publishIndex != -1 {
					return invalid(o.fieldPath("kind"), "use one final canvas publish step")
				}
				publishIndex = i
			case "audio":
				config := parseObject(o.fields["config"], o.fieldPath("config"))
				role := required[string](&config, "role")
				if config.err != nil {
					return config.err
				}
				if role != "music" && role != "sfx" {
					return invalid(config.fieldPath("role"), "must be music or sfx; use a speech step for dialogue")
				}
			}
		}
		names := make(map[string]bool, len(outputs))
		for j, raw := range outputs {
			var name string
			if json.Unmarshal(raw, &name) != nil || !validID(name) || names[name] {
				return invalid(indexed(o.fieldPath("output_slots"), j), "must be a unique output slot ID")
			}
			names[name] = true
		}
		inputIDs := make([]string, len(inputs))
		for j, raw := range inputs {
			if json.Unmarshal(raw, &inputIDs[j]) != nil || !nodeIDPattern.MatchString(inputIDs[j]) {
				return invalid(dependencyPath(i, j), "must be a step ID")
			}
		}
		if lineID != "" {
			if entityID == "" {
				entityID = timedLine.characterID
			}
			if shotID == "" {
				shotID = timedLine.shotID
			}
		}
		indexes[id] = i
		steps[i] = step{kind: kind, entityID: entityID, shotID: shotID, outputs: names}
		dependencies[i] = inputIDs
	}

	for i, inputs := range dependencies {
		seen := make(map[int]bool, len(inputs))
		for j, id := range inputs {
			index, exists := indexes[id]
			switch {
			case !exists:
				return invalid(dependencyPath(i, j), "must reference a declared step")
			case seen[index]:
				return invalid(dependencyPath(i, j), "duplicates a step dependency")
			}
			seen[index] = true
			steps[i].deps = append(steps[i].deps, index)
		}
	}
	if err := checkAcyclic(steps); err != nil {
		return err
	}
	if nativeProduction && (renderIndex == -1 || publishIndex == -1 || !slices.Contains(steps[publishIndex].deps, renderIndex)) {
		return invalid("steps", "include one cloud render and a final canvas publish step that depends on it")
	}
	return checkBindingOutputs(steps, indexes, shots.bindings)
}

func validStepKind(kind string) bool {
	switch kind {
	case "image", "speech", "video", "render", "publish":
		return true
	default:
		return false
	}
}

func dependencyPath(stepIndex, inputIndex int) string {
	return indexed(indexed("steps", stepIndex)+".depends_on", inputIndex)
}

func checkAcyclic(steps []step) error {
	const visiting, done = 1, 2
	colors := make([]uint8, len(steps))
	var visit func(int) error
	visit = func(index int) error {
		colors[index] = visiting
		for i, source := range steps[index].deps {
			switch colors[source] {
			case visiting:
				return invalid(dependencyPath(index, i), "creates a step dependency cycle")
			case 0:
				if err := visit(source); err != nil {
					return err
				}
			}
		}
		colors[index] = done
		return nil
	}
	for index := range steps {
		if colors[index] == 0 {
			if err := visit(index); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkBindingOutputs(steps []step, indexes map[string]int, bindings []stepBinding) error {
	byShot := make(map[string][]stepBinding)
	for _, binding := range bindings {
		index, exists := indexes[binding.producer]
		if !exists {
			return invalid(binding.path+".from_step_id", "must reference a declared step")
		}
		source := steps[index]
		if (source.kind != binding.kind && !(source.kind == "render" && binding.kind == "video")) ||
			(source.entityID != "" && source.entityID != binding.entityID) {
			return invalid(binding.path+".from_step_id", "must produce the declared kind of reference for this entity")
		}
		if !source.outputs[binding.output] {
			return invalid(binding.path+".output_slot", "must reference a declared output slot of the producing step")
		}
		byShot[binding.shotID] = append(byShot[binding.shotID], binding)
	}

	seen := make([]int, len(steps))
	for index, step := range steps {
		inputs := byShot[step.shotID]
		if step.kind != "video" || len(inputs) == 0 {
			continue
		}
		missing := make(map[int]bool, len(inputs))
		for _, input := range inputs {
			missing[indexes[input.producer]] = true
		}
		mark := index + 1
		stack := append([]int(nil), step.deps...)
		for len(stack) > 0 && len(missing) > 0 {
			end := len(stack) - 1
			source := stack[end]
			stack = stack[:end]
			if seen[source] == mark {
				continue
			}
			seen[source] = mark
			delete(missing, source)
			stack = append(stack, steps[source].deps...)
		}
		for _, input := range inputs {
			if missing[indexes[input.producer]] {
				return invalid(input.path+".from_step_id", "the shot's video step must depend on the reference producer")
			}
		}
	}
	return nil
}
