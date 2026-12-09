package ifytvcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Canvas management commands that fit the existing device opt-ins: copy
// (workspace management), folders (workspace management), move, cover,
// template and version snapshots (canvas edit), transfer and the trash
// (canvas management), and reads under the project grant.

type canvasManageOptions struct {
	name, folderID, itemID, pinned, template, versionID, commentID string
	root, automatic                                                bool
	limit                                                          int
}

var canvasManageCommands = map[string]bool{
	"canvas copy": true, "canvas transfer": true, "canvas pin": true, "canvas move": true,
	"canvas folders": true, "canvas folder-create": true, "canvas folder-rename": true, "canvas folder-delete": true,
	"canvas cover": true, "canvas template": true, "canvas trash-list": true, "canvas restore-trash": true,
	"canvas version": true, "canvas version-create": true, "canvas comment-delete": true, "canvas history": true,
}

func isCanvasManageCommand(command string) bool { return canvasManageCommands[command] }

// canvasManageProjectless commands act on a workspace or folder, not one project.
func canvasManageProjectless(command string) bool {
	switch command {
	case "canvas folders", "canvas folder-create", "canvas folder-rename", "canvas folder-delete", "canvas trash-list":
		return true
	}
	return false
}

func addCanvasManageFlags(f *flag.FlagSet, o *options) {
	m := &o.manage
	p := &o.production
	f.Func("authorization-id", "", func(id string) error {
		if !validRunScope(id) || (o.authorizationID != "" && o.authorizationID != id) {
			return errors.New("invalid authorization ID")
		}
		o.authorizationID = id
		return nil
	})
	if !canvasManageProjectless(o.command) {
		f.Func("project", "", func(value string) error {
			if o.project != "" && value != o.project {
				return errors.New("conflicting projects")
			}
			o.project = value
			return nil
		})
	}
	workspace := func() {
		f.Func("workspace", "", func(id string) error {
			if !validUUID(id) || (o.workspace != "" && !strings.EqualFold(id, o.workspace)) {
				return errors.New("invalid workspace")
			}
			o.workspace = strings.ToLower(id)
			return nil
		})
	}
	boolean := func(name string, dst *string) {
		f.Func(name, "", func(value string) error {
			if value != "true" && value != "false" {
				return errors.New("use true or false")
			}
			*dst = value
			return nil
		})
	}
	switch o.command {
	case "canvas copy":
		workspace()
		f.StringVar(&m.name, "title", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
	case "canvas transfer":
		workspace()
		addRevisionFlag(f, o)
	case "canvas pin":
		boolean("pinned", &m.pinned)
	case "canvas move":
		f.StringVar(&m.folderID, "folder-id", "", "")
		f.BoolVar(&m.root, "root", false, "")
		addRevisionFlag(f, o)
	case "canvas folders", "canvas trash-list":
		workspace()
	case "canvas folder-create":
		workspace()
		f.StringVar(&m.name, "name", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
	case "canvas folder-rename", "canvas folder-delete":
		f.StringVar(&m.folderID, "folder-id", "", "")
		if o.command == "canvas folder-rename" {
			f.StringVar(&m.name, "name", "", "")
		}
	case "canvas cover":
		f.Func("node", "", func(value string) error {
			if !nodePattern.MatchString(value) || (o.node != "" && o.node != value) {
				return errors.New("invalid node ID")
			}
			o.node = value
			return nil
		})
		f.StringVar(&m.itemID, "item-id", "", "")
		f.BoolVar(&m.automatic, "automatic", false, "")
		f.StringVar(&p.requestID, "request-id", "", "")
		addRevisionFlag(f, o)
	case "canvas template":
		boolean("template", &m.template)
		f.StringVar(&p.requestID, "request-id", "", "")
		addRevisionFlag(f, o)
	case "canvas restore-trash":
		addRevisionFlag(f, o)
	case "canvas version":
		f.StringVar(&m.versionID, "version-id", "", "")
	case "canvas version-create":
		f.StringVar(&m.name, "name", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
	case "canvas comment-delete":
		f.StringVar(&m.commentID, "comment-id", "", "")
	case "canvas history":
		f.IntVar(&m.limit, "limit", 50, "")
	}
}

func validateCanvasManageOptions(o *options) *failure {
	m := &o.manage
	p := &o.production
	if o.authorizationID == "" {
		return fail("usage", "Supply --authorization-id ID from this browser approval.")
	}
	if p.requestID != "" && !validUUID(p.requestID) {
		return fail("usage", "Use a UUID for --request-id.")
	}
	p.requestID = strings.ToLower(p.requestID)
	for _, id := range []*string{&m.folderID, &m.versionID, &m.commentID} {
		*id = strings.ToLower(*id)
	}
	if !canvasManageProjectless(o.command) {
		project, problem := projectTarget(o.project)
		if problem != nil {
			return problem
		}
		o.project = project
	}
	m.name = strings.TrimSpace(m.name)
	switch o.command {
	case "canvas copy":
		if p.requestID == "" || (m.name != "" && !validProductionText(m.name, 512)) {
			return fail("usage", "Canvas copy requires --request-id UUID and accepts --workspace UUID and --title TEXT.")
		}
	case "canvas transfer":
		if o.workspace == "" || o.revision == 0 {
			return fail("usage", "Canvas transfer requires --workspace UUID and --revision N.")
		}
	case "canvas pin":
		if m.pinned == "" {
			return fail("usage", "Canvas pin requires --pinned true|false.")
		}
	case "canvas move":
		if o.revision == 0 || m.root == (m.folderID != "") || (m.folderID != "" && !validUUID(m.folderID)) {
			return fail("usage", "Canvas move requires --revision N and exactly one of --folder-id UUID or --root.")
		}
	case "canvas folders":
		if o.workspace == "" {
			return fail("usage", "Canvas folders requires --workspace UUID.")
		}
	case "canvas folder-create":
		if o.workspace == "" || p.requestID == "" || !validProductionText(m.name, 512) {
			return fail("usage", "Canvas folder-create requires --workspace UUID, --name TEXT and --request-id UUID.")
		}
	case "canvas folder-rename", "canvas folder-delete":
		if !validUUID(m.folderID) || (o.command == "canvas folder-rename" && !validProductionText(m.name, 512)) {
			return fail("usage", "Folder changes require --folder-id UUID; rename also requires --name TEXT.")
		}
	case "canvas cover":
		if o.revision == 0 || p.requestID == "" || m.automatic == (o.node != "") || (m.itemID != "" && (o.node == "" || !nodePattern.MatchString(m.itemID))) {
			return fail("usage", "Canvas cover requires --revision N, --request-id UUID and either --node ID [--item-id ID] or --automatic.")
		}
	case "canvas template":
		if o.revision == 0 || p.requestID == "" || m.template == "" {
			return fail("usage", "Canvas template requires --template true|false, --revision N and --request-id UUID.")
		}
	case "canvas restore-trash":
		if o.revision == 0 {
			return fail("usage", "Canvas restore-trash requires --revision N from canvas trash-list.")
		}
	case "canvas version":
		if !validUUID(m.versionID) {
			return fail("usage", "Canvas version requires --version-id UUID.")
		}
	case "canvas version-create":
		if p.requestID == "" || len(m.name) > 160 || !utf8.ValidString(m.name) || (m.name != "" && !validProductionText(m.name, 160)) {
			return fail("usage", "Canvas version-create requires --request-id UUID and accepts a --name of up to 160 bytes.")
		}
	case "canvas comment-delete":
		if !validUUID(m.commentID) {
			return fail("usage", "Canvas comment-delete requires --comment-id UUID.")
		}
	case "canvas history":
		if m.limit < 1 || m.limit > 200 {
			return fail("usage", "Use a --limit between 1 and 200.")
		}
	}
	return nil
}

type canvasManageCopy struct {
	ProjectID       string `json:"project_id"`
	SourceProjectID string `json:"source_project_id"`
	WorkspaceID     string `json:"workspace_id"`
	WorkspaceKind   string `json:"workspace_kind"`
	Title           string `json:"title"`
	Duplicate       bool   `json:"duplicate"`
}

type canvasManagePlacement struct {
	ProjectID   string  `json:"project_id"`
	WorkspaceID string  `json:"workspace_id"`
	FolderID    *string `json:"folder_id"`
	Title       string  `json:"title"`
	Revision    uint64  `json:"revision"`
}

type canvasManagePin struct {
	ProjectID string `json:"project_id"`
	Pinned    bool   `json:"pinned"`
}

type canvasManageFolder struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	Name        string    `json:"name"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Duplicate   bool      `json:"duplicate,omitempty"`
}

type canvasManageTrashItem struct {
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	Title       string    `json:"title"`
	Revision    uint64    `json:"revision"`
	DeletedAt   time.Time `json:"deleted_at"`
}

type canvasManageTrash struct {
	Items     []canvasManageTrashItem `json:"items"`
	Truncated bool                    `json:"truncated"`
}

type canvasManageVersion struct {
	canvasAgentVersion
	Duplicate bool `json:"duplicate,omitempty"`
}

type canvasManageGeneration struct {
	GenerationID string    `json:"generation_id"`
	NodeID       string    `json:"node_id"`
	Kind         string    `json:"kind"`
	Status       string    `json:"status"`
	TaskID       string    `json:"task_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type canvasManageHistoryRecord struct {
	ID        string          `json:"id"`
	Data      json.RawMessage `json:"data"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type canvasManageHistory struct {
	ProjectID   string                      `json:"project_id"`
	Generations []canvasManageGeneration    `json:"generations"`
	Records     []canvasManageHistoryRecord `json:"records"`
}

type canvasManageDeleted struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type canvasManageResult struct {
	Copy      *canvasManageCopy      `json:"copy,omitempty"`
	Placement *canvasManagePlacement `json:"placement,omitempty"`
	Pin       *canvasManagePin       `json:"pin,omitempty"`
	Folders   []canvasManageFolder   `json:"folders,omitempty"`
	Folder    *canvasManageFolder    `json:"folder,omitempty"`
	Trash     *canvasManageTrash     `json:"trash,omitempty"`
	Version   *canvasManageVersion   `json:"version,omitempty"`
	History   *canvasManageHistory   `json:"history,omitempty"`
	Deleted   *canvasManageDeleted   `json:"deleted,omitempty"`
}

func validCanvasManageFolder(f canvasManageFolder, workspace string) bool {
	return validUUID(f.ID) && validUUID(f.WorkspaceID) && (workspace == "" || strings.EqualFold(f.WorkspaceID, workspace)) &&
		f.Name != "" && len(f.Name) <= 2048
}

func (c *client) canvasManageCommand(ctx context.Context, o options) (output, *failure) {
	m := o.manage
	p := o.production
	result := output{RequestID: p.requestID}
	if !canvasManageProjectless(o.command) {
		c.addCanvasLocation(&result, o.project, o.node)
	}
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	project := "/api/v1/cli/projects/" + o.project
	manage := &canvasManageResult{}
	call := func(method, path string, body any, key string, dst any, status ...int) *failure {
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		if problem := c.json(ctx, method, path, payload, key, true, dst, status...); problem != nil {
			return c.canvasAgentFailure(&result, problem)
		}
		return nil
	}
	done := func() (output, *failure) {
		result.CanvasManage = manage
		switch o.command {
		case "canvas folders", "canvas trash-list", "canvas version", "canvas history":
		default:
			result.Status = "succeeded"
		}
		return result, nil
	}
	type revisionBody struct {
		Contract         string `json:"contract"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	revision := revisionBody{canvasAgentContract, o.revision}
	placement := func(out *canvasManagePlacement) *failure {
		if !strings.EqualFold(out.ProjectID, o.project) || !validUUID(out.WorkspaceID) || out.Revision <= o.revision ||
			(out.FolderID != nil && !validUUID(*out.FolderID)) || len(out.Title) > 2048 {
			return invalidCanvasAgentReply()
		}
		out.ProjectID, out.WorkspaceID = o.project, strings.ToLower(out.WorkspaceID)
		manage.Placement = out
		return nil
	}

	switch o.command {
	case "canvas copy":
		var out canvasManageCopy
		body := struct {
			WorkspaceID string `json:"workspace_id,omitempty"`
			Title       string `json:"title,omitempty"`
		}{o.workspace, m.name}
		if problem := call(http.MethodPost, project+"/copy", body, p.requestID, &out, http.StatusCreated, http.StatusOK); problem != nil {
			return result, problem
		}
		out.ProjectID, out.WorkspaceID = strings.ToLower(out.ProjectID), strings.ToLower(out.WorkspaceID)
		if !validUUID(out.ProjectID) || out.ProjectID == o.project || !strings.EqualFold(out.SourceProjectID, o.project) ||
			!validUUID(out.WorkspaceID) || (o.workspace != "" && out.WorkspaceID != o.workspace) ||
			(out.WorkspaceKind != "team" && out.WorkspaceKind != "personal") || out.Title == "" || len(out.Title) > 2048 {
			return result, invalidCanvasAgentReply()
		}
		out.SourceProjectID = o.project
		manage.Copy = &out
		result.ProjectID, result.WorkspaceID, result.WorkspaceKind = out.ProjectID, out.WorkspaceID, out.WorkspaceKind
		c.addCanvasLocation(&result, out.ProjectID, "")
		return done()
	case "canvas transfer":
		var out canvasManagePlacement
		body := struct {
			revisionBody
			WorkspaceID string `json:"workspace_id"`
		}{revision, o.workspace}
		if problem := call(http.MethodPost, project+"/transfer", body, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if problem := placement(&out); problem != nil {
			return result, problem
		}
		if out.WorkspaceID != o.workspace || out.FolderID != nil {
			return result, invalidCanvasAgentReply()
		}
		return done()
	case "canvas move":
		var folder *string
		if !m.root {
			folder = &m.folderID
		}
		body := struct {
			revisionBody
			FolderID *string `json:"folder_id"`
		}{revision, folder}
		var out canvasManagePlacement
		if problem := call(http.MethodPut, project+"/folder", body, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if problem := placement(&out); problem != nil {
			return result, problem
		}
		if (folder == nil) != (out.FolderID == nil) || (folder != nil && !strings.EqualFold(*out.FolderID, *folder)) {
			return result, invalidCanvasAgentReply()
		}
		return done()
	case "canvas pin":
		pinned := m.pinned == "true"
		var out canvasManagePin
		if problem := call(http.MethodPut, project+"/pin", struct {
			Pinned bool `json:"pinned"`
		}{pinned}, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.ProjectID, o.project) || out.Pinned != pinned {
			return result, invalidCanvasAgentReply()
		}
		out.ProjectID = o.project
		manage.Pin = &out
		return done()
	case "canvas folders":
		var out struct {
			Folders []canvasManageFolder `json:"folders"`
		}
		if problem := call(http.MethodGet, "/api/v1/cli/folders?"+url.Values{"workspace_id": {o.workspace}}.Encode(), nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if out.Folders == nil {
			return result, invalidCanvasAgentReply()
		}
		for _, f := range out.Folders {
			if !validCanvasManageFolder(f, o.workspace) {
				return result, invalidCanvasAgentReply()
			}
		}
		manage.Folders = out.Folders
		return done()
	case "canvas folder-create", "canvas folder-rename":
		var out canvasManageFolder
		var problem *failure
		if o.command == "canvas folder-create" {
			problem = call(http.MethodPost, "/api/v1/cli/folders", struct {
				WorkspaceID string `json:"workspace_id"`
				Name        string `json:"name"`
			}{o.workspace, m.name}, p.requestID, &out, http.StatusCreated, http.StatusOK)
		} else {
			problem = call(http.MethodPatch, "/api/v1/cli/folders/"+m.folderID, struct {
				Name string `json:"name"`
			}{m.name}, "", &out, http.StatusOK)
		}
		if problem != nil {
			return result, problem
		}
		want := m.folderID
		if o.command == "canvas folder-create" {
			want = p.requestID
		}
		if !validCanvasManageFolder(out, o.workspace) || !strings.EqualFold(out.ID, want) || out.Name != m.name {
			return result, invalidCanvasAgentReply()
		}
		manage.Folder = &out
		return done()
	case "canvas folder-delete":
		var out struct {
			FolderID string `json:"folder_id"`
			Deleted  bool   `json:"deleted"`
		}
		if problem := call(http.MethodDelete, "/api/v1/cli/folders/"+m.folderID, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.FolderID, m.folderID) || !out.Deleted {
			return result, invalidCanvasAgentReply()
		}
		manage.Deleted = &canvasManageDeleted{Kind: "folder", ID: m.folderID}
		return done()
	case "canvas cover", "canvas template":
		var op map[string]any
		if o.command == "canvas cover" {
			op = map[string]any{"op_id": "cover", "type": "project.cover"}
			if o.node != "" {
				op["node_id"] = o.node
			}
			if m.itemID != "" {
				op["item_id"] = m.itemID
			}
		} else {
			op = map[string]any{"op_id": "template", "type": "project.template", "template": m.template == "true"}
		}
		body := struct {
			revisionBody
			Operations []map[string]any `json:"operations"`
		}{revision, []map[string]any{op}}
		var receipt canvasAgentReceipt
		if problem := call(http.MethodPost, project+"/operations", body, p.requestID, &receipt, http.StatusOK, http.StatusCreated); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(receipt.ProjectID, o.project) || !strings.EqualFold(receipt.OperationID, p.requestID) ||
			receipt.Revision < o.revision || len(receipt.Results) != 1 || receipt.Results[0].OpID != op["op_id"] ||
			receipt.Results[0].AffectedIDs == nil || (receipt.RequestSHA256 != "" && !validHash(receipt.RequestSHA256)) {
			return result, invalidCanvasAgentReply()
		}
		receipt.ProjectID, receipt.OperationID = o.project, p.requestID
		result.CanvasEdit, result.Status = &receipt, "succeeded"
		return result, nil
	case "canvas trash-list":
		path := "/api/v1/cli/trash"
		if o.workspace != "" {
			path += "?" + url.Values{"workspace_id": {o.workspace}}.Encode()
		}
		var out canvasManageTrash
		if problem := call(http.MethodGet, path, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if out.Items == nil {
			return result, invalidCanvasAgentReply()
		}
		for i := range out.Items {
			item := &out.Items[i]
			item.ProjectID, item.WorkspaceID = strings.ToLower(item.ProjectID), strings.ToLower(item.WorkspaceID)
			if !validUUID(item.ProjectID) || !validUUID(item.WorkspaceID) || item.Revision == 0 || item.DeletedAt.IsZero() ||
				(o.workspace != "" && item.WorkspaceID != o.workspace) || len(item.Title) > 2048 {
				return result, invalidCanvasAgentReply()
			}
		}
		manage.Trash = &out
		return done()
	case "canvas restore-trash":
		var change canvasAgentProjectChange
		if problem := call(http.MethodPost, project+"/trash/restore", revision, "", &change, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(change.ProjectID, o.project) || change.Revision <= o.revision || change.Trashed || len(change.Title) > 2048 {
			return result, invalidCanvasAgentReply()
		}
		change.ProjectID = o.project
		result.CanvasProject, result.Status = &change, "succeeded"
		return result, nil
	case "canvas version", "canvas version-create":
		var out canvasManageVersion
		var problem *failure
		want := m.versionID
		if o.command == "canvas version" {
			problem = call(http.MethodGet, project+"/versions/"+m.versionID, nil, "", &out, http.StatusOK)
		} else {
			want = p.requestID
			problem = call(http.MethodPost, project+"/versions", struct {
				Name string `json:"name"`
			}{m.name}, p.requestID, &out, http.StatusCreated, http.StatusOK)
		}
		if problem != nil {
			return result, problem
		}
		v := &out.canvasAgentVersion
		v.ID, v.ProjectID = strings.ToLower(v.ID), strings.ToLower(v.ProjectID)
		if v.ID != want || v.ProjectID != o.project || v.Revision == 0 || v.NodeCount < 0 || v.ConnectionCount < 0 ||
			len(v.Name) > 512 || len(v.CreatorName) > 512 || (m.name != "" && o.command == "canvas version-create" && v.Name != m.name) {
			return result, invalidCanvasAgentReply()
		}
		manage.Version = &out
		return done()
	case "canvas comment-delete":
		var out struct {
			CommentID string `json:"comment_id"`
			Deleted   bool   `json:"deleted"`
		}
		if problem := call(http.MethodDelete, project+"/comments/"+m.commentID, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.CommentID, m.commentID) || !out.Deleted {
			return result, invalidCanvasAgentReply()
		}
		manage.Deleted = &canvasManageDeleted{Kind: "comment", ID: m.commentID}
		return done()
	case "canvas history":
		var out canvasManageHistory
		path := project + "/generations?" + url.Values{"limit": {strconv.Itoa(m.limit)}}.Encode()
		if problem := call(http.MethodGet, path, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.ProjectID, o.project) || out.Generations == nil || out.Records == nil ||
			len(out.Generations) > m.limit || len(out.Records) > m.limit {
			return result, invalidCanvasAgentReply()
		}
		for _, g := range out.Generations {
			if !validProductionID(g.GenerationID) || !validProductionID(g.NodeID) || safeCode(g.Status) != g.Status {
				return result, invalidCanvasAgentReply()
			}
		}
		for _, rec := range out.Records {
			if !validProductionID(rec.ID) || !jsonObject(rec.Data) {
				return result, invalidCanvasAgentReply()
			}
		}
		out.ProjectID = o.project
		manage.History = &out
		return done()
	}
	return result, fail("usage", "Unknown command. See ifytv --help.")
}
