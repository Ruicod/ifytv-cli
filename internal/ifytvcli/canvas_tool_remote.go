package ifytvcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const canvasToolCardGap = 48

// canvasToolCommand runs a canvas tool against a cloud canvas: it downloads the
// source asset, runs the local operation and optionally uploads and attaches
// the result through the same upload and edit paths as canvas upload/edit.
func (c *client) canvasToolCommand(ctx context.Context, o options) (output, *failure) {
	result := output{RequestID: o.production.requestID}
	c.addCanvasLocation(&result, o.project, o.node)
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	switch o.tool.name {
	case "export":
		return c.exportCanvasArchive(ctx, o, result)
	case "import":
		return c.importCanvasArchive(ctx, o, result)
	}
	snapshot, problem := c.readCanvasSnapshot(ctx, o.project)
	if problem != nil {
		c.addProjectConsent(&result, problem)
		return result, problem
	}
	if o.revision != 0 && snapshot.Revision != o.revision {
		return result, fail("canvas_revision_changed", fmt.Sprintf("The canvas is at revision %d, not %d. Inspect it again before editing.", snapshot.Revision, o.revision))
	}
	var source *canvasSnapshotNode
	if o.node != "" {
		for i := range snapshot.Nodes {
			if snapshot.Nodes[i].ID == o.node {
				source = &snapshot.Nodes[i]
			}
		}
		if source == nil {
			return result, fail("node_not_found", "The canvas has no card "+o.node+". Inspect the canvas for card IDs.")
		}
	}
	work, err := os.MkdirTemp("", "ifytv-tool-*")
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a temporary directory.")
	}
	defer os.RemoveAll(work)

	tr := &canvasToolResult{Tool: o.tool.name}
	input := firstInput(o)
	if input == "" && o.tool.name != "compose" && o.tool.name != "concat" {
		asset := pickToolAsset(snapshot, source, o.asset)
		if asset == nil {
			return result, fail("asset_not_found", "The source card has no image, video or audio asset to process.")
		}
		var fetched output
		fetched, problem = c.fetchSnapshotAsset(ctx, o, asset, filepath.Join(work, "source"))
		if problem != nil {
			return result, problem
		}
		input, tr.SourceAssetID = fetched.Path, asset.ID
	}
	ran, problem := runCanvasTool(ctx, o, input)
	ran.SourceAssetID = tr.SourceAssetID
	if source != nil {
		ran.SourceNodeID = source.ID
	}
	ran.Revision = snapshot.Revision
	result.CanvasTool = ran
	if problem != nil {
		return result, problem
	}
	result.Status, result.Path = "succeeded", o.out
	if o.tool.attach == "" {
		return result, nil
	}
	return c.attachToolOutputs(ctx, o, result, snapshot, source, work)
}

// pickToolAsset prefers --asset, then the card's selected output, then its first output.
func pickToolAsset(snapshot *canvasSnapshot, source *canvasSnapshotNode, assetID string) *canvasSnapshotAsset {
	media := func(a *canvasSnapshotAsset) bool { return a.Kind == "image" || a.Kind == "video" || a.Kind == "audio" }
	if assetID != "" {
		for i := range snapshot.Nodes {
			if source != nil && &snapshot.Nodes[i] != source {
				continue
			}
			for j := range snapshot.Nodes[i].Assets {
				if a := &snapshot.Nodes[i].Assets[j]; a.ID == assetID && media(a) {
					return a
				}
			}
		}
		return nil
	}
	if source == nil {
		return nil
	}
	for _, test := range []func(a *canvasSnapshotAsset) bool{
		func(a *canvasSnapshotAsset) bool { return a.Selection == "selected" },
		func(a *canvasSnapshotAsset) bool { return a.Role == "output" },
		func(a *canvasSnapshotAsset) bool { return a.Kind == source.Kind },
		func(a *canvasSnapshotAsset) bool { return true },
	} {
		for i := range source.Assets {
			if a := &source.Assets[i]; media(a) && test(a) {
				return a
			}
		}
	}
	return nil
}

var toolAssetExtensions = map[string][]string{
	"image": {".png", ".jpg", ".webp", ".gif"},
	"video": {".mp4", ".mov", ".webm"},
	"audio": {".mp3", ".wav", ".m4a", ".aac", ".ogg"},
}

// fetchSnapshotAsset downloads an asset with canvas fetch, choosing the
// extension from its MIME type and falling back through the kind's formats.
func (c *client) fetchSnapshotAsset(ctx context.Context, o options, asset *canvasSnapshotAsset, base string) (output, *failure) {
	candidates := []string{}
	for ext, types := range canvasAssetMIME {
		for _, typ := range types {
			if asset.MIMEType != "" && strings.HasPrefix(asset.MIMEType, typ) && ext != ".jpeg" && ext != ".oga" {
				candidates = append(candidates, ext)
			}
		}
	}
	for _, ext := range toolAssetExtensions[asset.Kind] {
		if !containsString(candidates, ext) {
			candidates = append(candidates, ext)
		}
	}
	var problem *failure
	for _, ext := range candidates {
		fo := options{project: o.project, asset: asset.ID, out: base + ext, authorizationID: o.authorizationID}
		var fetched output
		fetched, problem = c.fetchCanvasAsset(ctx, fo)
		if problem == nil {
			return fetched, nil
		}
		if problem.Code != "invalid_download" {
			return fetched, problem
		}
	}
	return output{}, problem
}

func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func (c *client) attachToolOutputs(ctx context.Context, o options, result output, snapshot *canvasSnapshot, source *canvasSnapshotNode, work string) (output, *failure) {
	tr := result.CanvasTool
	var outputs []canvasToolOutput
	for _, out := range tr.Outputs {
		if out.Kind == "image" || out.Kind == "video" || out.Kind == "audio" {
			outputs = append(outputs, out)
		}
	}
	if len(outputs) == 0 {
		return result, fail("nothing_to_attach", "This tool produced no image, video or audio to attach.")
	}
	key := o.production.requestID
	if key == "" {
		var err error
		if key, err = newKey(); err != nil {
			return result, fail("state_unavailable", "Cannot generate a request ID.")
		}
	}
	revision := snapshot.Revision
	if o.tool.attach == "replace" {
		if len(outputs) != 1 || outputs[0].Kind != source.Kind {
			return result, fail("usage", "--attach replace needs exactly one "+source.Kind+" output for card "+source.ID+". Use --attach new.")
		}
		uploadID, problem := c.uploadToolOutput(ctx, o, outputs[0].Path)
		if problem != nil {
			return result, problem
		}
		ops := []map[string]any{{"op_id": "attach", "type": "asset.attach", "node_id": source.ID, "upload_id": uploadID}}
		receipt, problem := c.runToolEdit(ctx, o, work, tr, revision, ops, key)
		if problem != nil {
			return result, problem
		}
		card := canvasToolCard{NodeID: source.ID, Path: outputs[0].Path, UploadID: uploadID, AssetID: attachedAssetID(receipt, "attach")}
		tr.Cards = append(tr.Cards, card)
		if card.AssetID != "" && len(source.Assets) > 0 {
			ops = []map[string]any{{"op_id": "select", "type": "asset.select", "node_id": source.ID, "asset_id": card.AssetID}}
			if _, problem = c.runToolEdit(ctx, o, work, tr, receipt.Revision, ops, derivedKey(key, 1)); problem != nil {
				return result, problem
			}
		}
		return result, nil
	}

	baseX, baseY := toolCardOrigin(snapshot, source)
	title := o.tool.title
	if title == "" {
		title = o.tool.name
		if source != nil && source.Title != "" {
			title = source.Title + " · " + o.tool.name
		}
	}
	type pending struct {
		ops  []map[string]any
		card canvasToolCard
	}
	var items []pending
	y := baseY
	suffix := toolNodeSuffix(key)
	for i, out := range outputs {
		uploadID, problem := c.uploadToolOutput(ctx, o, out.Path)
		if problem != nil {
			return result, problem
		}
		w, h := toolCardSize(out)
		x, py := baseX, y
		if out.Row > 0 && out.Col > 0 {
			x = baseX + float64(out.Col-1)*(w+canvasToolCardGap)
			py = baseY + float64(out.Row-1)*(h+canvasToolCardGap)
		} else {
			y += h + canvasToolCardGap
		}
		nodeID := fmt.Sprintf("tool-%s-%s-%d", o.tool.name, suffix, i+1)
		cardTitle := title
		if out.Role != "" {
			cardTitle += " " + out.Role
		}
		create := map[string]any{"op_id": fmt.Sprintf("n%d", i+1), "type": "node.create", "node_id": nodeID, "kind": out.Kind,
			"title": cardTitle, "position": map[string]float64{"x": x, "y": py}, "size": map[string]float64{"width": w, "height": h}}
		if source != nil && source.GroupID != "" {
			create["group_id"] = source.GroupID
		}
		ops := []map[string]any{create, {"op_id": fmt.Sprintf("a%d", i+1), "type": "asset.attach", "node_id": nodeID, "upload_id": uploadID}}
		if source != nil {
			ops = append(ops, map[string]any{"op_id": fmt.Sprintf("l%d", i+1), "type": "connection.create", "source_node_id": source.ID, "target_node_id": nodeID})
		}
		items = append(items, pending{ops, canvasToolCard{NodeID: nodeID, Path: out.Path, UploadID: uploadID, Created: true}})
	}
	for start, batch := 0, 0; start < len(items); batch++ {
		var ops []map[string]any
		end := start
		for end < len(items) && len(ops)+len(items[end].ops) <= maxCanvasAgentOperations {
			ops = append(ops, items[end].ops...)
			end++
		}
		receipt, problem := c.runToolEdit(ctx, o, work, tr, revision, ops, derivedKey(key, batch))
		if problem != nil {
			return result, problem
		}
		revision = receipt.Revision
		for i := start; i < end; i++ {
			card := items[i].card
			card.AssetID = attachedAssetID(receipt, fmt.Sprintf("a%d", i+1))
			tr.Cards = append(tr.Cards, card)
		}
		start = end
	}
	if len(tr.Cards) > 0 {
		c.addCanvasLocation(&result, o.project, tr.Cards[0].NodeID)
	}
	return result, nil
}

func (c *client) uploadToolOutput(ctx context.Context, o options, path string) (string, *failure) {
	uo := options{command: "canvas upload", project: o.project, file: path, authorizationID: o.authorizationID}
	uploaded, problem := c.uploadCanvasAsset(ctx, uo, output{ProjectID: o.project})
	if problem != nil {
		return "", problem
	}
	return uploaded.CanvasUpload.UploadID, nil
}

// runToolEdit submits one canvas edit batch through the canvas edit code path.
func (c *client) runToolEdit(ctx context.Context, o options, work string, tr *canvasToolResult, revision uint64, ops []map[string]any, key string) (*canvasAgentReceipt, *failure) {
	spec := filepath.Join(work, "edit-"+key+".json")
	data, _ := json.Marshal(map[string]any{"operations": ops})
	if err := os.WriteFile(spec, data, 0o600); err != nil {
		return nil, fail("output_unwritable", "Cannot write the edit batch.")
	}
	eo := options{command: "canvas edit", project: o.project, revision: revision, spec: spec, authorizationID: o.authorizationID}
	eo.production.requestID = key
	edited, problem := c.editCanvas(ctx, eo, output{ProjectID: o.project}, "/api/v1/cli/projects/"+o.project+"/operations")
	tr.Edits = append(tr.Edits, canvasToolEdit{RequestID: key, Ops: len(ops)})
	if problem != nil {
		return nil, problem
	}
	tr.Edits[len(tr.Edits)-1].Revision = edited.CanvasEdit.Revision
	tr.Revision = edited.CanvasEdit.Revision
	return edited.CanvasEdit, nil
}

func attachedAssetID(receipt *canvasAgentReceipt, opID string) string {
	for _, row := range receipt.Results {
		if row.OpID == opID && len(row.AffectedIDs) >= 2 && validUUID(row.AffectedIDs[1]) {
			return strings.ToLower(row.AffectedIDs[1])
		}
	}
	return ""
}

// derivedKey returns the request ID for batch n: the base itself for n == 0,
// otherwise a stable UUID derived from it.
func derivedKey(base string, n int) string {
	if n == 0 {
		return base
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", base, n)))
	sum[6] = sum[6]&0x0f | 0x40
	sum[8] = sum[8]&0x3f | 0x80
	s := hex.EncodeToString(sum[:16])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func toolNodeSuffix(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:4])
}

// toolCardOrigin places new cards to the right of the source card, or to the
// right of everything on the canvas when there is no source.
func toolCardOrigin(snapshot *canvasSnapshot, source *canvasSnapshotNode) (float64, float64) {
	if source != nil && source.Position != nil {
		w := 472.0
		if source.Size != nil {
			w = source.Size.Width
		}
		return clampCoord(source.Position.X + w + 80), clampCoord(source.Position.Y)
	}
	maxX, minY, found := 0.0, 0.0, false
	for _, n := range snapshot.Nodes {
		if n.Position == nil {
			continue
		}
		right := n.Position.X + 472
		if n.Size != nil {
			right = n.Position.X + n.Size.Width
		}
		if !found || right > maxX {
			maxX = right
		}
		if !found || n.Position.Y < minY {
			minY = n.Position.Y
		}
		found = true
	}
	return clampCoord(maxX + 120), clampCoord(minY)
}

func clampCoord(v float64) float64 { return math.Max(-1e6, math.Min(1e6, math.Round(v))) }

// toolCardSize follows the web's defaults: 472 wide for visual media with the
// height from the aspect ratio, 340×120 for audio.
func toolCardSize(out canvasToolOutput) (float64, float64) {
	if out.Kind == "audio" {
		return 340, 120
	}
	if out.Width <= 0 || out.Height <= 0 {
		return 472, 266
	}
	h := math.Round(472 * float64(out.Height) / float64(out.Width))
	return 472, math.Max(40, math.Min(2000, h))
}
