package ifytvcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Ruicod/ifytv-cli/internal/mediatool"
)

const canvasToolHelp = `ifytv canvas tool NAME (--in FILE | --project UUID|URL (--node ID | --asset UUID) --authorization-id ID) --out PATH [tool flags] [--attach new|replace] [--json]

Local media tools that reproduce the canvas web's browser-side edits without calling a model.
They use the Go standard library and the system FFmpeg/ffprobe. Images are written as PNG.
Tools that write several files take --out DIR.

Image
  crop --rect x,y,w,h                normalized 0-1 rectangle; a video input is cropped too (add --hflip to mirror)
  rotate --degrees 90|-90|180        clockwise
  flip --axis h|v
  split (--grid ROWSxCOLS | --xs 0.3,0.6 [--ys 0.5]) --out DIR      tiles tile-r1-c1.png ...
  resize --long-edge N               bicubic, N <= 4096
  cutout --mask MASK.png [--invert]  keep pixels where the mask is transparent (web brush-mask convention);
                                     --invert keeps where the mask is opaque
  annotate --spec SHAPES.json        {"units":"px|ratio","shapes":[{"type":"rect|ellipse|line|arrow",
                                     "x","y","w","h" | "x1","y1","x2","y2","color","fill","width","opacity"}]}
                                     Text is not supported (no font renderer in the standard library).
  compose --spec LAYERS.json         {"width","height","background","units","layers":[{"type":"image","path",
                                     "x","y","scale"|"w"|"h","opacity"} | shape]}; paths relative to the spec
  pad --width W --height H --x X --y Y          source on a transparent canvas, the outpaint edit input
  merge-masked-edit --edited EDIT.png --mask MASK.png
                                     paste a model edit back into --in only where the mask is transparent

Video and audio
  frame --at first|last|SECONDS      PNG
  trim --start-ms A --end-ms B [--mode auto|copy|encode]
                                     video (.mp4/.mov) or audio (.wav/.mp3/.m4a); auto stream-copies when A is a keyframe
  extract-audio                      --out .wav|.mp3|.m4a
  tail [--seconds 5] --out DIR       last-frame.png and tail.mp4, the inputs of extend
  slice --start-ms A --end-ms B      exact re-encoded segment for repaint or motion transfer
  concat --in A.mp4 --in B.mp4 ...   joined at the first clip's frame size, 30 fps, AAC
  scenes [--threshold 0.3] [--min-shot-ms 500] --out DIR
                                     shots.json and a middle frame per shot (shot-01.png ...)
  stems --out DIR                    vocals.wav and background.wav with the web's pan filters; stereo only

Project archives (web "infinite-canvas" version 3 zip)
  export --project P --out FILE.zip --authorization-id ID
  import --in FILE.zip (--project P | --run NAME [--workspace personal|TEAM]) [--source-project ID] --authorization-id ID

With --project the source is --in, or else the selected asset of --node (or --asset UUID).
--attach new uploads each image/video/audio output to a new card beside --node and links the
source card to it. --attach replace adds the single output to --node and selects it.
Edits start from the latest revision; --revision N fails if the canvas has moved on.
--request-id UUID saves cloud edit batches locally. After interruption rerun the original
command with the same request ID, arguments and files to resume the first incomplete batch.
Add --restage-expired only if a saved batch was rejected because its staged upload expired.`

type canvasToolOptions struct {
	name                string
	ins                 []string
	mask, edited, spec  string
	rect, axis, grid    string
	xs, ys, at, mode    string
	attach, title       string
	sourceProject       string
	degrees, longEdge   int
	width, height, x, y int
	startMS, endMS      int64
	minShotMS           int64
	seconds, threshold  float64
	invert, hflip       bool
	restageExpired      bool
	set                 map[string]bool
	intentFlags         map[string]string
}

var canvasToolFlags = map[string][]string{
	"crop":              {"rect", "hflip"},
	"rotate":            {"degrees"},
	"flip":              {"axis"},
	"split":             {"grid", "xs", "ys"},
	"resize":            {"long-edge"},
	"cutout":            {"mask", "invert"},
	"annotate":          {"spec"},
	"compose":           {"spec"},
	"pad":               {"width", "height", "x", "y"},
	"merge-masked-edit": {"edited", "mask"},
	"frame":             {"at"},
	"trim":              {"start-ms", "end-ms", "mode"},
	"extract-audio":     {},
	"tail":              {"seconds"},
	"slice":             {"start-ms", "end-ms"},
	"concat":            {},
	"scenes":            {"threshold", "min-shot-ms"},
	"stems":             {},
	"export":            {},
	"import":            {"run", "workspace", "source-project"},
}

// Tools that write a directory, and tools whose outputs are not media cards.
var canvasToolDirOutput = map[string]bool{"split": true, "tail": true, "scenes": true, "stems": true}

func isCanvasToolCommand(command string) bool {
	return command == "canvas tool" || command == "canvas tool local"
}

func parseCanvasTool(args []string) (options, *failure) {
	o := options{command: "canvas tool"}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		o.command = "canvas tool help"
		return o, nil
	}
	t := &o.tool
	t.name = args[0]
	allowed, known := canvasToolFlags[t.name]
	if !known {
		return o, fail("usage", "Unknown canvas tool "+strconv.Quote(t.name)+". See ifytv canvas tool --help.")
	}
	f := flag.NewFlagSet("ifytv canvas tool", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Func("in", "", func(v string) error { t.ins = append(t.ins, v); return nil })
	f.StringVar(&o.out, "out", "", "")
	f.StringVar(&o.project, "project", "", "")
	f.Func("authorization-id", "", func(id string) error {
		if !validRunScope(id) {
			return errors.New("invalid authorization ID")
		}
		o.authorizationID = id
		return nil
	})
	f.Func("node", "", func(v string) error {
		if !nodePattern.MatchString(v) {
			return errors.New("invalid node ID")
		}
		o.node = v
		return nil
	})
	f.StringVar(&o.asset, "asset", "", "")
	addRevisionFlag(f, &o)
	f.StringVar(&o.production.requestID, "request-id", "", "")
	f.BoolVar(&t.restageExpired, "restage-expired", false, "")
	f.StringVar(&t.attach, "attach", "", "")
	f.StringVar(&t.title, "title", "", "")
	f.StringVar(&o.run, "run", "", "")
	f.StringVar(&o.workspace, "workspace", "", "")
	f.StringVar(&t.sourceProject, "source-project", "", "")
	f.StringVar(&t.mask, "mask", "", "")
	f.StringVar(&t.edited, "edited", "", "")
	f.StringVar(&t.spec, "spec", "", "")
	f.StringVar(&t.rect, "rect", "", "")
	f.StringVar(&t.axis, "axis", "", "")
	f.StringVar(&t.grid, "grid", "", "")
	f.StringVar(&t.xs, "xs", "", "")
	f.StringVar(&t.ys, "ys", "", "")
	f.StringVar(&t.at, "at", "", "")
	f.StringVar(&t.mode, "mode", "auto", "")
	f.IntVar(&t.degrees, "degrees", 0, "")
	f.IntVar(&t.longEdge, "long-edge", 0, "")
	f.IntVar(&t.width, "width", 0, "")
	f.IntVar(&t.height, "height", 0, "")
	f.IntVar(&t.x, "x", 0, "")
	f.IntVar(&t.y, "y", 0, "")
	f.Int64Var(&t.startMS, "start-ms", -1, "")
	f.Int64Var(&t.endMS, "end-ms", -1, "")
	f.Int64Var(&t.minShotMS, "min-shot-ms", 500, "")
	f.Float64Var(&t.seconds, "seconds", 5, "")
	f.Float64Var(&t.threshold, "threshold", 0.3, "")
	f.BoolVar(&t.invert, "invert", false, "")
	f.BoolVar(&t.hflip, "hflip", false, "")
	if err := f.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		o.command = "canvas tool help"
		return o, nil
	} else if err != nil || f.NArg() != 0 {
		return o, fail("usage", "Invalid canvas tool arguments. See ifytv canvas tool --help.")
	}
	t.set = map[string]bool{}
	t.intentFlags = map[string]string{}
	common := []string{"in", "out", "project", "authorization-id", "node", "asset", "revision", "request-id", "restage-expired", "attach", "title"}
	var bad []string
	f.Visit(func(fl *flag.Flag) {
		t.set[fl.Name] = true
		switch fl.Name {
		case "authorization-id", "request-id", "restage-expired", "project", "in", "out", "node", "asset":
		default:
			t.intentFlags[fl.Name] = fl.Value.String()
		}
		if !slices.Contains(common, fl.Name) && !slices.Contains(allowed, fl.Name) {
			bad = append(bad, "--"+fl.Name)
		}
	})
	if len(bad) > 0 {
		return o, fail("usage", "Canvas tool "+t.name+" does not take "+strings.Join(bad, ", ")+".")
	}
	return o, validateCanvasTool(&o)
}

func validateCanvasTool(o *options) *failure {
	t := &o.tool
	usage := func(msg string) *failure { return fail("usage", "Canvas tool "+t.name+": "+msg) }
	if o.project != "" {
		project, problem := projectTarget(o.project)
		if problem != nil {
			return problem
		}
		o.project = project
	}
	remote := o.project != "" || t.name == "import"
	if remote && o.authorizationID == "" {
		return fail("usage", "Supply --authorization-id ID from this browser approval.")
	}
	if !remote {
		for _, name := range []string{"node", "asset", "revision", "request-id", "attach", "title"} {
			if t.set[name] {
				return usage("--" + name + " needs --project.")
			}
		}
	}
	if o.asset != "" {
		if !validUUID(o.asset) {
			return usage("--asset must be an asset UUID from canvas inspect.")
		}
		o.asset = strings.ToLower(o.asset)
	}
	if o.production.requestID != "" {
		if !validUUID(o.production.requestID) {
			return usage("--request-id must be a UUID.")
		}
		o.production.requestID = strings.ToLower(o.production.requestID)
	}
	switch t.attach {
	case "":
	case "new", "replace":
		if t.name == "scenes" || t.name == "export" || t.name == "import" {
			return usage("--attach is not available for this tool.")
		}
		if t.attach == "replace" && o.node == "" {
			return usage("--attach replace needs --node, the card that receives the result.")
		}
	default:
		return usage("--attach must be new or replace.")
	}
	if t.restageExpired && (o.production.requestID == "" || t.attach == "" && t.name != "import") {
		return usage("--restage-expired requires an original --request-id and a cloud attachment or import.")
	}
	if t.title != "" && !validProductionText(t.title, 200) {
		return usage("--title must be short plain text.")
	}
	if o.out == "" && t.name != "import" {
		return usage("--out is required.")
	}

	// Inputs.
	switch t.name {
	case "export":
		if o.project == "" || len(t.ins) != 0 {
			return usage("export needs --project and no --in.")
		}
		if !strings.EqualFold(filepath.Ext(o.out), ".zip") {
			return usage("--out must end in .zip.")
		}
	case "import":
		if len(t.ins) != 1 || !strings.EqualFold(filepath.Ext(t.ins[0]), ".zip") {
			return usage("import needs one --in FILE.zip.")
		}
		if (o.project == "") == (o.run == "") {
			return usage("import needs exactly one of --project (existing canvas) or --run NAME (new canvas).")
		}
		if o.run != "" && (!runNamePattern.MatchString(o.run) || strings.TrimSpace(o.run) != o.run) {
			return fail("invalid_run", "Use a run name of up to 128 letters, numbers, spaces, dots, dashes or underscores.")
		}
		if o.workspace != "" {
			if o.run == "" || (o.workspace != personalWorkspaceKind && !validUUID(o.workspace)) {
				return usage("--workspace takes personal or a team UUID, with --run.")
			}
			o.workspace = strings.ToLower(o.workspace)
		}
	case "concat":
		if len(t.ins) < 2 {
			return usage("concat needs at least two --in clips.")
		}
	case "compose":
		if len(t.ins) != 0 {
			return usage("compose reads its images from --spec; do not pass --in.")
		}
	default:
		if len(t.ins) > 1 {
			return usage("takes one --in.")
		}
		if len(t.ins) == 0 && o.node == "" && o.asset == "" {
			return usage("supply --in FILE, or --project with --node or --asset.")
		}
	}

	// Tool parameters.
	var err error
	switch t.name {
	case "crop":
		_, err = mediatool.ParseRect(t.rect)
	case "rotate":
		if d := ((t.degrees % 360) + 360) % 360; d != 90 && d != 180 && d != 270 {
			return usage("--degrees must be 90, -90 or 180.")
		}
	case "flip":
		if t.axis != "h" && t.axis != "v" {
			return usage("--axis must be h or v.")
		}
	case "split":
		if (t.grid == "") == (t.xs == "" && t.ys == "") {
			return usage("use either --grid ROWSxCOLS or --xs/--ys cut lines.")
		}
		if t.grid != "" {
			if _, _, gerr := parseGrid(t.grid); gerr != nil {
				return gerr
			}
		} else if _, err = mediatool.ParseCuts(t.xs); err == nil {
			_, err = mediatool.ParseCuts(t.ys)
		}
	case "resize":
		if t.longEdge < 1 || t.longEdge > mediatool.MaxResizeEdge {
			return usage(fmt.Sprintf("--long-edge must be between 1 and %d.", mediatool.MaxResizeEdge))
		}
	case "cutout":
		if t.mask == "" {
			return usage("--mask MASK.png is required.")
		}
	case "annotate", "compose":
		if t.spec == "" {
			return usage("--spec FILE is required.")
		}
	case "pad":
		if t.width < 1 || t.height < 1 {
			return usage("--width and --height are required.")
		}
	case "merge-masked-edit":
		if t.edited == "" || t.mask == "" {
			return usage("--edited EDIT.png and --mask MASK.png are required.")
		}
	case "frame":
		if t.at == "" {
			return usage("--at first, last or SECONDS is required.")
		}
	case "trim", "slice":
		if t.startMS < 0 || t.endMS <= t.startMS {
			return usage("--start-ms and --end-ms are required, with start < end.")
		}
		if t.mode != "auto" && t.mode != "copy" && t.mode != "encode" {
			return usage("--mode must be auto, copy or encode.")
		}
	case "tail":
		if t.seconds <= 0 || t.seconds > 60 {
			return usage("--seconds must be between 0 and 60.")
		}
	case "scenes":
		if t.threshold <= 0 || t.threshold >= 1 || t.minShotMS < 0 {
			return usage("--threshold must be between 0 and 1 and --min-shot-ms nonnegative.")
		}
	}
	if err != nil {
		return toolFailure(err)
	}
	if !remote {
		o.command = "canvas tool local"
	}
	return nil
}

func parseGrid(value string) (int, int, *failure) {
	r, c, ok := strings.Cut(strings.ToLower(value), "x")
	rows, err1 := strconv.Atoi(r)
	cols, err2 := strconv.Atoi(c)
	if !ok || err1 != nil || err2 != nil || rows < 1 || cols < 1 || rows > 16 || cols > 16 || rows*cols < 2 {
		return 0, 0, fail("usage", "Use --grid ROWSxCOLS such as 3x3, at most 16 on a side.")
	}
	return rows, cols, nil
}

func toolFailure(err error) *failure {
	if e, ok := mediatool.IsMediaError(err); ok {
		return fail(e.Code, e.Message)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fail("canceled", "The canvas tool was interrupted.")
	}
	return fail("canvas_tool_failed", err.Error())
}

type canvasToolOutput struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Role       string `json:"role,omitempty"`
	Bytes      int64  `json:"bytes"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Row        int    `json:"row,omitempty"`
	Col        int    `json:"col,omitempty"`
}

type canvasToolCard struct {
	NodeID   string `json:"node_id"`
	Path     string `json:"path"`
	UploadID string `json:"upload_id"`
	AssetID  string `json:"asset_id,omitempty"`
	Created  bool   `json:"created"`
}

type canvasToolEdit struct {
	RequestID string `json:"request_id"`
	Revision  uint64 `json:"revision"`
	Ops       int    `json:"operations"`
}

type canvasToolResult struct {
	Tool          string             `json:"tool"`
	Outputs       []canvasToolOutput `json:"outputs"`
	Mode          string             `json:"mode,omitempty"`
	Shots         []mediatool.Shot   `json:"shots,omitempty"`
	SourceNodeID  string             `json:"source_node_id,omitempty"`
	SourceAssetID string             `json:"source_asset_id,omitempty"`
	Cards         []canvasToolCard   `json:"cards,omitempty"`
	Edits         []canvasToolEdit   `json:"edits,omitempty"`
	Revision      uint64             `json:"revision,omitempty"`
	Archive       *canvasArchiveInfo `json:"archive,omitempty"`
	Skipped       []string           `json:"skipped,omitempty"`
}

func runCanvasToolLocal(ctx context.Context, o options) (output, *failure) {
	result := output{}
	tr, problem := runCanvasTool(ctx, o, firstInput(o))
	result.CanvasTool = tr
	if problem == nil {
		result.Status, result.Path = "succeeded", o.out
	}
	return result, problem
}

func firstInput(o options) string {
	if len(o.tool.ins) > 0 {
		return o.tool.ins[0]
	}
	return ""
}

var (
	toolImageExt = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}
	toolVideoExt = []string{".mp4", ".mov", ".webm", ".m4v", ".mkv"}
	toolAudioExt = []string{".wav", ".mp3", ".m4a", ".aac", ".ogg", ".oga", ".flac"}
)

func mediaKindOf(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case slices.Contains(toolImageExt, ext):
		return "image"
	case slices.Contains(toolVideoExt, ext):
		return "video"
	case slices.Contains(toolAudioExt, ext):
		return "audio"
	}
	return ""
}

// runCanvasTool performs the local media operation and describes its outputs.
func runCanvasTool(ctx context.Context, o options, input string) (*canvasToolResult, *failure) {
	t := o.tool
	tr := &canvasToolResult{Tool: t.name, Outputs: []canvasToolOutput{}}
	if input != "" {
		if info, err := os.Stat(input); err != nil || !info.Mode().IsRegular() {
			return tr, fail("input_unreadable", "Cannot read the input "+filepath.Base(input)+".")
		}
	}
	inputKind := mediaKindOf(input)
	needs := func(kinds ...string) *failure {
		if !slices.Contains(kinds, inputKind) {
			return fail("invalid_input", "Canvas tool "+t.name+" takes "+strings.Join(kinds, " or ")+" input, not "+filepath.Base(input)+".")
		}
		return nil
	}
	if canvasToolDirOutput[t.name] {
		if err := mediatool.PrepareDir(o.out); err != nil {
			return tr, toolFailure(err)
		}
	}
	imageOp := func(op func(*image.NRGBA) (*image.NRGBA, error)) *failure {
		if p := needs("image"); p != nil {
			return p
		}
		img, err := mediatool.LoadImage(ctx, input)
		if err != nil {
			return toolFailure(err)
		}
		res, err := op(img)
		if err == nil {
			err = mediatool.SavePNG(o.out, res)
		}
		if err != nil {
			return toolFailure(err)
		}
		tr.Outputs = append(tr.Outputs, imageOutput(o.out, res, ""))
		return nil
	}
	var tools mediatool.Tools
	needFFmpeg := map[string]bool{"frame": true, "trim": true, "extract-audio": true, "tail": true, "slice": true, "concat": true, "scenes": true, "stems": true}
	if needFFmpeg[t.name] || (t.name == "crop" && inputKind == "video") {
		var err error
		if tools, err = mediatool.FindTools(); err != nil {
			return tr, toolFailure(err)
		}
	}
	var problem *failure
	var err error
	switch t.name {
	case "crop":
		r, _ := mediatool.ParseRect(t.rect)
		if inputKind == "video" {
			if err = tools.CropVideo(ctx, input, r, t.hflip, o.out); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, o.out, "video", ""))
			}
			break
		}
		if t.hflip {
			return tr, fail("usage", "--hflip applies to video crops; use flip --axis h for images.")
		}
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) { return mediatool.Crop(img, r), nil })
	case "rotate":
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) {
			return mediatool.Rotate(img, t.degrees)
		})
	case "flip":
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) { return mediatool.Flip(img, t.axis) })
	case "resize":
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) {
			return mediatool.ResizeLongEdge(img, t.longEdge)
		})
	case "pad":
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) {
			return mediatool.Pad(img, t.width, t.height, t.x, t.y)
		})
	case "cutout", "merge-masked-edit":
		mask, merr := mediatool.LoadImage(ctx, t.mask)
		if merr != nil {
			return tr, toolFailure(merr)
		}
		var edited *image.NRGBA
		if t.name == "merge-masked-edit" {
			if edited, err = mediatool.LoadImage(ctx, t.edited); err != nil {
				return tr, toolFailure(err)
			}
		}
		problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) {
			if edited != nil {
				return mediatool.MergeMaskedEdit(img, edited, mask), nil
			}
			return mediatool.Cutout(img, mask, t.invert), nil
		})
	case "annotate":
		var spec mediatool.AnnotateSpec
		if err = mediatool.ReadJSON(t.spec, &spec); err == nil {
			problem = imageOp(func(img *image.NRGBA) (*image.NRGBA, error) { return mediatool.Annotate(img, spec) })
		}
	case "compose":
		var spec mediatool.ComposeSpec
		if err = mediatool.ReadJSON(t.spec, &spec); err == nil {
			var img *image.NRGBA
			if img, err = mediatool.Compose(ctx, spec, filepath.Dir(t.spec)); err == nil {
				if err = mediatool.SavePNG(o.out, img); err == nil {
					tr.Outputs = append(tr.Outputs, imageOutput(o.out, img, ""))
				}
			}
		}
	case "split":
		if problem = needs("image"); problem != nil {
			break
		}
		var xs, ys []float64
		if t.grid != "" {
			rows, cols, _ := parseGrid(t.grid)
			xs, ys = mediatool.GridCuts(cols), mediatool.GridCuts(rows)
		} else {
			xs, _ = mediatool.ParseCuts(t.xs)
			ys, _ = mediatool.ParseCuts(t.ys)
		}
		var img *image.NRGBA
		if img, err = mediatool.LoadImage(ctx, input); err != nil {
			break
		}
		tiles := mediatool.Split(img, xs, ys)
		if len(tiles) > 64 {
			return tr, fail("usage", "A split may produce at most 64 tiles.")
		}
		paths := make([]string, len(tiles))
		for i, tile := range tiles {
			paths[i] = filepath.Join(o.out, fmt.Sprintf("tile-r%d-c%d.png", tile.Row, tile.Col))
			if _, serr := os.Lstat(paths[i]); serr == nil {
				return tr, fail("output_exists", filepath.Base(paths[i])+" already exists in the output directory.")
			}
		}
		for i, tile := range tiles {
			if err = mediatool.SavePNG(paths[i], tile.Image); err != nil {
				break
			}
			out := imageOutput(paths[i], tile.Image, fmt.Sprintf("r%dc%d", tile.Row, tile.Col))
			out.Row, out.Col = tile.Row, tile.Col
			tr.Outputs = append(tr.Outputs, out)
		}
	case "frame":
		if problem = needs("video"); problem == nil {
			if err = tools.Frame(ctx, input, t.at, o.out); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, o.out, "image", ""))
			}
		}
	case "trim", "slice":
		if t.name == "slice" {
			problem = needs("video")
		} else {
			problem = needs("video", "audio")
		}
		if problem == nil {
			mode := t.mode
			if t.name == "slice" {
				mode = "encode"
			}
			if tr.Mode, err = tools.Trim(ctx, input, t.startMS, t.endMS, o.out, mode); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, o.out, mediaKindOf(o.out), ""))
			}
		}
	case "extract-audio":
		if problem = needs("video"); problem == nil {
			if err = tools.ExtractAudio(ctx, input, o.out); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, o.out, "audio", ""))
			}
		}
	case "tail":
		if problem = needs("video"); problem == nil {
			frame, clip := filepath.Join(o.out, "last-frame.png"), filepath.Join(o.out, "tail.mp4")
			if err = tools.Tail(ctx, input, t.seconds, frame, clip); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, frame, "image", "last_frame"), mediaOutput(ctx, tools, clip, "video", "tail"))
			}
		}
	case "concat":
		for _, in := range t.ins {
			if mediaKindOf(in) != "video" {
				return tr, fail("invalid_input", "Concat takes video clips, not "+filepath.Base(in)+".")
			}
		}
		if err = tools.Concat(ctx, t.ins, o.out); err == nil {
			tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, o.out, "video", ""))
		}
	case "scenes":
		if problem = needs("video"); problem == nil {
			problem = runScenes(ctx, tools, input, o, tr)
		}
	case "stems":
		if problem = needs("audio", "video"); problem == nil {
			vocals, background := filepath.Join(o.out, "vocals.wav"), filepath.Join(o.out, "background.wav")
			if err = tools.Stems(ctx, input, vocals, background); err == nil {
				tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, vocals, "audio", "vocals"), mediaOutput(ctx, tools, background, "audio", "background"))
			}
		}
	default:
		return tr, fail("usage", "Canvas tool "+t.name+" needs --project.")
	}
	if err != nil {
		return tr, toolFailure(err)
	}
	return tr, problem
}

func runScenes(ctx context.Context, tools mediatool.Tools, input string, o options, tr *canvasToolResult) *failure {
	shots, _, err := tools.Scenes(ctx, input, o.tool.threshold, o.tool.minShotMS)
	if err != nil {
		return toolFailure(err)
	}
	if len(shots) > 500 {
		shots = shots[:500]
		tr.Skipped = append(tr.Skipped, "only the first 500 shots are listed")
	}
	jsonPath := absPath(filepath.Join(o.out, "shots.json"))
	if _, err := os.Lstat(jsonPath); err == nil {
		return fail("output_exists", "shots.json already exists in the output directory.")
	}
	for i := range shots {
		frame := absPath(filepath.Join(o.out, fmt.Sprintf("shot-%02d.png", shots[i].Index)))
		mid := float64(shots[i].StartMS+shots[i].EndMS) / 2000
		if err := tools.Frame(ctx, input, strconv.FormatFloat(mid, 'f', 3, 64), frame); err != nil {
			return toolFailure(err)
		}
		shots[i].Frame = frame
		tr.Outputs = append(tr.Outputs, mediaOutput(ctx, tools, frame, "image", fmt.Sprintf("shot_%02d", shots[i].Index)))
	}
	data, _ := json.MarshalIndent(struct {
		Source string           `json:"source"`
		Shots  []mediatool.Shot `json:"shots"`
	}{filepath.Base(input), shots}, "", "  ")
	f, err := os.OpenFile(jsonPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fail("output_unwritable", "Cannot write shots.json.")
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return fail("output_unwritable", "Cannot write shots.json.")
	}
	tr.Shots = shots
	tr.Outputs = append([]canvasToolOutput{{Path: jsonPath, Kind: "data", Role: "shots", Bytes: int64(len(data))}}, tr.Outputs...)
	return nil
}

func imageOutput(path string, img *image.NRGBA, role string) canvasToolOutput {
	out := canvasToolOutput{Path: absPath(path), Kind: "image", Role: role, Width: img.Rect.Dx(), Height: img.Rect.Dy()}
	if info, err := os.Stat(path); err == nil {
		out.Bytes = info.Size()
	}
	return out
}

func mediaOutput(ctx context.Context, tools mediatool.Tools, path, kind, role string) canvasToolOutput {
	out := canvasToolOutput{Path: absPath(path), Kind: kind, Role: role}
	if info, err := os.Stat(path); err == nil {
		out.Bytes = info.Size()
	}
	if info, err := tools.Probe(ctx, path); err == nil {
		out.Width, out.Height = info.Width, info.Height
		if kind != "image" {
			out.DurationMS = info.DurationMS()
		}
	}
	return out
}

func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
