package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/Ruicod/ifytv-cli/internal/episodeqa"
	"github.com/Ruicod/ifytv-cli/internal/install"
	"github.com/Ruicod/ifytv-cli/internal/productionplan"
)

type failure struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	HTTPStatus        int    `json:"http_status,omitempty"`
	RetryAfterSeconds int64  `json:"retry_after_seconds,omitempty"`
	retryAfter        time.Duration
	invalidDevice     bool
}

func fail(code, message string) *failure { return &failure{Code: code, Message: message} }

func contextFailure(ctx context.Context) *failure {
	if ctx.Err() == context.DeadlineExceeded {
		return fail("timeout", "The operation timed out. Resume using the same run or task.")
	}
	return fail("canceled", "Operation interrupted. Resume using the same run or task.")
}

func (f *failure) retryable() bool {
	if f.Code == "canvas_asset_daily_limit" {
		return false
	}
	return f.Code == "network_error" || f.HTTPStatus == 429 || f.HTTPStatus == 502 || f.HTTPStatus == 503 || f.HTTPStatus == 504
}

type Task struct {
	Status    string `json:"status,omitempty"`
	Phase     string `json:"phase,omitempty"`
	Progress  *int   `json:"progress,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

type output struct {
	Task
	TaskID             string                       `json:"task_id,omitempty"`
	Run                string                       `json:"run,omitempty"`
	WorkspaceID        string                       `json:"workspace_id,omitempty"`
	WorkspaceKind      string                       `json:"workspace_kind,omitempty"`
	Workspaces         *[]canvasWorkspace           `json:"workspaces,omitempty"`
	DefaultWorkspaceID string                       `json:"default_workspace_id,omitempty"`
	ProjectID          string                       `json:"project_id,omitempty"`
	NodeID             string                       `json:"node_id,omitempty"`
	AssetID            string                       `json:"asset_id,omitempty"`
	ProjectURL         string                       `json:"project_url,omitempty"`
	Canvas             *canvasSnapshot              `json:"canvas,omitempty"`
	CanvasModelCatalog *canvasModelCatalog          `json:"canvas_model_catalog,omitempty"`
	CanvasProjects     *canvasAgentProjectPage      `json:"canvas_projects,omitempty"`
	CanvasAccess       *canvasAgentAccess           `json:"canvas_access,omitempty"`
	Storyboard         *storyboardReport            `json:"storyboard,omitempty"`
	CanvasEdit         *canvasAgentReceipt          `json:"canvas_edit,omitempty"`
	CanvasUpload       *canvasAgentUpload           `json:"canvas_upload,omitempty"`
	CanvasProject      *canvasAgentProjectChange    `json:"canvas_project,omitempty"`
	AccountUsage       *canvasAgentUsage            `json:"account_usage,omitempty"`
	CanvasVersions     *canvasAgentVersionPage      `json:"canvas_versions,omitempty"`
	CanvasChanges      *canvasAgentChangePage       `json:"canvas_changes,omitempty"`
	CanvasComments     *canvasAgentCommentPage      `json:"canvas_comments,omitempty"`
	CanvasComment      *canvasAgentComment          `json:"canvas_comment,omitempty"`
	CanvasManage       *canvasManageResult          `json:"canvas_manage,omitempty"`
	CanvasShare        any                          `json:"canvas_share,omitempty"`
	NodeQuote          *canvasNodeQuote             `json:"node_quote,omitempty"`
	NodeRun            *canvasNodeRun               `json:"node_run,omitempty"`
	CanvasTool         *canvasToolResult            `json:"canvas_tool,omitempty"`
	PaidMedia          json.RawMessage              `json:"paid_media,omitempty"`
	SkillAnalysis      *canvasSkillAnalysis         `json:"skill_analysis,omitempty"`
	Duplicate          *bool                        `json:"duplicate,omitempty"`
	AuthorizationURL   string                       `json:"authorization_url,omitempty"`
	AuthorizationID    string                       `json:"authorization_id,omitempty"`
	UserCode           string                       `json:"user_code,omitempty"`
	Source             string                       `json:"source,omitempty"`
	Path               string                       `json:"path,omitempty"`
	Bytes              int64                        `json:"bytes,omitempty"`
	DurationMS         int                          `json:"duration_ms,omitempty"`
	ShotCount          int                          `json:"shot_count,omitempty"`
	RequestID          string                       `json:"request_id,omitempty"`
	EpisodeRun         *productionRun               `json:"episode_run,omitempty"`
	EpisodeRuns        *productionRunList           `json:"episode_runs,omitempty"`
	EpisodeQuote       *productionRunQuote          `json:"episode_quote,omitempty"`
	EpisodePlan        *productionplan.Summary      `json:"episode_plan,omitempty"`
	EpisodePreflight   *planPreflight               `json:"episode_preflight,omitempty"`
	EpisodeEdit        *productionRunEdit           `json:"episode_edit,omitempty"`
	EpisodeReview      *productionReview            `json:"episode_review,omitempty"`
	EpisodeRender      *productionRender            `json:"episode_render,omitempty"`
	EpisodeEvents      *productionEventPage         `json:"episode_events,omitempty"`
	EpisodeAudit       *episodeqa.Report            `json:"episode_audit,omitempty"`
	Library            *libraryPage                 `json:"library,omitempty"`
	LibraryAsset       *libraryAsset                `json:"library_asset,omitempty"`
	AssetLibrary       json.RawMessage              `json:"asset_library,omitempty"`
	Workflow           json.RawMessage              `json:"workflow,omitempty"`
	WorkflowApply      *workflowApplyResult         `json:"workflow_apply,omitempty"`
	CapabilityCatalog  *capabilityCatalogPage       `json:"capability_catalog,omitempty"`
	Capability         *capabilityCatalogDetail     `json:"capability,omitempty"`
	MediaCapabilities  *productionMediaCapabilities `json:"media_capabilities,omitempty"`
	Models             *[]capability                `json:"models,omitempty"`
	Version            string                       `json:"version,omitempty"`
	Help               string                       `json:"help,omitempty"`
	Installation       *install.Result              `json:"installation,omitempty"`
	Error              *failure                     `json:"error,omitempty"`
}

func render(stdout, stderr io.Writer, result output, jsonMode bool, secrets ...string) error {
	if jsonMode {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		// Scrub string values before serialization so even punctuation in a key
		// cannot corrupt the JSON or leak through JSON escaping.
		for _, key := range secrets {
			quoted, _ := json.Marshal(key)
			if key != "" && bytes.Contains(data, quoted[1:len(quoted)-1]) {
				var value map[string]any
				decoder := json.NewDecoder(bytes.NewReader(data))
				decoder.UseNumber()
				if err := decoder.Decode(&value); err != nil {
					return err
				}
				for _, secret := range secrets {
					if secret != "" {
						redactValues(value, secret)
					}
				}
				return json.NewEncoder(stdout).Encode(value)
			}
		}
		_, err = fmt.Fprintln(stdout, string(data))
		return err
	}
	var lines []string
	dest := stdout
	if result.Error != nil {
		dest = stderr
		lines = append(lines, result.Error.Code+": "+result.Error.Message)
	}
	if result.Help != "" {
		lines = append(lines, strings.Split(result.Help, "\n")...)
	}
	if result.Version != "" {
		lines = append(lines, result.Version)
	}
	if installed := result.Installation; installed != nil {
		lines = append(lines, "Installed the IFYTV CLI at "+installed.Executable)
		for _, dir := range installed.Skills {
			lines = append(lines, "Installed the IFYTV Skill at "+dir)
		}
		for _, file := range installed.Backups {
			lines = append(lines, "Saved the previous file at "+file)
		}
		if installed.Portable {
			lines = append(lines, "To use ifytv by name, add "+filepath.Dir(installed.Executable)+" to your terminal's PATH.")
		}
		lines = append(lines, "Open a new terminal and run ifytv --version. Restart your Agent and start a new chat to use the Skill.")
		if runtime.GOOS == "windows" && !installed.Portable {
			lines = append(lines, "If a system-wide copy takes precedence, Get-Command ifytv -All shows the order. You can run the executable above directly.")
		}
	}
	if result.Models != nil {
		for _, m := range *result.Models {
			lines = append(lines, m.ID+"  "+m.DisplayName)
		}
	}
	if catalog := result.CanvasModelCatalog; catalog != nil {
		lines = append(lines, "Published canvas models. Use ifytv capabilities search with a device approval to check execution access.")
		for _, channel := range catalog.Channels {
			lines = append(lines, fmt.Sprintf("%s (%d models)", channel.Capability, len(channel.Models)))
			for _, model := range channel.Models {
				lines = append(lines, "  "+strings.TrimSpace(model.Model+"  "+model.DisplayName))
			}
		}
	}
	if caps := result.MediaCapabilities; caps != nil {
		for _, model := range caps.ImageModels {
			lines = append(lines, "Image model "+model)
		}
		for _, voice := range caps.Voices {
			lines = append(lines, "Voice "+voice.ID+"  "+voice.Name)
		}
		lines = append(lines, fmt.Sprintf("Episode publishing %t", caps.PublishEpisode))
	}
	if snapshot := result.Canvas; snapshot != nil {
		lines = append(lines, fmt.Sprintf("Canvas %s, revision %d, %d nodes. Use --json for the full snapshot.", snapshot.Title, snapshot.Revision, len(snapshot.Nodes)))
	}
	if plan := result.EpisodePlan; plan != nil {
		lines = append(lines, fmt.Sprintf("Episode plan %s v%d: %d shots and %d steps", plan.EpisodeID, plan.PlanVersion, plan.ShotCount, plan.StepCount))
	} else if draft := result.Storyboard; draft != nil {
		if result.CanvasEdit != nil {
			lines = append(lines, fmt.Sprintf("Storyboard saved at revision %d. No generation requested.", result.CanvasEdit.Revision))
		} else if result.Status == "ready" {
			lines = append(lines, fmt.Sprintf("Checked permissions for %d draft operations. Nothing written.", draft.OperationCount))
		}
	} else if result.Status == "ready" {
		lines = append(lines, "Episode export tools are ready.")
	}
	if result.EpisodePreflight != nil {
		for _, issue := range result.EpisodePreflight.Errors {
			lines = append(lines, issue.Path+": "+issue.Code)
		}
	}
	if result.EpisodeReview != nil {
		lines = append(lines, "Episode review "+result.EpisodeReview.CheckID+" "+result.EpisodeReview.Status)
	}
	if result.EpisodeRender != nil {
		lines = append(lines, "Episode render "+result.EpisodeRender.RenderID+" "+result.EpisodeRender.Status)
	}
	if result.EpisodeEvents != nil {
		for _, event := range result.EpisodeEvents.Events {
			lines = append(lines, fmt.Sprintf("%d %s %s", event.Seq, event.Type, event.StepID))
		}
		if *result.EpisodeEvents.SnapshotRequired {
			lines = append(lines, "Read the complete episode status before polling again.")
		}
	}
	if result.EpisodeAudit != nil {
		lines = append(lines, "Episode audit "+result.EpisodeAudit.Status+" (see --json for line results)")
	}
	if result.Library != nil {
		for _, entry := range result.Library.Items {
			lines = append(lines, fmt.Sprintf("%s v%d  %s", entry.EntityID, entry.Version, entry.Name))
		}
	}
	if result.LibraryAsset != nil {
		entry := result.LibraryAsset
		lines = append(lines, fmt.Sprintf("%s v%d  %s", entry.EntityID, entry.Version, entry.Name))
	}
	if len(result.AssetLibrary) != 0 || len(result.Workflow) != 0 {
		lines = append(lines, "Site reply saved in --json output.")
	}
	if apply := result.WorkflowApply; apply != nil {
		lines = append(lines, fmt.Sprintf("Workflow %s placed %d cards in %d stages at revision %d", apply.WorkflowID, len(apply.NodeIDs), len(apply.Stages), apply.Revision))
	}
	if result.CapabilityCatalog != nil {
		for _, capability := range result.CapabilityCatalog.Items {
			lines = append(lines, capability.Kind+" "+capability.ID+"  "+capability.Title)
		}
		if reason := safeCode(result.CapabilityCatalog.Diagnostics["image"]); reason != "" {
			lines = append(lines, "Image catalog diagnostic: "+reason)
		}
	}
	if result.Capability != nil {
		lines = append(lines, result.Capability.Kind+" "+result.Capability.ID+" (see --json for schemas)")
	}
	if result.EpisodeRun != nil {
		lines = append(lines, "Episode run "+result.EpisodeRun.RunID+" "+result.EpisodeRun.Status)
	}
	if result.EpisodeRuns != nil {
		if result.EpisodeRuns.LookupState != "" {
			lines = append(lines, "Episode request "+result.EpisodeRuns.LookupState)
		}
		for _, run := range result.EpisodeRuns.Items {
			lines = append(lines, run.RunID+" "+run.Status)
		}
	}
	if result.EpisodeQuote != nil {
		quote := result.EpisodeQuote
		lines = append(lines, "Episode quote "+quote.QuoteID+" expires at "+quote.ExpiresAt)
		if quote.MaxTotalUnits != nil {
			lines = append(lines, fmt.Sprintf("Maximum: %d %s (site units)", *quote.MaxTotalUnits, quote.Currency))
		} else {
			lines = append(lines, "The site did not confirm a total upper bound.")
		}
	}
	if result.RequestID != "" && result.Storyboard != nil {
		lines = append(lines, "Storyboard request ID "+result.RequestID)
	} else if result.RequestID != "" {
		lines = append(lines, "Episode request ID "+result.RequestID)
	}
	if result.Workspaces != nil {
		for _, workspace := range *result.Workspaces {
			label := workspace.ID + "  " + workspace.Name
			if workspace.ID == result.DefaultWorkspaceID {
				label += " (default)"
			}
			lines = append(lines, label)
		}
	}
	if result.TaskID != "" {
		lines = append(lines, strings.TrimSpace(result.TaskID+" "+result.Status))
	}
	if result.CanvasShare != nil {
		data, _ := json.Marshal(result.CanvasShare)
		lines = append(lines, string(data))
	}
	if result.Path != "" {
		lines = append(lines, result.Path)
	}
	if result.ProjectURL != "" {
		lines = append(lines, result.ProjectURL)
	}
	if result.AuthorizationURL != "" {
		if result.UserCode != "" {
			lines = append(lines, "Open "+result.AuthorizationURL+" and confirm code "+result.UserCode+".",
				"Run ifytv auth wait --authorization-id "+result.AuthorizationID+" to finish this sign-in.")
		} else {
			lines = append(lines, "Authorize this project at "+result.AuthorizationURL)
		}
	} else if result.Status == "authenticated" {
		if result.Source == "environment" {
			lines = append(lines, "Authenticated using IFYTV_API_KEY.")
		} else {
			lines = append(lines, "Authenticated on this device.")
		}
	} else if result.Status == "signed_out" {
		lines = append(lines, "Signed out.")
	} else if result.Status == "cancellation_pending" {
		lines = append(lines, "Device sign-in cancellation is pending. Run ifytv auth logout to finish.")
	}
	for _, line := range lines {
		for _, key := range secrets {
			if key != "" {
				line = strings.ReplaceAll(line, key, "[redacted]")
			}
		}
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, line)
		if _, err := fmt.Fprintln(dest, line); err != nil {
			return err
		}
	}
	return nil
}

func redactValues(v any, key string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, key, "[redacted]")
	case map[string]any:
		for k, v := range x {
			x[k] = redactValues(v, key)
		}
	case []any:
		for i, v := range x {
			x[i] = redactValues(v, key)
		}
	}
	return v
}
