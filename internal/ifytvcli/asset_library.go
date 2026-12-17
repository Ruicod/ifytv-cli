package ifytvcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Ruicod/ifytv-cli/internal/fileops"
)

// Personal asset library (素材库) and workflow (工作流) commands. They use the
// asset_library and workflows device opt-ins. The existing "library" group is
// the episode library of characters, locations and props, so the personal
// library lives under "assets".

type libraryCLIOptions struct {
	scope, title, folder, parent, name, visibility, workflow, favorite, remove, query string
	tags, emails                                                                      []string
	tagsSet, folderSet, parentSet                                                     bool
	offset, limit                                                                     int
	x, y                                                                              float64
}

func isLibraryCLICommand(command string) bool {
	group, _, _ := strings.Cut(command, " ")
	return group == "assets" || group == "workflow"
}

type stringList struct{ values *[]string }

func (s stringList) String() string { return "" }
func (s stringList) Set(value string) error {
	*s.values = append(*s.values, value)
	return nil
}

func parseLibraryCLIArgs(o options, args []string) (options, *failure) {
	f := flag.NewFlagSet("ifytv", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	l := &o.lib
	f.Func("authorization-id", "", func(id string) error {
		if !validRunScope(id) || (o.authorizationID != "" && o.authorizationID != id) {
			return errors.New("invalid authorization ID")
		}
		o.authorizationID = id
		return nil
	})
	asset := func() { f.StringVar(&o.asset, "asset", "", "") }
	workflow := func() { f.StringVar(&l.workflow, "workflow", "", "") }
	project := func() { f.StringVar(&o.project, "project", "", "") }
	folder := func() {
		f.Func("folder", "", func(v string) error { l.folder, l.folderSet = v, true; return nil })
	}
	parent := func() {
		f.Func("parent", "", func(v string) error { l.parent, l.parentSet = v, true; return nil })
	}
	switch o.command {
	case "assets list":
		f.StringVar(&l.scope, "scope", "mine", "")
		f.StringVar(&o.workspace, "workspace", "", "")
		f.IntVar(&l.offset, "offset", 0, "")
		f.IntVar(&l.limit, "limit", 60, "")
	case "assets upload":
		f.StringVar(&o.file, "file", "", "")
		f.StringVar(&l.title, "title", "", "")
		f.Var(stringList{&l.tags}, "tag", "")
		folder()
	case "assets update":
		asset()
		f.StringVar(&l.title, "title", "", "")
		f.Func("tags", "", func(v string) error {
			l.tagsSet, l.tags = true, []string{}
			for _, tag := range strings.Split(v, ",") {
				if tag = strings.TrimSpace(tag); tag != "" {
					l.tags = append(l.tags, tag)
				}
			}
			return nil
		})
		folder()
		f.StringVar(&l.visibility, "visibility", "", "")
	case "assets delete", "assets copy":
		asset()
	case "assets download":
		asset()
		f.StringVar(&o.out, "out", "", "")
	case "assets folders":
	case "assets folder-create":
		f.StringVar(&l.name, "name", "", "")
		parent()
	case "assets folder-update":
		folder()
		f.StringVar(&l.name, "name", "", "")
		parent()
	case "assets folder-delete":
		folder()
	case "assets insert":
		project()
		asset()
		f.StringVar(&o.node, "node", "", "")
		f.StringVar(&o.production.requestID, "request-id", "", "")
		addRevisionFlag(f, &o)
	case "assets save":
		project()
		asset()
		f.StringVar(&l.title, "title", "", "")
		f.Var(stringList{&l.tags}, "tag", "")
		folder()
	case "workflow list":
		f.StringVar(&l.scope, "scope", "mine", "")
		f.StringVar(&l.query, "query", "", "")
		f.IntVar(&l.limit, "limit", 24, "")
	case "workflow get", "workflow delete", "workflow fork", "workflow publish", "workflow unpublish":
		workflow()
	case "workflow create":
		f.StringVar(&o.spec, "spec", "", "")
	case "workflow update", "workflow versions":
		workflow()
		f.StringVar(&o.spec, "spec", "", "")
	case "workflow favorite":
		workflow()
		f.StringVar(&l.favorite, "favorite", "true", "")
	case "workflow share":
		workflow()
		f.Var(stringList{&l.emails}, "email", "")
		f.StringVar(&l.remove, "remove", "", "")
	case "workflow asset":
		asset()
		f.StringVar(&o.out, "out", "", "")
	case "workflow apply":
		workflow()
		project()
		f.StringVar(&o.production.requestID, "request-id", "", "")
		f.Float64Var(&l.x, "x", 0, "")
		f.Float64Var(&l.y, "y", 0, "")
		addRevisionFlag(f, &o)
	default:
		return o, fail("usage", "Unknown command. See ifytv --help.")
	}
	if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
		o.command = "help"
		return o, nil
	} else if err != nil || f.NArg() != 0 {
		return o, fail("usage", "Invalid command arguments. See ifytv --help.")
	}
	if o.authorizationID == "" {
		return o, fail("usage", "Supply --authorization-id ID from this browser approval.")
	}
	return o, validateLibraryCLIOptions(&o)
}

func validateLibraryCLIOptions(o *options) *failure {
	l := &o.lib
	o.asset = strings.ToLower(o.asset)
	needUUID := func(value, name string) *failure {
		if !validUUID(value) {
			return fail("usage", "Supply a valid --"+name+" UUID.")
		}
		return nil
	}
	folderValue := func(value string) bool { return value == "root" || validUUID(value) }
	needsAsset := map[string]bool{"assets update": true, "assets delete": true, "assets copy": true, "assets download": true, "assets insert": true, "assets save": true}
	if needsAsset[o.command] {
		if problem := needUUID(o.asset, "asset"); problem != nil {
			return problem
		}
	}
	if strings.HasPrefix(o.command, "workflow ") && o.command != "workflow list" && o.command != "workflow create" && o.command != "workflow asset" &&
		!validWorkflowCLIID(l.workflow) {
		return fail("usage", "Supply --workflow ID from workflow list.")
	}
	if (l.folderSet && !folderValue(l.folder)) || (l.parentSet && !folderValue(l.parent)) {
		return fail("usage", "Use a folder UUID from assets folders, or root.")
	}
	switch o.command {
	case "assets list":
		if (l.scope != "mine" && l.scope != "shared" && l.scope != "team") || (l.scope == "team") != (o.workspace != "") ||
			l.offset < 0 || l.limit < 1 || l.limit > 200 {
			return fail("usage", "Assets list takes --scope mine|shared, or --scope team with --workspace ID, and --limit 1-200.")
		}
	case "assets upload":
		if o.file == "" || len(l.tags) > 20 || len(l.title) > 600 {
			return fail("usage", "Assets upload requires --file FILE; use up to 20 --tag values.")
		}
	case "assets update":
		if l.title == "" && !l.tagsSet && !l.folderSet && l.visibility == "" {
			return fail("usage", "Assets update requires --title, --tags, --folder or --visibility.")
		}
		if l.visibility != "" && l.visibility != "private" && l.visibility != "public" {
			return fail("usage", "Use --visibility private or public.")
		}
	case "assets download", "workflow asset":
		if o.out == "" {
			return fail("usage", "Supply --out FILE.")
		}
		if o.command == "workflow asset" && !validWorkflowAssetCLIID(o.asset) {
			return fail("usage", "Supply --asset asset_UUID from the workflow payload.")
		}
	case "assets folder-create":
		if !validProductionText(l.name, 400) {
			return fail("usage", "Assets folder-create requires --name TEXT.")
		}
	case "assets folder-update", "assets folder-delete":
		if !l.folderSet || l.folder == "root" {
			return fail("usage", "Supply --folder UUID.")
		}
		if o.command == "assets folder-update" && l.name == "" && !l.parentSet {
			return fail("usage", "Assets folder-update requires --name or --parent.")
		}
	case "assets insert", "assets save", "workflow apply":
		project, problem := projectTarget(o.project)
		if problem != nil {
			return problem
		}
		o.project = project
		p := &o.production
		p.requestID = strings.ToLower(p.requestID)
		if o.command == "assets insert" && (!nodePattern.MatchString(o.node) || o.revision == 0 || !validUUID(p.requestID)) {
			return fail("usage", "Assets insert requires --node ID, --revision N and --request-id UUID.")
		}
		if o.command == "workflow apply" && (o.revision == 0 || !validUUID(p.requestID)) {
			return fail("usage", "Workflow apply requires --revision N and --request-id UUID.")
		}
	case "workflow list":
		if (l.scope != "mine" && l.scope != "shared" && l.scope != "public") || l.limit < 1 || l.limit > 100 {
			return fail("usage", "Workflow list takes --scope mine|shared|public and --limit 1-100.")
		}
	case "workflow create", "workflow update", "workflow versions":
		if o.spec == "" {
			return fail("usage", "Supply --spec FILE with the workflow JSON.")
		}
	case "workflow favorite":
		if l.favorite != "true" && l.favorite != "false" {
			return fail("usage", "Use --favorite true or false.")
		}
	case "workflow share":
		l.remove = strings.ToLower(l.remove)
		if l.remove != "" && (len(l.emails) != 0 || !validUUID(l.remove)) {
			return fail("usage", "Use --email ADDRESS to share, --remove SHARE_UUID to revoke, or neither to list.")
		}
	}
	return nil
}

func validWorkflowCLIID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validWorkflowAssetCLIID(id string) bool {
	rest, ok := strings.CutPrefix(id, "asset_")
	return ok && validUUID(rest)
}

func libraryCLIFailure(command string, problem *failure) *failure {
	switch {
	case problem.Code == "asset_library_scope_required":
		problem.Message = "This device approval does not include the asset library. Run ifytv auth login and tick the asset library option."
	case problem.Code == "workflows_scope_required":
		problem.Message = "This device approval does not include workflows. Run ifytv auth login and tick the workflows option."
	case problem.Code == "share_scope_required":
		problem.Message = "Publishing and sharing need the separate sharing approval for this device."
	case problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error":
		problem.Code = "library_unavailable"
		problem.Message = "The site has not exposed this asset library or workflow route to devices."
	}
	return problem
}

// sendLibraryJSON sends one request and keeps the site's JSON reply as is.
func (c *client) sendLibraryJSON(ctx context.Context, method, path, contentType string, body io.Reader, accepted ...int) (json.RawMessage, *failure) {
	req, problem := c.request(ctx, method, path, body, true)
	if problem != nil {
		return nil, problem
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, problem := c.send(req)
	if problem != nil {
		return nil, problem
	}
	defer resp.Body.Close()
	if origin(resp.Request.URL) != origin(c.base) || resp.Request.Header.Get("Authorization") != req.Header.Get("Authorization") {
		return nil, fail("redirect_rejected", "The site redirected an authenticated API response to a different origin.")
	}
	if len(accepted) > 0 && !containsStatus(accepted, resp.StatusCode) {
		return nil, fail("invalid_response", "The site returned an unexpected success status.")
	}
	if resp.StatusCode == http.StatusNoContent {
		return json.RawMessage(`{"status":"deleted"}`), nil
	}
	var raw json.RawMessage
	if problem := readJSON(resp.Body, &raw); problem != nil {
		return nil, problem
	}
	if !jsonObject(raw) {
		return nil, fail("invalid_response", "The site did not return a JSON object.")
	}
	return raw, nil
}

func containsStatus(values []int, want int) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func jsonBody(v any) io.Reader {
	data, _ := json.Marshal(v)
	return bytes.NewReader(data)
}

func (c *client) libraryCLICommand(ctx context.Context, o options) (output, *failure) {
	var result output
	if o.project != "" {
		c.addCanvasLocation(&result, o.project, o.node)
	}
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	var raw json.RawMessage
	var problem *failure
	if strings.HasPrefix(o.command, "workflow ") {
		return c.workflowCLICommand(ctx, o, result)
	}
	l := o.lib
	asset := "/api/v1/cli/assets/" + o.asset
	folderID := func(v string) string {
		if v == "root" {
			return ""
		}
		return strings.ToLower(v)
	}
	switch o.command {
	case "assets list":
		q := url.Values{"scope": {l.scope}, "limit": {strconv.Itoa(l.limit)}}
		if l.offset > 0 {
			q.Set("offset", strconv.Itoa(l.offset))
		}
		if o.workspace != "" {
			q.Set("workspace_id", o.workspace)
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodGet, "/api/v1/cli/assets?"+q.Encode(), "", nil, http.StatusOK)
	case "assets upload":
		return c.uploadLibraryAsset(ctx, o, result)
	case "assets update":
		patch := map[string]any{}
		if l.title != "" {
			patch["title"] = l.title
		}
		if l.tagsSet {
			patch["tags"] = l.tags
		}
		if l.folderSet {
			patch["folder_id"] = folderID(l.folder)
		}
		if l.visibility != "" {
			patch["visibility"] = l.visibility
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPatch, asset, "application/json", jsonBody(patch), http.StatusOK)
	case "assets delete":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodDelete, asset, "", nil, http.StatusOK)
	case "assets copy":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, asset+"/copy", "", nil, http.StatusOK, http.StatusCreated)
	case "assets download":
		return c.downloadLibraryFile(ctx, result, asset+"/download", o.out)
	case "assets folders":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodGet, "/api/v1/cli/asset-folders", "", nil, http.StatusOK)
	case "assets folder-create":
		body := map[string]any{"name": l.name}
		if l.parentSet && l.parent != "root" {
			body["parent_id"] = folderID(l.parent)
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, "/api/v1/cli/asset-folders", "application/json", jsonBody(body), http.StatusCreated)
	case "assets folder-update":
		body := map[string]any{}
		if l.name != "" {
			body["name"] = l.name
		}
		if l.parentSet {
			if l.parent == "root" {
				body["parent_id"] = nil
			} else {
				body["parent_id"] = folderID(l.parent)
			}
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPatch, "/api/v1/cli/asset-folders/"+folderID(l.folder), "application/json", jsonBody(body), http.StatusOK)
	case "assets folder-delete":
		raw, problem = c.sendLibraryJSON(ctx, http.MethodDelete, "/api/v1/cli/asset-folders/"+folderID(l.folder), "", nil, http.StatusOK)
	case "assets save":
		body := map[string]any{"title": l.title, "tags": l.tags}
		if l.folderSet {
			body["folder_id"] = folderID(l.folder)
		}
		raw, problem = c.sendLibraryJSON(ctx, http.MethodPost, "/api/v1/cli/projects/"+o.project+"/assets/"+o.asset+"/library", "application/json", jsonBody(body), http.StatusOK, http.StatusCreated)
	case "assets insert":
		return c.insertLibraryAsset(ctx, o, result)
	}
	if problem != nil {
		c.addProjectConsent(&result, problem)
		return result, libraryCLIFailure(o.command, problem)
	}
	result.AssetLibrary, result.Status = raw, "succeeded"
	return result, nil
}

type libraryUploadReader struct {
	ctx context.Context
	io.Reader
}

func (r libraryUploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func (c *client) uploadLibraryAsset(ctx context.Context, o options, result output) (output, *failure) {
	mimeType := extensionMIME[strings.ToLower(filepath.Ext(o.file))]
	if strings.EqualFold(filepath.Ext(o.file), ".txt") {
		mimeType = "text/plain"
	}
	limit := int64(maxProductionImageBytes)
	switch kind, _, _ := strings.Cut(mimeType, "/"); kind {
	case "image", "text":
	case "audio":
		limit = maxProductionSpeechBytes
	case "video":
		limit = maxProductionVideoBytes
	default:
		return result, fail("invalid_reference", "Choose a JPEG, PNG, WebP, MP3, M4A, AAC, OGG, WAV, MP4, MOV or TXT file.")
	}
	file, err := os.Open(o.file)
	if err != nil {
		return result, fail("invalid_reference", "Cannot open the file to upload.")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > limit {
		return result, fail("invalid_reference", "Choose a non-empty regular file within the upload size limit.")
	}
	// Hash and send the same snapshot so a source file edit cannot make the
	// deduplication key refer to different bytes than the server receives.
	snapshot, err := createStateTemp(os.TempDir())
	if err != nil {
		return result, fail("upload_unreadable", "Cannot create a private temporary file for the upload.")
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	digest := sha256.New()
	source := libraryUploadReader{ctx, io.LimitReader(file, info.Size()+1)}
	size, err := io.Copy(io.MultiWriter(snapshot, digest), source)
	if ctx.Err() != nil {
		return result, contextFailure(ctx)
	}
	if err != nil || size != info.Size() {
		return result, fail("upload_unreadable", "Cannot copy the complete file for upload. Check the file and available temporary space.")
	}
	if _, err := snapshot.Seek(0, io.SeekStart); err != nil {
		return result, fail("upload_unreadable", "Cannot read the temporary upload file.")
	}
	contentHash := hex.EncodeToString(digest.Sum(nil))
	lock, problem := lockState(ctx, "asset-uploads", c.runScope, contentHash)
	if problem != nil {
		return result, problem
	}
	defer lock.unlock()
	q := url.Values{"content_hash": {contentHash}}
	if o.lib.title != "" {
		q.Set("title", o.lib.title)
	}
	for _, tag := range o.lib.tags {
		q.Add("tag", tag)
	}
	if o.lib.folderSet && o.lib.folder != "root" {
		q.Set("folder_id", strings.ToLower(o.lib.folder))
	}
	path := "/api/v1/cli/assets?" + q.Encode()
	req, problem := c.request(ctx, http.MethodPost, path, io.LimitReader(snapshot, size), true)
	if problem != nil {
		return result, problem
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", mimeType)
	req.Header.Set("Accept", "application/json")
	resp, problem := c.send(req)
	if problem != nil {
		return result, libraryCLIFailure(o.command, problem)
	}
	defer resp.Body.Close()
	var raw json.RawMessage
	if origin(resp.Request.URL) != origin(c.base) {
		return result, fail("redirect_rejected", "The site redirected the upload to a different origin.")
	}
	if problem := readJSON(resp.Body, &raw); problem != nil {
		return result, problem
	}
	duplicate := resp.StatusCode == http.StatusOK
	result.AssetLibrary, result.Duplicate, result.Path, result.Bytes, result.Status = raw, &duplicate, o.file, size, "succeeded"
	return result, nil
}

func (c *client) downloadLibraryFile(ctx context.Context, result output, endpoint, destination string) (output, *failure) {
	path, _, problem := canvasAssetOutput(destination)
	if problem != nil {
		return result, problem
	}
	temp, err := createStateTemp(filepath.Dir(path))
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a private temporary file in the output directory.")
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	req, problem := c.request(ctx, http.MethodGet, endpoint, nil, true)
	if problem != nil {
		return result, problem
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, problem := c.send(req)
	if problem != nil {
		return result, libraryCLIFailure("download", problem)
	}
	defer resp.Body.Close()
	if origin(resp.Request.URL) != origin(c.base) {
		return result, fail("redirect_rejected", "The download did not come from the site.")
	}
	size := resp.ContentLength
	if size < 1 || size > maxDownloadBytes {
		return result, fail("invalid_download", "The site did not provide a complete file with a valid Content-Length.")
	}
	n, err := io.Copy(temp, io.LimitReader(resp.Body, size+1))
	if ctx.Err() != nil {
		return result, contextFailure(ctx)
	}
	if err != nil || n != size {
		return result, fail("download_incomplete", "Could not save the complete file.")
	}
	if syncErr, closeErr := temp.Sync(), temp.Close(); syncErr != nil || closeErr != nil {
		return result, fail("output_unwritable", "Cannot save the file in the output directory.")
	}
	if err := fileops.Publish(temp.Name(), path, false); err != nil {
		if errors.Is(err, os.ErrExist) {
			return result, outputExists()
		}
		return result, fail("output_unwritable", "Cannot publish the file in the output directory.")
	}
	result.Path, result.Bytes, result.Status = path, n, "succeeded"
	return result, nil
}

// insertLibraryAsset links one of the account's library assets to the project
// and attaches it to an existing card in one canvas operation batch.
func (c *client) insertLibraryAsset(ctx context.Context, o options, result output) (output, *failure) {
	project := "/api/v1/cli/projects/" + o.project
	raw, problem := c.sendLibraryJSON(ctx, http.MethodPost, project+"/library-assets", "application/json",
		jsonBody(map[string]string{"asset_id": o.asset}), http.StatusOK)
	if problem != nil {
		c.addProjectConsent(&result, problem)
		return result, libraryCLIFailure(o.command, problem)
	}
	var link struct {
		AssetID string `json:"asset_id"`
	}
	if json.Unmarshal(raw, &link) != nil || !strings.EqualFold(link.AssetID, o.asset) {
		return result, invalidCanvasAgentReply()
	}
	ops := []map[string]any{{"op_id": "attach", "type": "asset.attach", "node_id": o.node, "asset_id": o.asset}}
	receipt, problem := c.postCanvasBatch(ctx, project, o.revision, o.production.requestID, ops)
	if problem != nil {
		return c.canvasFailureResult(result, problem)
	}
	result.AssetLibrary, result.CanvasEdit, result.RequestID, result.Status = raw, receipt, o.production.requestID, "succeeded"
	return result, nil
}

func (c *client) canvasFailureResult(result output, problem *failure) (output, *failure) {
	return result, c.canvasAgentFailure(&result, problem)
}

// postCanvasBatch applies one operation batch under an idempotency key.
func (c *client) postCanvasBatch(ctx context.Context, project string, revision uint64, key string, ops []map[string]any) (*canvasAgentReceipt, *failure) {
	body, _ := json.Marshal(map[string]any{"contract": canvasAgentContract, "expected_revision": revision, "operations": ops})
	var receipt canvasAgentReceipt
	if problem := c.json(ctx, http.MethodPost, project+"/operations", body, key, true, &receipt, http.StatusOK, http.StatusCreated); problem != nil {
		return nil, problem
	}
	if !strings.EqualFold(receipt.OperationID, key) || receipt.Revision == 0 || len(receipt.Results) != len(ops) {
		return nil, invalidCanvasAgentReply()
	}
	return &receipt, nil
}
