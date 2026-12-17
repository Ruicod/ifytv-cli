package ifytvcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Ruicod/ifytv-cli/internal/episode"
	"github.com/Ruicod/ifytv-cli/internal/episodeqa"
	"github.com/Ruicod/ifytv-cli/internal/install"
)

const help = `ifytv install [--agent auto|codex|claude-code|cursor|gemini-cli|github-copilot|opencode|windsurf|kiro-cli|openclaw|both] [--json]
ifytv models [--json]
ifytv canvas models [--json]
ifytv capabilities search [--kind model|node|template|voice] [--query TEXT] [--accepts TYPE] [--produces TYPE] [--purpose upscale] [--cursor CURSOR] [--limit N] --authorization-id ID [--json]
ifytv capabilities get --kind model|node|template|voice --id ID --authorization-id ID [--json]
ifytv auth login [--json]
ifytv auth wait [--authorization-id ID] [--timeout DURATION] [--json]
ifytv auth status [--json]
ifytv auth logout [--json]
ifytv canvas workspaces [--json]
ifytv canvas create --run NAME [--workspace personal|TEAM_UUID] [--json]
ifytv canvas inspect --project UUID|URL --authorization-id ID [--out FILE] [--json]
ifytv canvas fetch --project UUID|URL --asset UUID --out FILE --authorization-id ID [--json]
ifytv canvas list [--workspace TEAM_UUID] [--query TEXT] [--cursor CURSOR] --authorization-id ID [--json]
ifytv canvas access --project UUID|URL --authorization-id ID [--json]
ifytv canvas storyboard --project UUID|URL --revision N --spec FILE --authorization-id ID [--apply --request-id UUID] [--json]
ifytv canvas edit --project UUID|URL --revision N --spec FILE --request-id UUID --authorization-id ID [--json]
ifytv canvas edit-status --project UUID|URL --request-id UUID --authorization-id ID [--json]
ifytv canvas upload --project UUID|URL --file FILE --authorization-id ID [--json]
ifytv canvas quote --project UUID|URL --node ID --revision N --model ID --spec FILE --authorization-id ID [--json]
ifytv canvas generate --project UUID|URL --node ID --revision N --model ID --spec FILE --quote-id UUID --currency CODE --budget-units N --request-id UUID --authorization-id ID [--json]
ifytv canvas run-status --project UUID|URL --node ID (--run-id UUID | --request-id UUID) --authorization-id ID [--json]
ifytv canvas analyze --project UUID|URL --node SKILL_CARD_ID --revision N --request-id UUID --authorization-id ID [--json]
ifytv canvas rename --project UUID|URL --revision N --title TEXT --authorization-id ID [--json]
ifytv canvas trash --project UUID|URL --revision N --authorization-id ID [--json]
ifytv canvas versions --project UUID|URL --authorization-id ID [--json]
ifytv canvas changes --project UUID|URL [--after-revision N] [--limit N] --authorization-id ID [--json]
ifytv canvas restore --project UUID|URL --version-id UUID --revision N --authorization-id ID [--json]
ifytv canvas comments --project UUID|URL --authorization-id ID [--json]
ifytv canvas comment --project UUID|URL --spec FILE --request-id UUID --authorization-id ID [--json]
ifytv canvas comment-resolve --project UUID|URL --comment-id UUID --resolved true|false --authorization-id ID [--json]
ifytv canvas tool NAME (--in FILE | --project UUID|URL --node ID --authorization-id ID) --out PATH [--attach new|replace] [--json]   (see ifytv canvas tool --help)
ifytv canvas comment-delete --project UUID|URL --comment-id UUID --authorization-id ID [--json]
ifytv canvas copy --project UUID|URL [--workspace UUID] [--title TEXT] --request-id UUID --authorization-id ID [--json]
ifytv canvas transfer --project UUID|URL --workspace UUID --revision N --authorization-id ID [--json]
ifytv canvas pin --project UUID|URL --pinned true|false --authorization-id ID [--json]
ifytv canvas move --project UUID|URL --revision N (--folder-id UUID | --root) --authorization-id ID [--json]
ifytv canvas folders --workspace UUID --authorization-id ID [--json]
ifytv canvas folder-create --workspace UUID --name TEXT --request-id UUID --authorization-id ID [--json]
ifytv canvas folder-rename --folder-id UUID --name TEXT --authorization-id ID [--json]
ifytv canvas folder-delete --folder-id UUID --authorization-id ID [--json]
ifytv canvas cover --project UUID|URL --revision N (--node ID [--item-id ID] | --automatic) --request-id UUID --authorization-id ID [--json]
ifytv canvas template --project UUID|URL --revision N --template true|false --request-id UUID --authorization-id ID [--json]
ifytv canvas trash-list [--workspace UUID] --authorization-id ID [--json]
ifytv canvas restore-trash --project UUID|URL --revision N --authorization-id ID [--json]
ifytv canvas version --project UUID|URL --version-id UUID --authorization-id ID [--json]
ifytv canvas version-create --project UUID|URL [--name TEXT] --request-id UUID --authorization-id ID [--json]
ifytv canvas history --project UUID|URL [--limit N] --authorization-id ID [--json]
ifytv account usage --authorization-id ID [--json]
ifytv canvas members --project UUID|URL --authorization-id ID [--json]
ifytv canvas member-add --project UUID|URL --user-id N --role editor|viewer --authorization-id ID [--json]
ifytv canvas member-remove --project UUID|URL --user-id N --authorization-id ID [--json]
ifytv canvas visibility --project UUID|URL --visibility public|private --authorization-id ID [--json]
ifytv canvas shares --project UUID|URL --authorization-id ID [--json]
ifytv canvas share-create --project UUID|URL --allow-copy true|false --expires-days 0|7|30 --authorization-id ID [--json]
ifytv canvas share-update --project UUID|URL --share-id UUID [--allow-copy true|false] [--expires-days 0|7|30] --authorization-id ID [--json]
ifytv canvas share-revoke --project UUID|URL --share-id UUID --authorization-id ID [--json]
ifytv canvas share-copy --token TOKEN|LINK --request-id UUID [--workspace personal|TEAM_UUID] [--title TEXT] --authorization-id ID [--json]
ifytv canvas purge --project UUID|URL --revision N --confirm-title TITLE --authorization-id ID [--json]
ifytv canvas douyin-publish --project UUID|URL --asset UUID --title TEXT --request-id UUID [--desc TEXT] [--visibility 0|1|2] [--allow-download true|false] --authorization-id ID [--json]
ifytv canvas douyin-status --project UUID|URL (--publish-id N | --request-id UUID) --authorization-id ID [--json]
ifytv video create --spec FILE --run NAME [--project UUID|URL|auto] [--workspace personal|TEAM_UUID] [--no-canvas] [--json]
ifytv video create --spec FILE --run NAME --project UUID|URL --revision N [--node ID] --authorization-id ID [--json]
ifytv video status (--run NAME | --task UUID) [--json]
ifytv video wait (--run NAME | --task UUID) [--interval 4s] [--timeout DURATION] [--json]
ifytv video download (--run NAME | --task UUID) --out FILE [--json]
ifytv canvas import --project UUID|URL (--run NAME | --task UUID) [--json]
ifytv media capabilities --authorization-id ID [--json]
ifytv media generate --project UUID|URL --spec FILE --run NAME --out FILE --authorization-id ID [--timeout DURATION] [--json]
ifytv media fetch --project UUID|URL --kind image|speech --task UUID --out FILE --authorization-id ID [--timeout DURATION] [--json]
ifytv episode check [--json]
ifytv episode export --spec FILE --out FILE [--json]
ifytv episode audit --spec FILE [--json]
ifytv episode validate --spec FILE [--project UUID|URL --authorization-id ID] [--json]
ifytv episode revise --project UUID|URL --run-id UUID --revision N --plan-hash SHA256 --spec FILE --request-id UUID --authorization-id ID [--json]
ifytv episode review --project UUID|URL --run-id UUID (--check-id UUID | --spec FILE --request-id UUID) --authorization-id ID [--json]
ifytv episode events --project UUID|URL --run-id UUID [--after-seq N] [--limit N] --authorization-id ID [--json]
ifytv episode render-status --project UUID|URL --run-id UUID --render-id UUID --authorization-id ID [--json]
ifytv episode plan --project UUID|URL --revision N --spec FILE --request-id UUID [--replay] --authorization-id ID [--json]
ifytv episode status --project UUID|URL [--run-id UUID | --episode-id UUID | --request-id UUID --operation plan|resume|render|publish] [--cursor CURSOR] [--canvas-native] --authorization-id ID [--json]
ifytv episode quote --project UUID|URL --run-id UUID --plan-hash SHA256 [--step-id ID] [--canvas-native] --authorization-id ID [--json]
ifytv episode resume --project UUID|URL --run-id UUID --revision N --plan-hash SHA256 --request-id UUID [--quote-id UUID] [--currency CODE --budget-units N] [--step-id ID] [--canvas-native] [--replay] --authorization-id ID [--json]
ifytv media publish --project UUID|URL --run NAME --file MP4 --authorization-id ID [--json]
ifytv library list --project UUID|URL [--kind character|location|prop] [--query TEXT] [--cursor CURSOR] --authorization-id ID [--json]
ifytv library save --project UUID|URL --spec FILE --request-id UUID --authorization-id ID [--json]
ifytv library attach --project UUID|URL --entity ID --version N --request-id UUID --authorization-id ID [--json]
ifytv dh avatars [--mine] --authorization-id ID [--json]
ifytv dh avatar-create --name TEXT --image FILE [--voice ID] --authorization-id ID [--json]
ifytv dh audio --file FILE --authorization-id ID [--json]
ifytv dh estimate --spec FILE --authorization-id ID [--json]
ifytv dh create --spec FILE --quote-id ID --currency CODE --budget-units N --request-id UUID --authorization-id ID [--json]
ifytv dh status [--task UUID] --authorization-id ID [--json]
ifytv dh cancel --task UUID --authorization-id ID [--json]
ifytv dh download --task UUID --out FILE --authorization-id ID [--json]
ifytv dh attach --task UUID --project UUID|URL --revision N [--node ID] --request-id UUID --authorization-id ID [--json]
ifytv inspiration tags --authorization-id ID [--json]
ifytv inspiration videos [--id N] [--query TEXT] [--ad TYPE] [--duration short|medium|long] [--sort KEY] [--tag N] [--offset N] --authorization-id ID [--json]
ifytv inspiration swap-estimate --spec FILE --authorization-id ID [--json]
ifytv inspiration swap --spec FILE --quote-id ID --currency CODE --budget-units N --request-id UUID --authorization-id ID [--json]
ifytv inspiration swap-status [--task UUID] --authorization-id ID [--json]
ifytv inspiration download --task UUID --out FILE --authorization-id ID [--json]
ifytv inspiration attach --task UUID --project UUID|URL --revision N [--node ID] --request-id UUID --authorization-id ID [--json]
ifytv inspiration remix --id N --project UUID|URL --revision N --request-id UUID --authorization-id ID [--json]
ifytv assets list [--scope mine|shared|team] [--workspace TEAM_UUID] [--offset N] [--limit N] --authorization-id ID [--json]
ifytv assets upload --file FILE [--title TEXT] [--tag TAG]... [--folder UUID] --authorization-id ID [--json]
ifytv assets update --asset UUID [--title TEXT] [--tags A,B] [--folder UUID|root] [--visibility private|public] --authorization-id ID [--json]
ifytv assets delete|copy --asset UUID --authorization-id ID [--json]
ifytv assets download --asset UUID --out FILE --authorization-id ID [--json]
ifytv assets folders --authorization-id ID [--json]
ifytv assets folder-create --name TEXT [--parent UUID] --authorization-id ID [--json]
ifytv assets folder-update --folder UUID [--name TEXT] [--parent UUID|root] --authorization-id ID [--json]
ifytv assets folder-delete --folder UUID --authorization-id ID [--json]
ifytv assets insert --project UUID|URL --asset UUID --node ID --revision N --request-id UUID --authorization-id ID [--json]
ifytv assets save --project UUID|URL --asset UUID [--title TEXT] [--tag TAG]... [--folder UUID] --authorization-id ID [--json]
ifytv workflow list [--scope mine|shared|public] [--query TEXT] [--limit N] --authorization-id ID [--json]
ifytv workflow get|delete|fork|publish|unpublish --workflow ID --authorization-id ID [--json]
ifytv workflow create --spec FILE --authorization-id ID [--json]
ifytv workflow update|versions --workflow ID --spec FILE --authorization-id ID [--json]
ifytv workflow favorite --workflow ID [--favorite true|false] --authorization-id ID [--json]
ifytv workflow share --workflow ID [--email ADDRESS]... [--remove SHARE_UUID] --authorization-id ID [--json]
ifytv workflow asset --asset asset_UUID --out FILE --authorization-id ID [--json]
ifytv workflow apply --workflow ID --project UUID|URL --revision N --request-id UUID [--x N --y N] --authorization-id ID [--json]
ifytv mcp
ifytv mcp --storyboard --project UUID|URL --authorization-id ID
ifytv --version

Install copies this executable and its Agent Skill for the current user.
The default installs the Skill for Codex, Claude Code and other detected Agents.
IFYTV_INSTALL_HOME selects a portable installation without changing PATH.
Sign in with ifytv auth login, open the printed link, then run ifytv auth wait.
Canvas storyboard checks draft permissions by default. Use --apply to add cards without generation.
MCP storyboard only pushes new drafts to the specified project. It cannot change existing cards.
IFYTV_API_KEY overrides the saved login.
The default site is ` + defaultSite + `. IFYTV_BASE_URL selects another site.
Use --authorization-id ID on video, canvas and media commands to require one specific device approval.
New runs use My Canvases in the signed-in account's personal cloud by default.
Use --project URL or UUID to reuse a cloud canvas. Use --workspace TEAM_UUID
to create in a particular team, or --no-canvas for a video task without a canvas.
Inspect an existing project to read its current cards, links and generation states.
Canvas access reports what this device may edit, attach and generate in one project.
Canvas edit applies one atomic batch of card, group, link and asset operations.
Canvas quote and generate run one model on one existing card under an approved budget.
Canvas trash moves a canvas to the trash, where the owner can restore it on the web.
Canvas restore replaces the canvas with a saved version at the revision you have read.
Canvas changes lists what collaborators changed after a revision you already read.
Use --revision from inspect to continue the same canvas. Specify --node to continue an existing card.
The canvas shows the references and prompt before generation.
The same video card shows progress and plays the result. Repeat create with the same
run name and inputs to resume. IFYTV_STATE_DIR overrides the private run directory.
Episode export uses local FFmpeg and ffprobe. Media commands require site support.
Assets and workflow commands need the asset library and workflows options on the device approval.
Workflow apply places the cards and links on a canvas and returns the order to generate them.`

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var runNamePattern = regexp.MustCompile(`^[\pL\pN_-][\pL\pN\pM ._-]{0,127}$`)

func validUUID(id string) bool {
	return id != "00000000-0000-0000-0000-000000000000" && uuidPattern.MatchString(id)
}

type options struct {
	command, spec, run, task, project, out, file string
	asset, node                                  string
	revision                                     uint64
	authorizationID, agent, workspace, kind      string
	autoProject, noCanvas                        bool
	interval, timeout                            time.Duration
	production                                   productionRunOptions
	catalog                                      capabilityCatalogOptions
	library                                      libraryOptions
	reviewID, renderID                           string
	agentCanvas                                  canvasAgentOptions
	tool                                         canvasToolOptions
	manage                                       canvasManageOptions
	paid                                         paidOptions
	share                                        canvasShareOptions
	lib                                          libraryCLIOptions
}

func projectTarget(value string) (string, *failure) {
	if validUUID(value) {
		return strings.ToLower(value), nil
	}
	invalid := fail("invalid_project", "Supply a project UUID or a cloud canvas URL from this site.")
	u, err := url.Parse(value)
	if err != nil || !webURL(u) || u.RawPath != "" {
		return "", invalid
	}
	c, problem := newClient(os.Getenv("IFYTV_BASE_URL"), "", false)
	if problem != nil {
		return "", problem
	}
	if origin(u) != origin(c.base) {
		return "", fail("project_site_mismatch", "The canvas link belongs to another site. Select the matching IFYTV_BASE_URL and account.")
	}
	id, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), c.base.Path+"/canvas/cloud/")
	if !ok || !validUUID(id) {
		return "", invalid
	}
	return strings.ToLower(id), nil
}

func parseArgs(args []string) (options, *failure) {
	var o options
	if len(args) == 0 {
		o.command = "help"
		return o, nil
	}
	o.command = args[0]
	args = args[1:]
	switch o.command {
	case "video", "canvas", "auth", "media", "episode", "capabilities", "library", "account", "dh", "inspiration", "assets", "workflow":
		if len(args) > 0 {
			o.command += " " + args[0]
			args = args[1:]
		}
	}
	if o.command == "canvas tool" {
		return parseCanvasTool(args)
	}
	if isPaidMediaCommand(o.command) {
		return parsePaidMediaArgs(o, args)
	}
	if isLibraryCLICommand(o.command) {
		return parseLibraryCLIArgs(o, args)
	}
	f := flag.NewFlagSet("ifytv", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	projectRequested := false
	canvasRead := o.command == "canvas inspect" || o.command == "canvas fetch"
	productionRun := isProductionRunCommand(o.command)
	projectExtension, capabilityCommand := isProjectExtension(o.command), isCapabilityCommand(o.command)
	canvasAgent := isCanvasAgentCommand(o.command)
	canvasShare := isCanvasShareCommand(o.command)
	if canvasRead || productionRun || projectExtension || (canvasAgent && o.command != "canvas list" && o.command != "account usage") || (canvasShare && o.command != "canvas share-copy") || o.command == "video create" || o.command == "canvas import" || o.command == "media generate" || o.command == "media fetch" || o.command == "media publish" {
		f.Func("project", "", func(value string) error {
			if projectRequested && value != o.project {
				return errors.New("conflicting projects")
			}
			o.project, projectRequested = value, true
			return nil
		})
	}
	switch o.command {
	case "auth wait", "video create", "video status", "video wait", "video download", "canvas import", "canvas create", "canvas workspaces", "canvas inspect", "canvas fetch", "media capabilities", "media generate", "media fetch", "media publish",
		"episode plan", "episode status", "episode quote", "episode resume", "episode validate", "episode revise", "episode review", "episode events", "episode render-status",
		"capabilities search", "capabilities get", "library list", "library save", "library attach",
		"canvas list", "canvas access", "canvas storyboard", "canvas edit", "canvas edit-status", "canvas upload", "canvas quote", "canvas generate", "canvas run-status", "canvas rename", "canvas trash", "account usage", "canvas versions", "canvas restore", "canvas comments", "canvas comment", "canvas comment-resolve", "canvas changes",
		"canvas visibility", "canvas members", "canvas member-add", "canvas member-remove", "canvas shares", "canvas share-create", "canvas share-update", "canvas share-revoke", "canvas share-copy", "canvas purge", "canvas douyin-publish", "canvas douyin-status", "canvas analyze":
		f.Func("authorization-id", "", func(id string) error {
			if !validRunScope(id) || (o.authorizationID != "" && o.authorizationID != id) {
				return errors.New("invalid authorization ID")
			}
			o.authorizationID = id
			return nil
		})
	}
	if o.command == "video create" || o.command == "canvas create" || o.command == "canvas list" {
		f.Func("workspace", "", func(id string) error {
			if (id != personalWorkspaceKind && !validUUID(id)) || (o.workspace != "" && !strings.EqualFold(id, o.workspace)) {
				return errors.New("invalid workspace")
			}
			o.workspace = strings.ToLower(id)
			return nil
		})
	}
	switch o.command {
	case "--help", "-h", "help", "video --help", "canvas --help", "auth --help", "video -h", "canvas -h", "auth -h", "media --help", "media -h", "episode --help", "episode -h",
		"capabilities --help", "capabilities -h", "library --help", "library -h":
		o.command = "help"
	case "--version", "models", "canvas models", "auth login", "auth status", "auth logout", "canvas workspaces", "media capabilities", "episode check":
	case "canvas access", "account usage":
	case "canvas storyboard":
		addCanvasAgentFlags(f, &o)
	case "canvas rename", "canvas trash", "canvas versions", "canvas restore", "canvas comments", "canvas comment", "canvas comment-resolve", "canvas changes", "canvas list", "canvas edit", "canvas edit-status", "canvas upload", "canvas quote", "canvas generate", "canvas run-status", "canvas analyze":
		addCanvasAgentFlags(f, &o)
	case "canvas visibility", "canvas members", "canvas member-add", "canvas member-remove", "canvas shares", "canvas share-create", "canvas share-update", "canvas share-revoke", "canvas share-copy", "canvas purge", "canvas douyin-publish", "canvas douyin-status":
		addCanvasShareFlags(f, &o)
	case "canvas inspect", "canvas fetch":
		f.StringVar(&o.out, "out", "", "")
		if o.command == "canvas fetch" {
			f.StringVar(&o.asset, "asset", "", "")
		}
	case "episode export":
		f.StringVar(&o.spec, "spec", "", "")
		f.StringVar(&o.out, "out", "", "")
	case "episode audit":
		f.StringVar(&o.spec, "spec", "", "")
	case "episode plan", "episode status", "episode quote", "episode resume":
		addProductionRunFlags(f, &o)
	case "episode validate", "episode revise", "episode review", "episode events", "episode render-status", "capabilities search", "capabilities get", "library list", "library save", "library attach":
		addProductionExtensionFlags(f, &o)
	case "media generate", "media fetch":
		if o.command == "media generate" {
			f.StringVar(&o.spec, "spec", "", "")
			f.StringVar(&o.run, "run", "", "")
		} else {
			f.StringVar(&o.task, "task", "", "")
			f.StringVar(&o.kind, "kind", "", "")
		}
		f.StringVar(&o.out, "out", "", "")
		f.DurationVar(&o.interval, "interval", 3*time.Second, "")
		f.DurationVar(&o.timeout, "timeout", 20*time.Minute, "")
	case "media publish":
		f.StringVar(&o.run, "run", "", "")
		f.StringVar(&o.file, "file", "", "")
	case "install":
		f.StringVar(&o.agent, "agent", "auto", "")
	case "auth wait":
		f.DurationVar(&o.timeout, "timeout", 0, "")
	case "canvas create":
		o.autoProject = true
		f.StringVar(&o.run, "run", "", "")
	case "video create":
		f.StringVar(&o.spec, "spec", "", "")
		f.StringVar(&o.run, "run", "", "")
		f.BoolVar(&o.noCanvas, "no-canvas", false, "")
		f.Func("node", "", func(value string) error {
			if !nodePattern.MatchString(value) || (o.node != "" && o.node != value) {
				return errors.New("invalid node ID")
			}
			o.node = value
			return nil
		})
		addRevisionFlag(f, &o)
	case "video status", "video wait", "video download", "canvas import":
		f.StringVar(&o.run, "run", "", "")
		f.StringVar(&o.task, "task", "", "")
		switch o.command {
		case "video wait":
			f.DurationVar(&o.interval, "interval", 4*time.Second, "")
			f.DurationVar(&o.timeout, "timeout", 0, "")
		case "video download":
			f.StringVar(&o.out, "out", "", "")
		}
	default:
		if !isCanvasManageCommand(o.command) {
			return o, fail("usage", "Unknown command. See ifytv --help.")
		}
		addCanvasManageFlags(f, &o)
	}
	if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
		o.command = "help"
		return o, nil
	} else if err != nil || f.NArg() != 0 {
		return o, fail("usage", "Invalid command arguments. See ifytv --help.")
	}
	if o.run != "" && (!runNamePattern.MatchString(o.run) || strings.TrimSpace(o.run) != o.run) {
		return o, fail("invalid_run", "Use a run name of up to 128 letters, numbers, spaces, dots, dashes or underscores.")
	}
	if (canvasRead || productionRun || capabilityCommand || canvasAgent || canvasShare || (projectExtension && o.command != "episode validate") ||
		strings.HasPrefix(o.command, "media ")) && o.authorizationID == "" {
		return o, fail("usage", "Supply --authorization-id ID from this browser approval.")
	}
	switch o.command {
	case "canvas list", "canvas access", "canvas storyboard", "canvas edit", "canvas edit-status", "canvas upload", "canvas quote", "canvas generate", "canvas run-status", "canvas rename", "canvas trash", "account usage", "canvas versions", "canvas restore", "canvas comments", "canvas comment", "canvas comment-resolve", "canvas changes", "canvas analyze":
		if problem := validateCanvasAgentOptions(&o); problem != nil {
			return o, problem
		}
	case "canvas visibility", "canvas members", "canvas member-add", "canvas member-remove", "canvas shares", "canvas share-create", "canvas share-update", "canvas share-revoke", "canvas share-copy", "canvas purge", "canvas douyin-publish", "canvas douyin-status":
		if problem := validateCanvasShareOptions(&o); problem != nil {
			return o, problem
		}
	case "canvas inspect", "canvas fetch":
		var problem *failure
		if o.project, problem = projectTarget(o.project); problem != nil {
			return o, problem
		}
		if o.command == "canvas fetch" && (!validUUID(o.asset) || o.out == "") {
			return o, fail("usage", "Canvas fetch requires --asset UUID and --out FILE.")
		}
		o.asset = strings.ToLower(o.asset)
	case "episode export":
		if o.spec == "" || o.out == "" {
			return o, fail("usage", "Episode export requires --spec FILE and --out FILE.")
		}
	case "episode audit":
		if o.spec == "" {
			return o, fail("usage", "Episode audit requires --spec FILE.")
		}
	case "episode plan", "episode status", "episode quote", "episode resume":
		if problem := validateProductionRunOptions(&o); problem != nil {
			return o, problem
		}
	case "episode validate", "episode revise", "episode review", "episode events", "episode render-status", "capabilities search", "capabilities get", "library list", "library save", "library attach":
		if problem := validateProductionExtensionOptions(&o); problem != nil {
			return o, problem
		}
	case "media generate", "media publish", "media fetch":
		var problem *failure
		if o.project, problem = projectTarget(o.project); problem != nil {
			return o, problem
		}
		switch o.command {
		case "media generate":
			if o.run == "" || o.spec == "" || o.out == "" || o.interval <= 0 || o.timeout <= 0 {
				return o, fail("usage", "Media generate requires --run NAME, --spec FILE, --out FILE, and positive poll interval and timeout.")
			}
		case "media publish":
			if o.run == "" || o.file == "" {
				return o, fail("usage", "Media publish requires --run NAME and --file MP4.")
			}
		case "media fetch":
			if !validUUID(o.task) || (o.kind != "image" && o.kind != "speech") || o.out == "" || o.interval <= 0 || o.timeout <= 0 {
				return o, fail("usage", "Media fetch requires --task UUID, --kind image or speech, --out FILE, and positive poll interval and timeout.")
			}
		}
	case "canvas create":
		if o.run == "" {
			return o, fail("usage", "Canvas create requires --run NAME.")
		}
	case "auth wait":
		if o.timeout < 0 {
			return o, fail("usage", "Use a nonnegative timeout.")
		}
	case "video create":
		if o.run == "" || o.spec == "" {
			return o, fail("usage", "Video create requires --spec FILE and --run NAME.")
		}
		if projectRequested {
			if o.project == "auto" {
				o.autoProject, o.project = true, ""
			} else {
				var problem *failure
				if o.project, problem = projectTarget(o.project); problem != nil {
					return o, problem
				}
			}
		}
		if o.noCanvas && (projectRequested || o.workspace != "") {
			return o, fail("usage", "Use --no-canvas on its own to submit a video without a canvas.")
		}
		if o.node != "" || o.revision != 0 {
			if o.project == "" || o.revision == 0 || o.authorizationID == "" {
				return o, fail("usage", "Canvas continuation requires an existing --project, a positive --revision from canvas inspect, and --authorization-id ID.")
			}
		}
		if o.project != "" {
			// The workspace flag selects where to create a new canvas. A supplied
			// project is already the destination, regardless of its workspace.
			o.workspace = ""
		}
	case "video status", "video wait", "video download", "canvas import":
		if (o.run == "") == (o.task == "") {
			return o, fail("usage", "Supply exactly one of --run NAME or --task UUID.")
		}
		if o.task != "" && !validUUID(o.task) {
			return o, fail("invalid_task", "Supply a valid task UUID.")
		}
		if o.command == "canvas import" {
			var problem *failure
			if o.project, problem = projectTarget(o.project); problem != nil {
				return o, problem
			}
		}
		if o.command == "video download" && o.out == "" {
			return o, fail("usage", "Video download requires --out FILE.")
		}
		if o.command == "video wait" && (o.interval <= 0 || o.timeout < 0) {
			return o, fail("usage", "Use a positive poll interval and a nonnegative timeout.")
		}
	}
	if isCanvasManageCommand(o.command) {
		if problem := validateCanvasManageOptions(&o); problem != nil {
			return o, problem
		}
	}
	o.task = strings.ToLower(o.task)
	return o, nil
}

// Execute runs one command and returns its process exit status.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer, version string) int {
	return executeWithStoryboardSpec(ctx, args, stdout, stderr, version, nil)
}

// The storyboard MCP tool supplies inline data. It cannot choose a path on the host.
func executeWithStoryboardSpec(ctx context.Context, args []string, stdout, stderr io.Writer, version string, spec json.RawMessage) int {
	var jsonMode bool
	var rest []string
	for _, arg := range args {
		if arg == "--json" {
			jsonMode = true
		} else {
			rest = append(rest, arg)
		}
	}
	o, problem := parseArgs(rest)
	if problem == nil && spec != nil {
		if o.command != "canvas storyboard" || o.spec != "-" {
			problem = fail("usage", "Inline drafts are only accepted by canvas storyboard.")
		} else {
			o.agentCanvas.storyboardSpec = spec
		}
	}
	var secrets []string
	var result output
	if problem == nil {
		result.Run, result.TaskID, result.ProjectID, result.AssetID = o.run, o.task, o.project, o.asset
		result.RequestID = o.production.requestID
		switch o.command {
		case "help":
			result.Help = help
		case "canvas tool help":
			result.Help = canvasToolHelp
		case "canvas tool local":
			result, problem = runCanvasToolLocal(ctx, o)
		case "--version":
			result.Version = version
		case "install":
			result.Installation, problem = installCommand(o.agent)
		case "episode check", "episode export":
			result, problem = episodeCommand(ctx, o)
		case "episode validate-local":
			// Set by option validation when no project or approval was supplied.
			result, problem = validateEpisodePlan(ctx, nil, o)
		case "episode audit":
			result, problem = auditEpisode(ctx, o.spec)
		default:
			key := os.Getenv("IFYTV_API_KEY")
			secrets = append(secrets, key)
			var c *client
			c, problem = newClient(os.Getenv("IFYTV_BASE_URL"), key, o.command != "models" && o.command != "canvas models")
			if problem == nil {
				c.progress = stderr
				if o.command == "canvas inspect" || o.command == "canvas fetch" || isProductionRunCommand(o.command) || isProjectExtension(o.command) ||
					isCanvasAgentCommand(o.command) {
					c.addCanvasLocation(&result, o.project, o.node)
				}
				result, problem = c.runCommand(ctx, o, result)
				secrets = append(secrets, c.secrets...)
			}
		}
	}
	result.Error = problem
	if err := render(stdout, stderr, result, jsonMode, secrets...); err != nil {
		return 1
	}
	if problem != nil {
		if problem.Code == "usage" {
			return 2
		}
		return 1
	}
	return 0
}

func episodeCommand(ctx context.Context, o options) (output, *failure) {
	var result output
	var err error
	if o.command == "episode check" {
		if err = episode.Check(ctx); err == nil {
			result.Status = "ready"
		}
	} else {
		var exported episode.Result
		exported, err = episode.Export(ctx, o.spec, o.out)
		if err == nil {
			result.Path, result.Bytes = exported.Path, exported.Bytes
			result.DurationMS, result.ShotCount = exported.DurationMS, exported.Shots
			result.Status = "succeeded"
		}
	}
	if err == nil {
		return result, nil
	}
	if ctx.Err() != nil {
		return result, contextFailure(ctx)
	}
	var problem *episode.Error
	if errors.As(err, &problem) {
		return result, fail(problem.Code, problem.Message)
	}
	return result, fail("episode_export_failed", "Could not export the episode.")
}

func auditEpisode(ctx context.Context, spec string) (output, *failure) {
	report, err := episodeqa.Audit(ctx, spec)
	if err == nil {
		return output{EpisodeAudit: &report, Task: Task{Status: report.Status}}, nil
	}
	if ctx.Err() != nil {
		return output{}, contextFailure(ctx)
	}
	var problem *episodeqa.Error
	if errors.As(err, &problem) {
		return output{}, fail(problem.Code, problem.Message)
	}
	return output{}, fail("episode_audit_failed", "Could not inspect the local episode.")
}

func installCommand(agent string) (*install.Result, *failure) {
	home, portable, err := install.UserHome()
	if err != nil {
		return nil, fail("install_failed", err.Error())
	}
	dirs, err := installSkillRoots(home, agent)
	if err != nil {
		return nil, fail("usage", err.Error())
	}
	installed, err := install.Run(home, dirs, portable)
	if err != nil {
		return nil, fail("install_failed", err.Error())
	}
	return &installed, nil
}

func (c *client) execute(ctx context.Context, o options) (output, *failure) {
	var result output
	if isCanvasManageCommand(o.command) {
		return c.canvasManageCommand(ctx, o)
	}
	if isPaidMediaCommand(o.command) {
		return c.paidMediaCommand(ctx, o)
	}
	switch o.command {
	case "models":
		models, problem := c.models(ctx)
		if problem == nil {
			result.Models = &models
		}
		return result, problem
	case "canvas models":
		catalog, problem := c.canvasModels(ctx)
		result.CanvasModelCatalog = catalog
		return result, problem
	case "video create":
		return c.create(ctx, o)
	case "media capabilities":
		return c.productionCapabilities(ctx, o)
	case "media generate":
		return c.generateProductionMedia(ctx, o)
	case "media fetch":
		return c.fetchProductionMedia(ctx, o)
	case "media publish":
		return c.publishEpisode(ctx, o)
	case "episode plan", "episode status", "episode quote", "episode resume":
		return c.productionRunCommand(ctx, o)
	case "episode validate":
		return validateEpisodePlan(ctx, c, o)
	case "episode revise":
		return c.reviseEpisode(ctx, o)
	case "episode review":
		return c.reviewEpisode(ctx, o)
	case "episode events":
		return c.readEpisodeEvents(ctx, o)
	case "episode render-status":
		return c.readEpisodeRender(ctx, o)
	case "library list", "library save", "library attach":
		return c.libraryCommand(ctx, o)
	case "assets list", "assets upload", "assets update", "assets delete", "assets copy", "assets download", "assets folders",
		"assets folder-create", "assets folder-update", "assets folder-delete", "assets insert", "assets save",
		"workflow list", "workflow get", "workflow create", "workflow update", "workflow delete", "workflow versions",
		"workflow fork", "workflow favorite", "workflow publish", "workflow unpublish", "workflow share", "workflow asset", "workflow apply":
		return c.libraryCLICommand(ctx, o)
	case "capabilities search":
		page, problem := c.searchCapabilityCatalog(ctx, o, o.catalog)
		result.CapabilityCatalog = page
		return result, problem
	case "capabilities get":
		detail, problem := c.readCapabilityCatalog(ctx, o, o.catalog)
		result.Capability = detail
		return result, problem
	case "canvas list", "canvas access", "canvas storyboard", "canvas edit", "canvas edit-status", "canvas upload", "canvas quote", "canvas generate", "canvas run-status", "canvas rename", "canvas trash", "account usage", "canvas versions", "canvas restore", "canvas comments", "canvas comment", "canvas comment-resolve", "canvas changes", "canvas analyze":
		return c.canvasAgentCommand(ctx, o)
	case "canvas visibility", "canvas members", "canvas member-add", "canvas member-remove", "canvas shares", "canvas share-create", "canvas share-update", "canvas share-revoke", "canvas share-copy", "canvas purge", "canvas douyin-publish", "canvas douyin-status":
		return c.canvasShareCommand(ctx, o)
	case "canvas create":
		return c.createCanvasForRun(ctx, o)
	case "canvas tool":
		return c.canvasToolCommand(ctx, o)
	case "canvas inspect":
		return c.inspectCanvas(ctx, o)
	case "canvas fetch":
		return c.fetchCanvasAsset(ctx, o)
	case "canvas workspaces":
		workspaces, preferred, problem := c.canvasWorkspaces(ctx)
		if problem == nil {
			result.Workspaces, result.DefaultWorkspaceID = &workspaces, preferred
		}
		return result, problem
	}
	result.Run, result.TaskID, result.ProjectID = o.run, o.task, o.project
	if o.run != "" {
		r, problem := c.submittedRun(ctx, o.run)
		if r != nil && o.command != "canvas import" {
			result.WorkspaceID, result.WorkspaceKind = r.WorkspaceID, r.WorkspaceKind
			c.addCanvasLocation(&result, r.ProjectID, r.TargetNodeID)
		}
		if problem != nil {
			return result, problem
		}
		result.TaskID = r.Task.ID
		if o.command != "canvas import" {
			c.addCanvasLocation(&result, r.ProjectID, r.Task.NodeID)
		}
	}
	switch o.command {
	case "canvas import":
		return c.importVideo(ctx, result)
	case "video download":
		return c.download(ctx, result, o.out)
	}
	lastProgress := ""
	for {
		info, problem := c.status(ctx, result.TaskID)
		modelFinished := problem == nil && info.Status == "succeeded"
		historyExpired := problem != nil && problem.HTTPStatus == http.StatusNotFound && problem.Code == "task_not_found"
		if o.command == "video wait" && result.NodeID != "" && (modelFinished || historyExpired) {
			// Persisted card receipts can outlive task history. Import checks
			// the target and its receipt before looking up a task or media.
			if modelFinished {
				result.Task = info
			}
			result, problem = c.importVideo(ctx, result)
			if problem == nil {
				result.Status = "succeeded"
				return result, nil
			}
		}
		if problem == nil {
			result.Task = info
			if info.Status == "failed" {
				return withTaskStatus(result)
			}
			if o.command != "video wait" || info.Status == "succeeded" {
				return result, nil
			}
			current := info.Status
			if info.Progress != nil {
				current += fmt.Sprintf(" %d%%", *info.Progress)
			}
			if current != lastProgress {
				c.report(current)
				lastProgress = current
			}
		} else if o.command != "video wait" || !problem.retryable() {
			return result, problem
		} else if lastProgress != problem.Message {
			c.report(problem.Message)
			lastProgress = problem.Message
		}
		delay := o.interval
		if problem != nil && problem.retryAfter > delay {
			delay = problem.retryAfter
		}
		if problem := pause(ctx, delay); problem != nil {
			return result, problem
		}
	}
}

func pause(ctx context.Context, duration time.Duration) *failure {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return contextFailure(ctx)
	case <-timer.C:
		return nil
	}
}
