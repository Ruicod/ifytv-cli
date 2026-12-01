package ifytvcli

import (
	"context"
	"reflect"

	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

type productionCanvasLayout struct {
	Groups            map[string]string `json:"groups"`
	ScriptNodeIDs     []string          `json:"script_node_ids"`
	StoryboardNodeIDs map[string]string `json:"storyboard_node_ids"`
	PublishNodeID     string            `json:"publish_node_id,omitempty"`
}

func canvasWorkflowUnavailable() *failure {
	return fail("canvas_workflow_unavailable", "The site did not confirm the canvas-native workflow. Keep the episode and its existing cards.")
}

func productionRunReplyFailure(run *productionRun, want productionRunIdentity) *failure {
	if want.workflow != "" && run.Workflow != want.workflow {
		return canvasWorkflowUnavailable()
	}
	if want.canvasPhase == productionplan.CanvasProduction && run.CanvasPhase == productionplan.CanvasDraft {
		return fail("canvas_workflow_not_ready", "This is a saved canvas draft. Save a production version of the same episode before quoting or resuming generation.")
	}
	if !run.validate(want) {
		return invalidProductionRunReply()
	}
	return nil
}

func (r *productionRun) validCanvasLayout(completePage bool) bool {
	if !productionplan.ValidCanvasWorkflow(r.Workflow, r.CanvasPhase) {
		return false
	}
	layout := r.CanvasLayout
	if r.Workflow == "" {
		return layout == nil
	}
	if layout == nil || len(layout.Groups) != 6 || len(layout.ScriptNodeIDs) == 0 || layout.StoryboardNodeIDs == nil {
		return false
	}
	claimed := make(map[string]bool, len(layout.Groups)+len(layout.ScriptNodeIDs)+len(layout.StoryboardNodeIDs)+1)
	claim := func(id string) bool {
		if !nodePattern.MatchString(id) || claimed[id] {
			return false
		}
		claimed[id] = true
		return true
	}
	for _, stage := range []string{"script", "characters", "storyboard", "images", "video", "post"} {
		if !claim(layout.Groups[stage]) {
			return false
		}
	}
	for _, node := range layout.ScriptNodeIDs {
		if !claim(node) {
			return false
		}
	}
	for shot, node := range layout.StoryboardNodeIDs {
		if !nodePattern.MatchString(shot) || !claim(node) {
			return false
		}
	}
	if r.CanvasPhase == productionplan.CanvasDraft {
		return (r.Status == "planned" || r.Status == "blocked" || r.Status == "canceled") &&
			(r.NextAction.Type == "fix_input" || r.NextAction.Type == "authorize" || r.NextAction.Type == "done") &&
			len(r.Steps) == 0 && r.NextCursor == "" && r.Artifact == nil && (layout.PublishNodeID == "" || claim(layout.PublishNodeID))
	}
	if len(layout.StoryboardNodeIDs) == 0 || len(r.Steps) == 0 || !nodePattern.MatchString(layout.PublishNodeID) ||
		claimed[layout.PublishNodeID] {
		return false
	}
	if r.Artifact != nil && r.Artifact.NodeID != "" && r.Artifact.NodeID != layout.PublishNodeID {
		return false
	}
	var renders, publishes int
	for _, step := range r.Steps {
		if step.NodeID == "" || claimed[step.NodeID] || (step.Kind == "publish") != (step.NodeID == layout.PublishNodeID) ||
			(step.ShotID != "" && layout.StoryboardNodeIDs[step.ShotID] == "") {
			return false
		}
		switch step.Kind {
		case "image", "speech", "audio", "video":
		case "render":
			renders++
		case "publish":
			publishes++
		default:
			return false
		}
	}
	return renders <= 1 && publishes <= 1 && (!completePage || (renders == 1 && publishes == 1))
}

// Verify all steps before a native quote or mutation. The first page may not
// contain the final cards of a long episode.
func (c *client) confirmCanvasProduction(ctx context.Context, path string, want productionRunIdentity) *failure {
	first, problem := c.readProductionRun(ctx, path, want, "")
	if problem != nil {
		return problem
	}
	if len(first.PlanIssues) > 0 {
		return fail("canvas_workflow_not_ready", "This canvas plan has unresolved issues. Read episode status for plan_issues and update the plan before quoting or resuming.")
	}
	if first.NextCursor == "" {
		return nil
	}
	want.episodeID, want.planVersion = first.EpisodeID, first.PlanVersion
	run, cursor := *first, first.NextCursor
	seen := make(map[string]bool)
	allSteps := append([]productionRunStep(nil), first.Steps...)
	for _, step := range allSteps {
		seen[step.StepID] = true
	}
	cursors := make(map[string]bool)
	for range maxCanvasSnapshotPages {
		if cursors[cursor] {
			return invalidProductionRunReply()
		}
		cursors[cursor] = true
		page, problem := c.readProductionRun(ctx, path, want, cursor)
		if problem != nil {
			return problem
		}
		if page.Revision != first.Revision || len(page.PlanIssues) > 0 || !reflect.DeepEqual(page.CanvasLayout, first.CanvasLayout) {
			return fail("canvas_snapshot_changed", "The canvas changed while checking its native cards. Read the updated run before continuing.")
		}
		for _, step := range page.Steps {
			if seen[step.StepID] {
				return invalidProductionRunReply()
			}
			seen[step.StepID] = true
		}
		if len(allSteps)+len(page.Steps) > maxCanvasSnapshotItems {
			return invalidProductionRunReply()
		}
		allSteps = append(allSteps, page.Steps...)
		cursor = page.NextCursor
		if cursor == "" {
			run.Steps = allSteps
			if !run.validCanvasLayout(true) {
				return invalidProductionRunReply()
			}
			return nil
		}
	}
	return invalidProductionRunReply()
}
