package ifytvcli

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Ruicod/ifytv-cli/internal/fileops"
)

// The web canvas export (canvas-web/web/src/lib/canvas/canvas-export.ts) is a
// zip holding projects.json ({app:"infinite-canvas",version:3,...}) and the
// media referenced by storageKey under projects/<project id>/files/.
const (
	webExportApp        = "infinite-canvas"
	webExportVersion    = 3
	maxArchiveEntries   = 20_000
	maxArchiveBytes     = 4 << 30
	maxArchiveIndexSize = 64 << 20
)

type canvasArchiveInfo struct {
	Path        string `json:"path,omitempty"`
	ProjectID   string `json:"source_project_id,omitempty"`
	Nodes       int    `json:"nodes"`
	Groups      int    `json:"groups"`
	Connections int    `json:"connections"`
	Files       int    `json:"files"`
}

type webExportFile struct {
	App        string          `json:"app"`
	Version    json.Number     `json:"version"`
	ExportedAt string          `json:"exportedAt"`
	Projects   []webExportItem `json:"projects"`
}

type webExportItem struct {
	Project webProject       `json:"project"`
	Files   []webExportAsset `json:"files"`
}

type webExportAsset struct {
	StorageKey string   `json:"storageKey"`
	Path       string   `json:"path"`
	MIMEType   string   `json:"mimeType"`
	Bytes      *float64 `json:"bytes"`
}

type webProject struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	CreatedAt      string          `json:"createdAt,omitempty"`
	UpdatedAt      string          `json:"updatedAt,omitempty"`
	Nodes          []webNode       `json:"nodes"`
	Connections    []webConnection `json:"connections"`
	ChatSessions   json.RawMessage `json:"chatSessions,omitempty"`
	ActiveChatID   json.RawMessage `json:"activeChatId,omitempty"`
	BackgroundMode *string         `json:"backgroundMode,omitempty"`
	ShowImageInfo  *bool           `json:"showImageInfo,omitempty"`
	Viewport       *webViewport    `json:"viewport,omitempty"`
	Revision       *float64        `json:"revision,omitempty"`
}

type webViewport struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
	K *float64 `json:"k"`
}

type webPosition struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

type webNode struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Title    *string        `json:"title"`
	Position *webPosition   `json:"position"`
	Width    *float64       `json:"width"`
	Height   *float64       `json:"height"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

type webConnection struct {
	ID         string `json:"id"`
	FromNodeID string `json:"fromNodeId"`
	ToNodeID   string `json:"toNodeId"`
}

func finite(v *float64) bool { return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) }

// validateWebExport ports validateCanvasExportFile from
// canvas-web/web/src/lib/canvas/canvas-storage-validation.ts.
func validateWebExport(data *webExportFile) []string {
	if data.App != webExportApp {
		return []string{"unsupported export app"}
	}
	if data.Version.String() != fmt.Sprint(webExportVersion) {
		return []string{"unsupported export version: " + data.Version.String()}
	}
	if len(data.Projects) == 0 {
		return []string{"export contains no projects"}
	}
	var errs []string
	for _, item := range data.Projects {
		p := item.Project
		if p.ID == "" {
			errs = append(errs, "project.id is required")
			continue
		}
		if p.Nodes == nil {
			errs = append(errs, "project.nodes must be an array")
			continue
		}
		ids := map[string]bool{}
		for _, n := range p.Nodes {
			if n.ID == "" || n.Type == "" || n.Title == nil || n.Position == nil || !finite(n.Position.X) || !finite(n.Position.Y) ||
				!finite(n.Width) || *n.Width <= 0 || !finite(n.Height) || *n.Height <= 0 {
				errs = append(errs, "project contains an invalid node")
				continue
			}
			if ids[n.ID] {
				errs = append(errs, "duplicate node id: "+n.ID)
			}
			ids[n.ID] = true
			for _, key := range []string{"images", "texts", "references"} {
				if v, ok := n.Metadata[key]; ok {
					if _, isArray := v.([]any); !isArray {
						errs = append(errs, fmt.Sprintf("node %s metadata.%s must be an array", n.ID, key))
					}
				}
			}
		}
		if p.Connections == nil {
			errs = append(errs, "connections must be an array")
		}
		edges := map[string]bool{}
		for i, conn := range p.Connections {
			key := conn.FromNodeID + "->" + conn.ToNodeID
			switch {
			case conn.ID == "" || conn.FromNodeID == "" || conn.ToNodeID == "":
				errs = append(errs, fmt.Sprintf("connections[%d] has invalid fields", i))
			case !ids[conn.FromNodeID] || !ids[conn.ToNodeID] || conn.FromNodeID == conn.ToNodeID:
				errs = append(errs, fmt.Sprintf("connections[%d] references a missing or self node", i))
			case edges[key]:
				errs = append(errs, fmt.Sprintf("connections[%d] duplicates an existing edge", i))
			}
			edges[key] = true
		}
		if v := p.Viewport; v != nil && (!finite(v.X) || !finite(v.Y) || !finite(v.K) || *v.K < 0.05 || *v.K > 5) {
			errs = append(errs, "project.viewport is invalid")
		}
		if b := p.BackgroundMode; b != nil && *b != "dots" && *b != "lines" && *b != "blank" {
			errs = append(errs, "project.backgroundMode is invalid: "+*b)
		}
		if len(p.Nodes) > 5000 || len(p.Connections) > 20000 {
			errs = append(errs, "project is too large")
		}
		if item.Files == nil {
			errs = append(errs, "project files must be an array")
		}
		for _, f := range item.Files {
			if f.StorageKey == "" || f.Path == "" || !finite(f.Bytes) || *f.Bytes < 0 {
				errs = append(errs, "export contains an invalid file descriptor")
			} else if !strings.HasPrefix(f.Path, "projects/") || strings.Contains(f.Path, "..") {
				errs = append(errs, "unsafe file path: "+f.Path)
			}
		}
	}
	return errs
}

func safeWebFileName(value string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, value)
}

var webExtensionMIME = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg",
}

func (c *client) exportCanvasArchive(ctx context.Context, o options, result output) (output, *failure) {
	dest, err := filepath.Abs(o.out)
	if err != nil {
		return result, fail("invalid_output", "Cannot resolve the --out path.")
	}
	if _, err := os.Lstat(dest); err == nil {
		return result, outputExists()
	}
	snapshot, problem := c.readCanvasSnapshot(ctx, o.project)
	if problem != nil {
		c.addProjectConsent(&result, problem)
		return result, problem
	}
	work, err := os.MkdirTemp("", "ifytv-export-*")
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a temporary directory.")
	}
	defer os.RemoveAll(work)

	tr := &canvasToolResult{Tool: "export", Outputs: []canvasToolOutput{}, Revision: snapshot.Revision}
	result.CanvasTool = tr
	type stored struct {
		key, local, mime string
		bytes            int64
		width, height    int
	}
	files := map[string]*stored{}
	var order []string
	for i := range snapshot.Nodes {
		for j := range snapshot.Nodes[i].Assets {
			a := &snapshot.Nodes[i].Assets[j]
			if a.Kind == "text" || files[a.ID] != nil {
				continue
			}
			fetched, problem := c.fetchSnapshotAsset(ctx, o, a, filepath.Join(work, a.ID))
			if problem != nil {
				if problem.Code == "invalid_download" || problem.HTTPStatus == 404 {
					tr.Skipped = append(tr.Skipped, "asset "+a.ID+": "+problem.Code)
					files[a.ID] = &stored{}
					continue
				}
				return result, problem
			}
			ext := strings.ToLower(filepath.Ext(fetched.Path))
			prefix := "media:"
			if a.Kind == "image" {
				prefix = "image:"
			}
			s := &stored{key: prefix + a.ID, local: fetched.Path, mime: webExtensionMIME[ext], bytes: fetched.Bytes}
			if a.Kind == "image" {
				if f, err := os.Open(fetched.Path); err == nil {
					if cfg, _, err := image.DecodeConfig(bufio.NewReader(f)); err == nil {
						s.width, s.height = cfg.Width, cfg.Height
					}
					f.Close()
				}
			}
			files[a.ID] = s
			order = append(order, a.ID)
		}
	}

	project := webProject{ID: snapshot.ProjectID, Title: snapshot.Title, Nodes: []webNode{}, Connections: []webConnection{},
		ChatSessions: json.RawMessage("[]"), ActiveChatID: json.RawMessage("null")}
	now := time.Now().UTC().Format(time.RFC3339)
	project.CreatedAt, project.UpdatedAt = now, now
	dots, zero, one := "dots", 0.0, 1.0
	project.BackgroundMode, project.Viewport = &dots, &webViewport{&zero, &zero, &one}
	used := map[string]bool{}
	num := func(v float64) *float64 { return &v }
	place := func(pos *canvasSnapshotPosition, size *canvasSnapshotSize, i int, w, h float64) (*webPosition, *float64, *float64) {
		x, y := float64(i%8)*520, float64(i/8)*320
		if pos != nil {
			x, y = pos.X, pos.Y
		}
		if size != nil && size.Width > 0 && size.Height > 0 {
			w, h = size.Width, size.Height
		}
		return &webPosition{num(x), num(y)}, num(w), num(h)
	}
	for i, g := range snapshot.Groups {
		title := ""
		if g.Title != nil {
			title = *g.Title
		}
		pos, w, h := place(g.Position, g.Size, i, 760, 480)
		meta := map[string]any{}
		if g.ParentID != "" {
			meta["groupId"] = g.ParentID
		}
		project.Nodes = append(project.Nodes, webNode{ID: g.ID, Type: "group", Title: &title, Position: pos, Width: w, Height: h, Metadata: meta})
		used[g.ID] = true
	}
	for i, n := range snapshot.Nodes {
		if used[n.ID] {
			continue
		}
		used[n.ID] = true
		defaults := map[string][2]float64{"text": {340, 240}, "image": {472, 266}, "audio": {340, 120}, "video": {472, 266}}
		size, ok := defaults[n.Kind]
		if !ok {
			size = [2]float64{340, 240}
		}
		pos, w, h := place(n.Position, n.Size, len(snapshot.Groups)+i, size[0], size[1])
		title := n.Title
		meta := map[string]any{"status": "success"}
		if n.Prompt != "" {
			meta["prompt"] = n.Prompt
		}
		if n.GroupID != "" {
			meta["groupId"] = n.GroupID
		}
		for key, value := range n.Settings {
			if _, exists := meta[key]; !exists {
				meta[key] = value
			}
		}
		switch n.Kind {
		case "text":
			meta["content"] = n.Text
		case "image", "video", "audio":
			var entries []any
			var primary *stored
			var primaryID string
			for _, a := range orderedAssets(n) {
				s := files[a.ID]
				if s == nil || s.key == "" || a.Kind != n.Kind {
					continue
				}
				entry := map[string]any{"id": "v-" + a.ID, "status": "success", "content": s.key, "storageKey": s.key, "mimeType": s.mime, "bytes": s.bytes}
				if n.Kind != "audio" {
					entry["naturalWidth"], entry["naturalHeight"] = s.width, s.height
				}
				entries = append(entries, entry)
				if primary == nil {
					primary, primaryID = s, "v-"+a.ID
				}
			}
			if primary != nil {
				meta["content"], meta["storageKey"], meta["mimeType"], meta["bytes"] = primary.key, primary.key, primary.mime, primary.bytes
				switch n.Kind {
				case "image":
					meta["images"], meta["primaryImageId"] = entries, primaryID
					meta["naturalWidth"], meta["naturalHeight"] = primary.width, primary.height
				case "video":
					meta["videos"], meta["primaryVideoId"] = entries, primaryID
				}
			}
		default:
			if n.Text != "" {
				meta["content"] = n.Text
			}
		}
		project.Nodes = append(project.Nodes, webNode{ID: n.ID, Type: n.Kind, Title: &title, Position: pos, Width: w, Height: h, Metadata: meta})
	}
	edges := map[string]bool{}
	for _, conn := range snapshot.Connections {
		key := conn.SourceNodeID + "->" + conn.TargetNodeID
		if conn.SourceNodeID == conn.TargetNodeID || edges[key] {
			continue
		}
		edges[key] = true
		project.Connections = append(project.Connections, webConnection{ID: conn.ID, FromNodeID: conn.SourceNodeID, ToNodeID: conn.TargetNodeID})
	}

	item := webExportItem{Project: project, Files: []webExportAsset{}}
	type entry struct{ name, local string }
	var media []entry
	for _, id := range order {
		s := files[id]
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(s.local)), ".")
		zipPath := "projects/" + safeWebFileName(project.ID) + "/files/" + safeWebFileName(s.key) + "." + ext
		bytes := float64(s.bytes)
		item.Files = append(item.Files, webExportAsset{StorageKey: s.key, Path: zipPath, MIMEType: s.mime, Bytes: &bytes})
		media = append(media, entry{zipPath, s.local})
	}
	data := webExportFile{App: webExportApp, Version: json.Number(fmt.Sprint(webExportVersion)), ExportedAt: now, Projects: []webExportItem{item}}
	if errs := validateWebExport(&data); len(errs) > 0 {
		return result, fail("invalid_canvas_archive", "The exported canvas would not pass the web's import check: "+strings.Join(errs, "; "))
	}
	index, _ := json.MarshalIndent(data, "", "  ")

	temp, err := createStateTemp(filepath.Dir(dest))
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a temporary file in the output directory.")
	}
	defer os.Remove(temp.Name())
	zw := zip.NewWriter(temp)
	writeErr := func() error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: "projects.json", Method: zip.Deflate, Modified: time.Now()})
		if err == nil {
			_, err = w.Write(index)
		}
		for _, m := range media {
			if err != nil {
				break
			}
			var f *os.File
			if f, err = os.Open(m.local); err != nil {
				break
			}
			if w, err = zw.CreateHeader(&zip.FileHeader{Name: m.name, Method: zip.Store, Modified: time.Now()}); err == nil {
				_, err = io.Copy(w, f)
			}
			f.Close()
		}
		if err == nil {
			err = zw.Close()
		}
		if err == nil {
			err = temp.Sync()
		}
		return err
	}()
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil {
		return result, fail("output_unwritable", "Cannot write the canvas archive.")
	}
	if err := fileops.Publish(temp.Name(), dest, false); err != nil {
		if errors.Is(err, os.ErrExist) {
			return result, outputExists()
		}
		return result, fail("output_unwritable", "Cannot save the canvas archive.")
	}
	info, _ := os.Stat(dest)
	out := canvasToolOutput{Path: dest, Kind: "archive"}
	if info != nil {
		out.Bytes = info.Size()
	}
	tr.Outputs = append(tr.Outputs, out)
	tr.Archive = &canvasArchiveInfo{Path: dest, ProjectID: project.ID, Nodes: len(project.Nodes) - len(snapshot.Groups),
		Groups: len(snapshot.Groups), Connections: len(project.Connections), Files: len(item.Files)}
	result.Path, result.Bytes, result.Status = dest, out.Bytes, "succeeded"
	return result, nil
}

// orderedAssets lists a card's assets with the selected one first.
func orderedAssets(n canvasSnapshotNode) []canvasSnapshotAsset {
	assets := append([]canvasSnapshotAsset(nil), n.Assets...)
	sort.SliceStable(assets, func(i, j int) bool { return assets[i].Selection == "selected" && assets[j].Selection != "selected" })
	return assets
}

// readWebArchive reads the ZIP from the same file handle that was hashed for the request.
func readWebArchive(file *os.File) (*webExportFile, map[string]*zip.File, *failure) {
	invalid := func(msg string) *failure { return fail("invalid_canvas_archive", msg) }
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, invalid("Cannot read the zip archive.")
	}
	zr, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, nil, invalid("Cannot open the zip archive.")
	}
	if len(zr.File) > maxArchiveEntries {
		return nil, nil, invalid("The archive has too many entries.")
	}
	entries := map[string]*zip.File{}
	var total uint64
	for _, f := range zr.File {
		if f.UncompressedSize64 > maxArchiveBytes-total {
			return nil, nil, invalid("The archive expands beyond 4 GiB.")
		}
		if entries[f.Name] != nil {
			return nil, nil, invalid("The archive contains duplicate entry names.")
		}
		total += f.UncompressedSize64
		entries[f.Name] = f
	}
	index := entries["projects.json"]
	if index == nil || index.UncompressedSize64 > maxArchiveIndexSize {
		return nil, nil, invalid("The archive has no projects.json from the canvas web export.")
	}
	rc, err := index.Open()
	if err != nil {
		return nil, nil, invalid("Cannot read projects.json.")
	}
	raw, err := io.ReadAll(io.LimitReader(rc, maxArchiveIndexSize+1))
	rc.Close()
	var data webExportFile
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	if err != nil || len(raw) > maxArchiveIndexSize || d.Decode(&data) != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, nil, invalid("projects.json is not a canvas export.")
	}
	if errs := validateWebExport(&data); len(errs) > 0 {
		if len(errs) > 5 {
			errs = append(errs[:5], "...")
		}
		return nil, nil, invalid("projects.json failed the web's validation: " + strings.Join(errs, "; "))
	}
	return &data, entries, nil
}

// prepareCanvasImport fixes the destination, IDs and operation order before
// the runner uploads or submits anything. Retries can then reuse this plan.
func (c *client) prepareCanvasImport(ctx context.Context, o options, result output, archive *os.File) (output, *canvasToolState, map[string]*zip.File, *failure) {
	archivePath := absPath(o.tool.ins[0])
	data, entries, problem := readWebArchive(archive)
	if problem != nil {
		return result, nil, nil, problem
	}
	item := &data.Projects[0]
	if o.tool.sourceProject != "" {
		item = nil
		for i := range data.Projects {
			if data.Projects[i].Project.ID == o.tool.sourceProject {
				item = &data.Projects[i]
			}
		}
		if item == nil {
			return result, nil, nil, fail("usage", "The archive has no project "+o.tool.sourceProject+".")
		}
	} else if len(data.Projects) > 1 {
		ids := make([]string, len(data.Projects))
		for i, p := range data.Projects {
			ids[i] = p.Project.ID
		}
		return result, nil, nil, fail("usage", "The archive holds several projects. Choose one with --source-project: "+strings.Join(ids, ", "))
	}
	tr := &canvasToolResult{Tool: "import", Outputs: []canvasToolOutput{}}
	result.CanvasTool = tr
	mediaHashes, problem := validateCanvasImportMedia(item, entries, tr)
	if problem != nil {
		return result, nil, nil, problem
	}

	if o.project == "" {
		created, problem := c.createCanvasForRun(ctx, o)
		if problem != nil {
			return created, nil, nil, problem
		}
		created.CanvasTool = tr
		result = created
		o.project = created.ProjectID
	}
	snapshot, problem := c.readCanvasSnapshot(ctx, o.project)
	if problem != nil {
		c.addProjectConsent(&result, problem)
		return result, nil, nil, problem
	}
	if o.revision != 0 && snapshot.Revision != o.revision {
		return result, nil, nil, fail("canvas_revision_changed", fmt.Sprintf("The canvas is at revision %d, not %d. Inspect it again before editing.", snapshot.Revision, o.revision))
	}
	batches, problem := planCanvasImport(item, mediaHashes, snapshot, tr)
	if problem != nil {
		return result, nil, nil, problem
	}
	tr.Revision = snapshot.Revision
	tr.Archive.Path = archivePath
	c.addCanvasLocation(&result, o.project, "")
	return result, &canvasToolState{ProjectID: o.project, Result: tr, Batches: batches}, entries, nil
}

// Check referenced payloads before creating a destination, staging uploads or
// editing a card. Reading through EOF also verifies the ZIP entry's checksum.
func validateCanvasImportMedia(item *webExportItem, entries map[string]*zip.File, tr *canvasToolResult) (map[string]string, *failure) {
	files := map[string]webExportAsset{}
	for _, asset := range item.Files {
		if _, exists := files[asset.StorageKey]; exists {
			return nil, fail("invalid_canvas_archive", "The archive contains duplicate media storage keys.")
		}
		files[asset.StorageKey] = asset
	}
	hashes := map[string]string{}
	for _, node := range item.Project.Nodes {
		if node.Type != "image" && node.Type != "video" && node.Type != "audio" {
			continue
		}
		for _, key := range webStorageKeys(node) {
			asset, exists := files[key]
			entry := entries[asset.Path]
			var problem string
			switch {
			case !exists || entry == nil:
				problem = "file is missing from the ZIP"
			case !entry.Mode().IsRegular() || entry.UncompressedSize64 == 0 || *asset.Bytes != float64(entry.UncompressedSize64):
				problem = "file type or size differs from the archive index"
			case hashes[asset.Path] == "":
				r, err := entry.Open()
				if err != nil {
					problem = "file cannot be opened"
					break
				}
				h := sha256.New()
				n, readErr := io.Copy(h, r)
				if closeErr := r.Close(); readErr != nil || closeErr != nil || uint64(n) != entry.UncompressedSize64 {
					problem = "file is incomplete or its ZIP checksum is invalid"
					break
				}
				hashes[asset.Path] = hex.EncodeToString(h.Sum(nil))
			}
			if problem != "" {
				tr.Skipped = append(tr.Skipped, "node "+node.ID+": "+key+": "+problem)
			}
		}
	}
	if len(tr.Skipped) != 0 {
		return nil, fail("invalid_canvas_archive", "The archive contains missing or damaged card media: "+tr.Skipped[0]+". Re-export it before importing.")
	}
	return hashes, nil
}

func canvasImportExtension(asset webExportAsset, kind string) string {
	typ, _, _ := mime.ParseMediaType(asset.MIMEType)
	switch typ {
	case "audio/x-m4a", "audio/m4a":
		typ = "audio/mp4"
	case "audio/wave", "audio/x-wav", "audio/vnd.wave":
		typ = "audio/wav"
	}
	ext := strings.ToLower(path.Ext(asset.Path))
	if extType := extensionMIME[ext]; strings.HasPrefix(extType, kind+"/") &&
		(typ == extType || typ == "" || typ == "application/octet-stream") {
		return ext
	}
	if !strings.HasPrefix(typ, kind+"/") {
		return ""
	}
	var matched string
	for ext, mimeType := range webExtensionMIME {
		if typ == mimeType && extensionMIME[ext] == typ && (matched == "" || ext < matched) {
			matched = ext
		}
	}
	return matched
}

// planCanvasImport turns one web project into ordered canvas edit operations:
// groups (parents first), cards with their media references, then links.
func planCanvasImport(item *webExportItem, mediaHashes map[string]string, snapshot *canvasSnapshot, tr *canvasToolResult) ([]canvasToolBatch, *failure) {
	p := item.Project
	files := map[string]webExportAsset{}
	for _, f := range item.Files {
		files[f.StorageKey] = f
	}
	taken := map[string]bool{}
	for _, g := range snapshot.Groups {
		taken[g.ID] = true
	}
	for _, n := range snapshot.Nodes {
		taken[n.ID] = true
	}
	for _, connection := range snapshot.Connections {
		taken[connection.ID] = true
	}
	ids := map[string]string{}
	mapID := func(orig string) string {
		id := orig
		if !nodePattern.MatchString(id) || taken[id] {
			sum := sha256.Sum256([]byte(orig))
			id = "imp-" + hex.EncodeToString(sum[:8])
			for i := 2; taken[id]; i++ {
				id = fmt.Sprintf("imp-%s-%d", hex.EncodeToString(sum[:8]), i)
			}
		}
		taken[id] = true
		ids[orig] = id
		return id
	}
	kinds := map[string]string{}
	for _, n := range p.Nodes {
		kinds[n.ID] = n.Type
	}
	parentOf := func(n webNode) string {
		if g, _ := n.Metadata["groupId"].(string); g != "" && kinds[g] == "group" && g != n.ID {
			return g
		}
		return ""
	}
	geometry := func(n webNode, op map[string]any) {
		op["position"] = map[string]float64{"x": clampCoord(*n.Position.X), "y": clampCoord(*n.Position.Y)}
		op["size"] = map[string]float64{"width": math.Max(1, math.Min(10000, math.Round(*n.Width))), "height": math.Max(1, math.Min(10000, math.Round(*n.Height)))}
	}
	title := func(n webNode) string {
		t := strings.TrimSpace(*n.Title)
		if r := []rune(t); len(r) > 200 {
			t = string(r[:200])
		}
		return t
	}

	// Groups, parents before children; a cycle drops the parent link.
	var ops []map[string]any
	uploads := map[string]canvasToolUpload{}
	info := &canvasArchiveInfo{ProjectID: p.ID}
	tr.Archive = info
	byID := map[string]webNode{}
	for _, n := range p.Nodes {
		byID[n.ID] = n
	}
	done := map[string]bool{}
	var addGroup func(n webNode, depth int)
	addGroup = func(n webNode, depth int) {
		if done[n.ID] {
			return
		}
		done[n.ID] = true
		parent := parentOf(n)
		if parent != "" && depth < 32 {
			addGroup(byID[parent], depth+1)
		}
		op := map[string]any{"op_id": fmt.Sprintf("g%d", len(ops)+1), "type": "group.create", "group_id": mapID(n.ID)}
		if t := title(n); t != "" {
			op["title"] = t
		}
		if parent != "" && ids[parent] != "" {
			op["parent_group_id"] = ids[parent]
		}
		geometry(n, op)
		ops = append(ops, op)
		info.Groups++
	}
	for _, n := range p.Nodes {
		if n.Type == "group" {
			addGroup(n, 0)
		}
	}

	for _, n := range p.Nodes {
		switch n.Type {
		case "group":
			continue
		case "text", "image", "video", "audio":
		default:
			tr.Skipped = append(tr.Skipped, "node "+n.ID+": card type "+n.Type+" cannot be created through the device API")
			continue
		}
		nodeID := mapID(n.ID)
		op := map[string]any{"op_id": fmt.Sprintf("n%d", len(ops)+1), "type": "node.create", "node_id": nodeID, "kind": n.Type}
		if t := title(n); t != "" {
			op["title"] = t
		}
		geometry(n, op)
		if g := parentOf(n); g != "" {
			op["group_id"] = ids[g]
		}
		if prompt, _ := n.Metadata["prompt"].(string); strings.TrimSpace(prompt) != "" {
			op["prompt"] = prompt
		}
		if n.Type == "text" {
			if text, _ := n.Metadata["content"].(string); strings.TrimSpace(text) != "" {
				op["text"] = text
			}
			delete(op, "prompt")
		}
		ops = append(ops, op)
		info.Nodes++
		if n.Type == "text" {
			continue
		}
		keys := webStorageKeys(n)
		if content, _ := n.Metadata["content"].(string); len(keys) == 0 && strings.TrimSpace(content) != "" {
			tr.Skipped = append(tr.Skipped, "node "+n.ID+": its displayed media is not embedded in the archive")
		}
		for _, key := range keys {
			f := files[key]
			ext := canvasImportExtension(f, n.Type)
			if ext == "" {
				tr.Skipped = append(tr.Skipped, "node "+n.ID+": file "+key+" ("+f.MIMEType+") cannot be uploaded to a "+n.Type+" card")
				continue
			}
			opID := fmt.Sprintf("a%d", len(ops)+1)
			uploads[opID] = canvasToolUpload{Entry: f.Path, Extension: ext, SHA256: mediaHashes[f.Path]}
			ops = append(ops, map[string]any{"op_id": opID, "type": "asset.attach", "node_id": nodeID})
			info.Files++
		}
	}
	for _, conn := range p.Connections {
		from, to := ids[conn.FromNodeID], ids[conn.ToNodeID]
		if from == "" || to == "" || kinds[conn.FromNodeID] == "group" || kinds[conn.ToNodeID] == "group" {
			tr.Skipped = append(tr.Skipped, "connection "+conn.ID+": an end is a group or a skipped card")
			continue
		}
		op := map[string]any{"op_id": fmt.Sprintf("c%d", len(ops)+1), "type": "connection.create", "source_node_id": from, "target_node_id": to}
		if nodePattern.MatchString(conn.ID) && !taken[conn.ID] {
			op["connection_id"] = conn.ID
			taken[conn.ID] = true
		}
		ops = append(ops, op)
		info.Connections++
	}
	if len(ops) == 0 {
		return nil, fail("invalid_canvas_archive", "The archive has nothing the device API can recreate.")
	}
	var batches []canvasToolBatch
	for start := 0; start < len(ops); start += maxCanvasAgentOperations {
		batch := canvasToolBatch{Operations: ops[start:min(start+maxCanvasAgentOperations, len(ops))]}
		for _, op := range batch.Operations {
			opID, _ := op["op_id"].(string)
			if upload, ok := uploads[opID]; ok {
				if batch.Uploads == nil {
					batch.Uploads = map[string]canvasToolUpload{}
				}
				batch.Uploads[opID] = upload
			}
		}
		batches = append(batches, batch)
	}
	return batches, nil
}

// webStorageKeys returns a media card's stored files, the displayed one first.
func webStorageKeys(n webNode) []string {
	var keys []string
	add := func(v any) {
		if s, _ := v.(string); strings.Contains(s, ":") && !containsString(keys, s) {
			keys = append(keys, s)
		}
	}
	listName, primaryName := "images", "primaryImageId"
	if n.Type == "video" {
		listName, primaryName = "videos", "primaryVideoId"
	}
	add(n.Metadata["storageKey"])
	list, _ := n.Metadata[listName].([]any)
	primary, _ := n.Metadata[primaryName].(string)
	for pass := 0; pass < 2; pass++ {
		for _, raw := range list {
			entry, _ := raw.(map[string]any)
			if entry == nil {
				continue
			}
			isPrimary := entry["id"] == primary && primary != ""
			if (pass == 0) == isPrimary {
				add(entry["storageKey"])
			}
		}
	}
	return keys
}

func extractZipEntry(entry *zip.File, dest string) *failure {
	rc, err := entry.Open()
	if err != nil {
		return fail("invalid_canvas_archive", "Cannot read "+entry.Name+" from the archive.")
	}
	defer rc.Close()
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fail("output_unwritable", "Cannot extract an archive file.")
	}
	n, err := io.Copy(f, io.LimitReader(rc, int64(entry.UncompressedSize64)+1))
	if cerr := f.Close(); err != nil || cerr != nil || uint64(n) != entry.UncompressedSize64 {
		return fail("invalid_canvas_archive", "Cannot extract "+entry.Name+" from the archive.")
	}
	return nil
}
