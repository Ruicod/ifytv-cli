package ifytvcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Commands behind the site's canvas_share and canvas_purge device opt-ins.
// Each one changes who can see a canvas, publishes outside the site or
// deletes permanently, so the Skill requires explicit confirmation first.

type canvasShareOptions struct {
	visibility, role, shareID, token, title, confirmTitle string
	assetID, desc, allowCopy, allowDownload               string
	userID, publishID                                     uint64
	expiresInDays, douyinVisibility                       int
	expiresSet                                            bool
}

var shareTokenPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func isCanvasShareCommand(command string) bool {
	switch command {
	case "canvas visibility", "canvas members", "canvas member-add", "canvas member-remove",
		"canvas shares", "canvas share-create", "canvas share-update", "canvas share-revoke", "canvas share-copy",
		"canvas purge", "canvas douyin-publish", "canvas douyin-status":
		return true
	}
	return false
}

func addCanvasShareFlags(f *flag.FlagSet, o *options) {
	s := &o.share
	bool3 := func(name string, dst *string) {
		f.Func(name, "", func(value string) error {
			if value != "true" && value != "false" {
				return errors.New("use true or false")
			}
			*dst = value
			return nil
		})
	}
	uintFlag := func(name string, dst *uint64) {
		f.Func(name, "", func(value string) error {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil || n == 0 {
				return errors.New("invalid ID")
			}
			*dst = n
			return nil
		})
	}
	expires := func() {
		f.Func("expires-days", "", func(value string) error {
			n, err := strconv.Atoi(value)
			if err != nil || (n != 0 && n != 7 && n != 30) {
				return errors.New("use 0, 7 or 30")
			}
			s.expiresInDays, s.expiresSet = n, true
			return nil
		})
	}
	switch o.command {
	case "canvas visibility":
		f.StringVar(&s.visibility, "visibility", "", "")
	case "canvas member-add":
		uintFlag("user-id", &s.userID)
		f.StringVar(&s.role, "role", "", "")
	case "canvas member-remove":
		uintFlag("user-id", &s.userID)
	case "canvas share-create":
		bool3("allow-copy", &s.allowCopy)
		expires()
	case "canvas share-update":
		f.StringVar(&s.shareID, "share-id", "", "")
		bool3("allow-copy", &s.allowCopy)
		expires()
	case "canvas share-revoke":
		f.StringVar(&s.shareID, "share-id", "", "")
	case "canvas share-copy":
		f.StringVar(&s.token, "token", "", "")
		f.StringVar(&s.title, "title", "", "")
		f.StringVar(&o.workspace, "workspace", "", "")
		f.StringVar(&o.production.requestID, "request-id", "", "")
	case "canvas purge":
		f.StringVar(&s.confirmTitle, "confirm-title", "", "")
		addRevisionFlag(f, o)
	case "canvas douyin-publish":
		f.StringVar(&o.production.requestID, "request-id", "", "")
		f.StringVar(&s.assetID, "asset", "", "")
		f.StringVar(&s.title, "title", "", "")
		f.StringVar(&s.desc, "desc", "", "")
		f.IntVar(&s.douyinVisibility, "visibility", 1, "")
		bool3("allow-download", &s.allowDownload)
	case "canvas douyin-status":
		f.StringVar(&o.production.requestID, "request-id", "", "")
		uintFlag("publish-id", &s.publishID)
	}
}

// shareTokenFrom accepts the bare token or a share link ending in /canvas/share/TOKEN.
func shareTokenFrom(value string) string {
	value = strings.TrimSpace(value)
	if i := strings.LastIndex(value, "/canvas/share/"); i >= 0 {
		value = strings.TrimSuffix(value[i+len("/canvas/share/"):], "/")
	}
	return value
}

func validateCanvasShareOptions(o *options) *failure {
	s := &o.share
	if o.command == "canvas share-copy" {
		s.token = shareTokenFrom(s.token)
		o.production.requestID = strings.ToLower(o.production.requestID)
		s.title = strings.TrimSpace(s.title)
		if !shareTokenPattern.MatchString(s.token) || !validUUID(o.production.requestID) ||
			(o.workspace != "" && o.workspace != personalWorkspaceKind && !validUUID(o.workspace)) ||
			(s.title != "" && !validProductionText(s.title, 160)) {
			return fail("usage", "Canvas share-copy requires --token TOKEN|LINK and --request-id UUID, with optional --workspace personal|TEAM_UUID and --title TEXT.")
		}
		o.workspace = strings.ToLower(o.workspace)
		return nil
	}
	project, problem := projectTarget(o.project)
	if problem != nil {
		return problem
	}
	o.project = project
	switch o.command {
	case "canvas visibility":
		if s.visibility != "public" && s.visibility != "private" {
			return fail("usage", "Canvas visibility requires --visibility public|private.")
		}
	case "canvas member-add":
		if s.userID == 0 || (s.role != "editor" && s.role != "viewer") {
			return fail("usage", "Canvas member-add requires --user-id N from canvas members and --role editor|viewer.")
		}
	case "canvas member-remove":
		if s.userID == 0 {
			return fail("usage", "Canvas member-remove requires --user-id N.")
		}
	case "canvas share-create":
		if s.allowCopy == "" || !s.expiresSet {
			return fail("usage", "Canvas share-create requires --allow-copy true|false and --expires-days 0|7|30.")
		}
	case "canvas share-update", "canvas share-revoke":
		s.shareID = strings.ToLower(s.shareID)
		if !validUUID(s.shareID) || (o.command == "canvas share-update" && s.allowCopy == "" && !s.expiresSet) {
			return fail("usage", "Use --share-id UUID from canvas shares; share-update also needs --allow-copy or --expires-days.")
		}
	case "canvas purge":
		if o.revision == 0 || strings.TrimSpace(s.confirmTitle) == "" || !validProductionText(s.confirmTitle, 512) {
			return fail("usage", "Canvas purge requires --revision N from canvas trash and --confirm-title matching the canvas title exactly.")
		}
	case "canvas douyin-publish":
		s.assetID = strings.ToLower(s.assetID)
		s.title, s.desc = strings.TrimSpace(s.title), strings.TrimSpace(s.desc)
		o.production.requestID = strings.ToLower(o.production.requestID)
		if !validUUID(o.production.requestID) || !validUUID(s.assetID) || s.title == "" || len([]rune(s.title)) > 20 || !validProductionText(s.title, 256) ||
			(s.desc != "" && !validProductionText(s.desc, 8192)) || s.douyinVisibility < 0 || s.douyinVisibility > 2 {
			return fail("usage", "Canvas douyin-publish requires --request-id UUID, --asset UUID and --title of 1-20 characters. Keep the request ID to recover the publication.")
		}
	case "canvas douyin-status":
		o.production.requestID = strings.ToLower(o.production.requestID)
		if (s.publishID == 0) == (o.production.requestID == "") || (o.production.requestID != "" && !validUUID(o.production.requestID)) {
			return fail("usage", "Canvas douyin-status requires exactly one of --publish-id N or --request-id UUID.")
		}
	}
	return nil
}

type canvasMember struct {
	UserID        uint64    `json:"user_id"`
	Username      string    `json:"username"`
	DisplayName   string    `json:"display_name"`
	Role          string    `json:"role"`
	WorkspaceRole string    `json:"workspace_role"`
	CreatedAt     time.Time `json:"created_at"`
}

type canvasMembers struct {
	Visibility       string         `json:"visibility"`
	CanManage        bool           `json:"can_manage"`
	CreatedBy        uint64         `json:"created_by"`
	Members          []canvasMember `json:"members"`
	AvailableMembers []canvasMember `json:"available_members"`
}

type canvasShare struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	ProjectTitle string     `json:"project_title,omitempty"`
	AllowCopy    bool       `json:"allow_copy"`
	ExpiresAt    *time.Time `json:"expires_at"`
	ViewCount    int64      `json:"view_count"`
	RevokedAt    *time.Time `json:"revoked_at"`
	CreatedAt    time.Time  `json:"created_at"`
	SharePath    string     `json:"share_path,omitempty"`
	ShareURL     string     `json:"share_url,omitempty"`
}

type canvasDouyinPublish struct {
	PublishID     uint64 `json:"publish_id"`
	ProjectID     string `json:"project_id"`
	Status        string `json:"status"`
	Title         string `json:"title"`
	Visibility    int    `json:"visibility"`
	AllowDownload bool   `json:"allow_download"`
	ItemID        string `json:"item_id,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
}

func validShare(s *canvasShare, project string) bool {
	s.ID, s.ProjectID = strings.ToLower(s.ID), strings.ToLower(s.ProjectID)
	return validUUID(s.ID) && (project == "" || s.ProjectID == project) && len(s.ProjectTitle) <= 2048 && s.ViewCount >= 0
}

func (c *client) canvasShareCommand(ctx context.Context, o options) (output, *failure) {
	s := o.share
	result := output{RequestID: o.production.requestID}
	if o.project != "" {
		c.addCanvasLocation(&result, o.project, "")
	}
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	project := "/api/v1/cli/projects/" + o.project
	call := func(method, path string, payload any, key string, target any, status ...int) *failure {
		var body []byte
		if payload != nil {
			body, _ = json.Marshal(payload)
		}
		if problem := c.json(ctx, method, path, body, key, true, target, status...); problem != nil {
			return c.canvasAgentFailure(&result, problem)
		}
		return nil
	}
	switch o.command {
	case "canvas members":
		var out canvasMembers
		if problem := call(http.MethodGet, project+"/members", nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if out.Members == nil || out.AvailableMembers == nil || (out.Visibility != "public" && out.Visibility != "private") {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasShare = out
	case "canvas member-add":
		var out canvasMember
		if problem := call(http.MethodPost, project+"/members", map[string]any{"user_id": s.userID, "role": s.role}, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if out.UserID != s.userID || out.Role != s.role {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasShare, result.Status = out, "succeeded"
	case "canvas member-remove":
		var out struct {
			Removed bool `json:"removed"`
		}
		if problem := call(http.MethodDelete, project+"/members/"+strconv.FormatUint(s.userID, 10), nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !out.Removed {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasShare, result.Status = map[string]any{"user_id": s.userID, "removed": true}, "succeeded"
	case "canvas visibility":
		var out struct {
			ProjectID  string `json:"project_id"`
			Visibility string `json:"visibility"`
		}
		if problem := call(http.MethodPatch, project+"/visibility", map[string]string{"visibility": s.visibility}, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.ProjectID, o.project) || out.Visibility != s.visibility {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasShare, result.Status = out, "succeeded"
	case "canvas shares":
		var out struct {
			Shares []canvasShare `json:"shares"`
		}
		if problem := call(http.MethodGet, project+"/shares", nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if out.Shares == nil {
			return result, invalidCanvasAgentReply()
		}
		for i := range out.Shares {
			if !validShare(&out.Shares[i], o.project) {
				return result, invalidCanvasAgentReply()
			}
			out.Shares[i].SharePath = "" // Links are only shown once, on creation.
		}
		result.CanvasShare = out
	case "canvas share-create", "canvas share-update":
		payload := map[string]any{}
		if s.allowCopy != "" {
			payload["allow_copy"] = s.allowCopy == "true"
		}
		if s.expiresSet {
			payload["expires_in_days"] = s.expiresInDays
		}
		var out canvasShare
		var problem *failure
		if o.command == "canvas share-create" {
			problem = call(http.MethodPost, project+"/shares", payload, "", &out, http.StatusCreated)
		} else {
			problem = call(http.MethodPatch, project+"/shares/"+s.shareID, payload, "", &out, http.StatusOK)
		}
		if problem != nil {
			return result, problem
		}
		if !validShare(&out, o.project) || (s.allowCopy != "" && out.AllowCopy != (s.allowCopy == "true")) ||
			(o.command == "canvas share-update" && out.ID != s.shareID) {
			return result, invalidCanvasAgentReply()
		}
		if o.command == "canvas share-create" {
			token := strings.TrimPrefix(out.SharePath, "/canvas/share/")
			if !shareTokenPattern.MatchString(token) {
				return result, invalidCanvasAgentReply()
			}
			out.ShareURL = c.base.String() + out.SharePath
		} else {
			out.SharePath = ""
		}
		result.CanvasShare, result.Status = out, "succeeded"
	case "canvas share-revoke":
		var out struct {
			Revoked bool `json:"revoked"`
		}
		if problem := call(http.MethodDelete, project+"/shares/"+s.shareID, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !out.Revoked {
			return result, invalidCanvasAgentReply()
		}
		result.CanvasShare, result.Status = map[string]any{"share_id": s.shareID, "revoked": true}, "succeeded"
	case "canvas share-copy":
		payload := map[string]string{"share_token": s.token}
		if o.workspace != "" && o.workspace != personalWorkspaceKind {
			payload["workspace_id"] = o.workspace
		}
		if s.title != "" {
			payload["title"] = s.title
		}
		var out struct {
			ProjectID     string `json:"project_id"`
			WorkspaceID   string `json:"workspace_id"`
			WorkspaceKind string `json:"workspace_kind"`
		}
		if problem := call(http.MethodPost, "/api/v1/cli/shares/copy", payload, o.production.requestID, &out, http.StatusCreated, http.StatusOK); problem != nil {
			return result, problem
		}
		out.ProjectID = strings.ToLower(out.ProjectID)
		if !validUUID(out.ProjectID) || (out.WorkspaceKind != "personal" && out.WorkspaceKind != "team") ||
			(payload["workspace_id"] != "" && !strings.EqualFold(out.WorkspaceID, payload["workspace_id"])) {
			return result, invalidCanvasAgentReply()
		}
		result.WorkspaceID, result.WorkspaceKind, result.Status = strings.ToLower(out.WorkspaceID), out.WorkspaceKind, "succeeded"
		c.addCanvasLocation(&result, out.ProjectID, "")
	case "canvas purge":
		path := project + "/purge?" + url.Values{
			"expected_revision": {strconv.FormatUint(o.revision, 10)},
			"confirm_title":     {s.confirmTitle},
		}.Encode()
		var out struct {
			ProjectID string `json:"project_id"`
			Purged    bool   `json:"purged"`
		}
		if problem := call(http.MethodDelete, path, nil, "", &out, http.StatusOK); problem != nil {
			return result, problem
		}
		if !strings.EqualFold(out.ProjectID, o.project) || !out.Purged {
			return result, invalidCanvasAgentReply()
		}
		result.ProjectURL = "" // The canvas no longer exists.
		result.CanvasShare, result.Status = map[string]any{"project_id": o.project, "purged": true}, "succeeded"
	case "canvas douyin-publish", "canvas douyin-status":
		var out canvasDouyinPublish
		var problem *failure
		publications := project + "/douyin/publishes"
		if o.command == "canvas douyin-publish" {
			payload := map[string]any{"asset_id": s.assetID, "title": s.title, "desc": s.desc, "visibility": s.douyinVisibility}
			if s.allowDownload != "" {
				payload["allow_download"] = s.allowDownload == "true"
			}
			problem = call(http.MethodPost, publications, payload, o.production.requestID, &out, http.StatusAccepted)
			if problem != nil && (problem.HTTPStatus >= 500 || problem.Code == "network_error" || problem.Code == "timeout" || problem.Code == "canceled" || problem.Code == "invalid_response") {
				result.Status = "uncertain"
				problem.Code = "douyin_publish_uncertain"
				problem.Message = "Check canvas douyin-status with the original --request-id before submitting anything again."
			}
		} else if s.publishID != 0 {
			problem = call(http.MethodGet, publications+"/"+strconv.FormatUint(s.publishID, 10), nil, "", &out, http.StatusOK)
		} else {
			path := publications + "?" + url.Values{"request_id": {o.production.requestID}}.Encode()
			problem = call(http.MethodGet, path, nil, "", &out, http.StatusOK)
		}
		if problem != nil {
			return result, problem
		}
		switch out.Status {
		case "publishing", "success", "failed", "uncertain":
		default:
			return result, invalidCanvasAgentReply()
		}
		if out.PublishID == 0 || !strings.EqualFold(out.ProjectID, o.project) || (s.publishID != 0 && out.PublishID != s.publishID) {
			return result, invalidCanvasAgentReply()
		}
		out.ProjectID = o.project
		result.CanvasShare, result.Status = out, out.Status
	}
	return result, nil
}
