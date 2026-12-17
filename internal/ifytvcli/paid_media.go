package ifytvcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 数字人口播与灵感库（二创、一键替换、复刻到画布）的设备命令。
// 付费建单走「报价 → 用户同意 → 带 quote_id 和预算建单」，与 canvas quote / generate 一致。

const (
	cliDHPath        = "/api/v1/cli/digital-human"
	cliInspPath      = "/api/v1/cli/inspiration"
	cliSwapPath      = "/api/v1/cli/inspiration-swap"
	maxPaidUpload    = 64 << 20
	maxRemixSegments = 24
)

type paidOptions struct {
	mine                         bool
	name, image, voice           string
	query, ad, duration, sort    string
	tags                         []string
	offset                       int
	videoID                      uint64
	quoteID, currency, requestID string
	budget                       *int64
}

func isPaidMediaCommand(command string) bool {
	switch command {
	case "dh avatars", "dh avatar-create", "dh audio", "dh estimate", "dh create", "dh status", "dh cancel", "dh download", "dh attach",
		"inspiration tags", "inspiration videos", "inspiration swap-estimate", "inspiration swap", "inspiration swap-status",
		"inspiration download", "inspiration attach", "inspiration remix":
		return true
	}
	return false
}

// parsePaidMediaArgs 解析 dh / inspiration 命令；args 不含前两个词。
func parsePaidMediaArgs(o options, args []string) (options, *failure) {
	f := flag.NewFlagSet("ifytv", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	p := &o.paid
	f.Func("authorization-id", "", func(id string) error {
		if !validRunScope(id) || (o.authorizationID != "" && o.authorizationID != id) {
			return errors.New("invalid authorization ID")
		}
		o.authorizationID = id
		return nil
	})
	task := func() { f.StringVar(&o.task, "task", "", "") }
	paid := func() {
		f.StringVar(&o.spec, "spec", "", "")
		if o.command == "dh create" || o.command == "inspiration swap" {
			f.StringVar(&p.quoteID, "quote-id", "", "")
			f.StringVar(&p.currency, "currency", "", "")
			f.StringVar(&p.requestID, "request-id", "", "")
			f.Func("budget-units", "", func(value string) error {
				units, err := strconv.ParseInt(value, 10, 64)
				if err != nil || units < 0 {
					return errors.New("invalid budget")
				}
				p.budget = &units
				return nil
			})
		}
	}
	canvas := func() {
		f.StringVar(&o.project, "project", "", "")
		f.StringVar(&p.requestID, "request-id", "", "")
		addRevisionFlag(f, &o)
	}
	switch o.command {
	case "dh avatars":
		f.BoolVar(&p.mine, "mine", false, "")
	case "dh avatar-create":
		f.StringVar(&p.name, "name", "", "")
		f.StringVar(&p.image, "image", "", "")
		f.StringVar(&p.voice, "voice", "", "")
	case "dh audio":
		f.StringVar(&o.file, "file", "", "")
	case "dh estimate", "dh create", "inspiration swap-estimate", "inspiration swap":
		paid()
	case "dh status", "dh cancel", "inspiration swap-status":
		task()
	case "dh download", "inspiration download":
		task()
		f.StringVar(&o.out, "out", "", "")
	case "dh attach", "inspiration attach":
		task()
		canvas()
		f.Func("node", "", func(value string) error {
			if !nodePattern.MatchString(value) {
				return errors.New("invalid node ID")
			}
			o.node = value
			return nil
		})
	case "inspiration tags":
	case "inspiration videos":
		f.Uint64Var(&p.videoID, "id", 0, "")
		f.StringVar(&p.query, "query", "", "")
		f.StringVar(&p.ad, "ad", "", "")
		f.StringVar(&p.duration, "duration", "", "")
		f.StringVar(&p.sort, "sort", "", "")
		f.IntVar(&p.offset, "offset", 0, "")
		f.Func("tag", "", func(value string) error {
			if n, err := strconv.ParseUint(value, 10, 64); err != nil || n == 0 || len(p.tags) >= 10 {
				return errors.New("invalid tag")
			}
			p.tags = append(p.tags, value)
			return nil
		})
	case "inspiration remix":
		f.Uint64Var(&p.videoID, "id", 0, "")
		canvas()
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
	o.task, p.requestID, p.quoteID = strings.ToLower(o.task), strings.ToLower(p.requestID), strings.TrimSpace(p.quoteID)
	switch o.command {
	case "dh avatar-create":
		if !validProductionText(p.name, 128) || p.image == "" {
			return o, fail("usage", "Avatar creation requires --name TEXT and --image FILE (PNG, JPEG or WebP, long side at least 512 px).")
		}
	case "dh audio":
		if o.file == "" {
			return o, fail("usage", "Audio upload requires --file FILE (MP3, WAV, M4A, OGG or FLAC).")
		}
	case "dh estimate", "inspiration swap-estimate":
		if o.spec == "" {
			return o, fail("usage", "Estimate requires --spec FILE.")
		}
	case "dh create", "inspiration swap":
		if o.spec == "" || p.quoteID == "" || p.budget == nil || !validBudgetCurrency(p.currency) || !validUUID(p.requestID) {
			return o, fail("usage", "Paid creation requires --spec FILE, --quote-id, --currency and --budget-units from the approved estimate, and --request-id UUID.")
		}
	case "dh cancel", "dh download", "inspiration download", "dh attach", "inspiration attach":
		if !validUUID(o.task) {
			return o, fail("usage", "Supply --task UUID.")
		}
		if strings.HasSuffix(o.command, "download") && o.out == "" {
			return o, fail("usage", "Download requires --out FILE.")
		}
	case "dh status", "inspiration swap-status":
		if o.task != "" && !validUUID(o.task) {
			return o, fail("usage", "Supply a valid --task UUID, or omit it to list recent tasks.")
		}
	case "inspiration remix":
		if p.videoID == 0 {
			return o, fail("usage", "Remix requires --id from inspiration videos.")
		}
	}
	if o.command == "dh attach" || o.command == "inspiration attach" || o.command == "inspiration remix" {
		var problem *failure
		if o.project, problem = projectTarget(o.project); problem != nil {
			return o, problem
		}
		if o.revision == 0 || !validUUID(p.requestID) {
			return o, fail("usage", "Canvas changes require --project, --revision N from canvas access or inspect, and --request-id UUID.")
		}
	}
	return o, nil
}

func (c *client) paidMediaCommand(ctx context.Context, o options) (output, *failure) {
	result := output{TaskID: o.task, RequestID: o.paid.requestID}
	if o.project != "" {
		c.addCanvasLocation(&result, o.project, o.node)
	}
	if problem := c.requireProductionDevice(o); problem != nil {
		return result, problem
	}
	c = c.productionClient()
	p := o.paid
	var reply json.RawMessage
	var problem *failure
	get := func(path string) {
		problem = c.json(ctx, http.MethodGet, path, nil, "", true, &reply, http.StatusOK)
	}
	switch o.command {
	case "dh avatars":
		if p.mine {
			get(cliDHPath + "/my-avatars")
		} else {
			get(cliDHPath + "/avatars")
		}
	case "dh avatar-create":
		fields := [][2]string{{"name", strings.TrimSpace(p.name)}}
		if p.voice != "" {
			fields = append(fields, [2]string{"voice_id", p.voice})
		}
		problem = c.multipart(ctx, cliDHPath+"/my-avatars", fields, [][2]string{{"image", p.image}}, "", &reply, http.StatusCreated)
	case "dh audio":
		problem = c.multipart(ctx, cliDHPath+"/audio", nil, [][2]string{{"audio", o.file}}, "", &reply, http.StatusCreated)
	case "dh estimate", "inspiration swap-estimate":
		var spec json.RawMessage
		if spec, problem = paidEstimateSpec(o); problem == nil {
			path := cliDHPath + "/estimate"
			if o.command == "inspiration swap-estimate" {
				path = cliSwapPath + "/estimate"
			}
			problem = c.json(ctx, http.MethodPost, path, spec, "", true, &reply, http.StatusOK)
			if problem == nil {
				estimateOnly, valid := paidQuoteStatus(reply)
				if !valid {
					problem = invalidPaidReply()
				} else if estimateOnly {
					result.Status = "estimate_only"
				}
			}
		}
	case "dh create":
		return c.createDigitalHuman(ctx, o, result)
	case "inspiration swap":
		return c.createInspirationSwap(ctx, o, result)
	case "dh status", "inspiration swap-status":
		base := cliDHPath + "/tasks"
		if o.command == "inspiration swap-status" {
			base = cliSwapPath + "/tasks"
		}
		if o.task != "" {
			base += "/" + o.task
		}
		get(base)
		if problem == nil && o.task != "" {
			result.Task = paidTaskState(reply)
		}
	case "dh cancel":
		problem = c.json(ctx, http.MethodPost, cliDHPath+"/tasks/"+o.task+"/cancel", nil, "", true, &reply, http.StatusOK)
	case "dh download", "inspiration download":
		return c.downloadPaidResult(ctx, o, result, o.out)
	case "dh attach", "inspiration attach":
		return c.attachPaidResult(ctx, o, result)
	case "inspiration tags":
		get(cliInspPath + "/tags")
	case "inspiration videos":
		if p.videoID != 0 {
			get(cliInspPath + "/videos/" + strconv.FormatUint(p.videoID, 10))
			break
		}
		query := url.Values{}
		for key, value := range map[string]string{"q": p.query, "ad": p.ad, "duration": p.duration, "sort": p.sort} {
			if value != "" {
				query.Set(key, value)
			}
		}
		if p.offset > 0 {
			query.Set("offset", strconv.Itoa(p.offset))
		}
		query["tag"] = p.tags
		get(cliInspPath + "/videos?" + query.Encode())
	case "inspiration remix":
		return c.remixInspiration(ctx, o, result)
	}
	if problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	if !jsonObject(reply) {
		return result, invalidPaidReply()
	}
	result.PaidMedia = reply
	return result, nil
}

func invalidPaidReply() *failure {
	return fail("invalid_response", "The site returned an incomplete reply. Retry the same command; keep the original request ID for paid creation.")
}

func (c *client) paidFailure(result *output, problem *failure) *failure {
	c.addProjectConsent(result, problem)
	switch {
	case problem.Code == "media_authorization_required":
		problem.Message = "This device approval does not include media generation. Sign in again and allow media generation."
	case problem.HTTPStatus == http.StatusNotFound && problem.Code == "http_error", problem.Code == "device_scope_denied":
		problem.Code = "paid_media_unavailable"
		problem.Message = "The site has not exposed digital human or inspiration commands to devices."
	case problem.Code == "quote_changed" || problem.Code == "quote_expired" || problem.Code == "budget_exceeded":
		problem.Message = "The price or inputs no longer match the approved estimate. Estimate again and ask the user before retrying."
	case problem.Code == "budget_unverifiable":
		problem.Message = "The billing service cannot guarantee the approved budget. No new task was booked. Keep the original request ID for any earlier task."
	}
	return problem
}

// paidEstimateSpec 从规格文件取计价字段：数字人用 audio_id/script/mode/ratio/duration_seconds，
// 一键替换用 video_id/replace/model。
func paidEstimateSpec(o options) (json.RawMessage, *failure) {
	raw, problem := readWorkflowSpec(o.spec, "invalid_spec")
	if problem != nil {
		return nil, problem
	}
	var out any
	if o.command == "dh estimate" || o.command == "dh create" {
		var s struct {
			AudioID         string `json:"audio_id,omitempty"`
			Script          string `json:"script,omitempty"`
			Mode            string `json:"mode,omitempty"`
			Ratio           string `json:"ratio,omitempty"`
			DurationSeconds int    `json:"duration_seconds,omitempty"`
		}
		if json.Unmarshal(raw, &s) != nil || (strings.TrimSpace(s.Script) == "") == (s.AudioID == "") {
			return nil, fail("invalid_spec", "Use exactly one of script or audio_id, with optional mode (standard|pro), ratio (9:16|16:9|1:1) and duration_seconds (4-60).")
		}
		out = s
	} else {
		var s struct {
			VideoID uint64 `json:"video_id"`
			Replace string `json:"replace"`
			Model   string `json:"model,omitempty"`
		}
		if json.Unmarshal(raw, &s) != nil || s.VideoID == 0 || s.Replace == "" {
			return nil, fail("invalid_spec", "Use video_id, replace (product|character|both) and optional model.")
		}
		out = s
	}
	data, _ := json.Marshal(out)
	return data, nil
}

func paidQuoteStatus(reply json.RawMessage) (estimateOnly, valid bool) {
	var body struct {
		Quote *struct {
			QuoteID           string `json:"quote_id"`
			Currency          string `json:"currency"`
			MaxUnits          *int64 `json:"max_units"`
			Executable        *bool  `json:"executable"`
			UnavailableReason string `json:"unavailable_reason"`
		} `json:"quote"`
	}
	if json.Unmarshal(reply, &body) != nil || body.Quote == nil {
		return false, false
	}
	quote := body.Quote
	if !validBudgetCurrency(quote.Currency) || (quote.MaxUnits != nil && *quote.MaxUnits < 0) {
		return false, false
	}
	if quote.Executable != nil && !*quote.Executable {
		return true, quote.QuoteID == "" && safeCode(quote.UnavailableReason) != ""
	}
	return false, quote.MaxUnits != nil && quote.QuoteID != "" && len(quote.QuoteID) <= 2048
}

func paidTaskState(reply json.RawMessage) Task {
	var t struct {
		Status    string `json:"status"`
		Phase     string `json:"phase"`
		Progress  *int   `json:"progress"`
		ErrorCode string `json:"error_code"`
	}
	_ = json.Unmarshal(reply, &t)
	if t.Progress != nil && (*t.Progress < 0 || *t.Progress > 100) {
		t.Progress = nil
	}
	return Task{Status: safeCode(t.Status), Phase: safeCode(t.Phase), Progress: t.Progress, ErrorCode: safeCode(t.ErrorCode)}
}

func (c *client) createDigitalHuman(ctx context.Context, o options, result output) (output, *failure) {
	raw, problem := readWorkflowSpec(o.spec, "invalid_spec")
	if problem != nil {
		return result, problem
	}
	var spec map[string]any
	if json.Unmarshal(raw, &spec) != nil {
		return result, fail("invalid_spec", "Supply a JSON object.")
	}
	allowed := map[string]bool{"avatar_id": true, "script": true, "audio_id": true, "ratio": true, "mode": true, "duration_seconds": true, "name": true, "action_prompt": true, "voice_id": true}
	for key := range spec {
		if !allowed[key] {
			return result, fail("invalid_spec", "Unknown field "+strconv.Quote(key)+". Use avatar_id, script or audio_id, ratio, mode, duration_seconds, name, action_prompt and voice_id.")
		}
	}
	if avatar, _ := spec["avatar_id"].(string); avatar == "" {
		return result, fail("invalid_spec", "Supply avatar_id from dh avatars.")
	}
	spec["quote_id"], spec["currency"], spec["max_units"] = o.paid.quoteID, o.paid.currency, *o.paid.budget
	body, _ := json.Marshal(spec)
	return c.finishPaidCreate(result, c.json(ctx, http.MethodPost, cliDHPath+"/tasks", body, o.paid.requestID, true, &result.PaidMedia, http.StatusAccepted))
}

func (c *client) finishPaidCreate(result output, problem *failure) (output, *failure) {
	if problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	var task struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if json.Unmarshal(result.PaidMedia, &task) != nil || !validUUID(task.ID) {
		return result, invalidPaidReply()
	}
	result.TaskID, result.Status = strings.ToLower(task.ID), safeCode(task.Status)
	return result, nil
}

func (c *client) createInspirationSwap(ctx context.Context, o options, result output) (output, *failure) {
	raw, problem := readWorkflowSpec(o.spec, "invalid_spec")
	if problem != nil {
		return result, problem
	}
	var spec struct {
		VideoID        uint64          `json:"video_id"`
		Replace        string          `json:"replace"`
		Model          string          `json:"model"`
		ProductImage   string          `json:"product_image"`
		CharacterImage string          `json:"character_image"`
		ProductName    string          `json:"product_name"`
		CharacterDesc  string          `json:"character_desc"`
		Voice          string          `json:"voice"`
		Subtitles      bool            `json:"subtitles"`
		Lines          json.RawMessage `json:"lines"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&spec) != nil || spec.VideoID == 0 || spec.Replace == "" {
		return result, fail("invalid_spec", "Use video_id, replace, product_image and/or character_image paths, and optional model, product_name, character_desc, voice, subtitles and lines.")
	}
	fields := [][2]string{{"video_id", strconv.FormatUint(spec.VideoID, 10)}, {"replace", spec.Replace}, {"model", spec.Model},
		{"product_name", spec.ProductName}, {"character_desc", spec.CharacterDesc}, {"voice", spec.Voice},
		{"subtitles", strconv.FormatBool(spec.Subtitles)},
		{"quote_id", o.paid.quoteID}, {"currency", o.paid.currency}, {"max_units", strconv.FormatInt(*o.paid.budget, 10)}}
	if len(spec.Lines) != 0 && string(spec.Lines) != "null" {
		fields = append(fields, [2]string{"lines", string(spec.Lines)})
	}
	var files [][2]string
	dir := filepath.Dir(o.spec)
	for _, file := range [][2]string{{"product_image", spec.ProductImage}, {"character_image", spec.CharacterImage}} {
		if file[1] == "" {
			continue
		}
		if !filepath.IsAbs(file[1]) {
			file[1] = filepath.Join(dir, file[1])
		}
		files = append(files, file)
	}
	return c.finishPaidCreate(result, c.multipart(ctx, cliSwapPath+"/tasks", fields, files, o.paid.requestID, &result.PaidMedia, http.StatusAccepted))
}

// multipart 发送表单与本地文件（每个文件不超过 64 MiB）。
func (c *client) multipart(ctx context.Context, path string, fields, files [][2]string, key string, target any, accepted ...int) *failure {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, field := range fields {
		if field[1] != "" {
			_ = w.WriteField(field[0], field[1])
		}
	}
	for _, file := range files {
		info, err := os.Stat(file[1])
		if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxPaidUpload {
			return fail("invalid_reference", file[0]+" must be a readable, nonempty local file of at most 64 MiB.")
		}
		data, err := os.ReadFile(file[1])
		if err != nil {
			return fail("invalid_reference", "Cannot read "+file[0]+".")
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, file[0], "upload"+strings.ToLower(filepath.Ext(file[1]))))
		header.Set("Content-Type", "application/octet-stream")
		part, _ := w.CreatePart(header)
		_, _ = part.Write(data)
	}
	_ = w.Close()
	req, problem := c.request(ctx, http.MethodPost, path, bytes.NewReader(body.Bytes()), true)
	if problem != nil {
		return problem
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", w.FormDataContentType())
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
		req.GetBody = nil
	}
	resp, problem := c.send(req)
	if problem != nil {
		return problem
	}
	defer resp.Body.Close()
	if origin(resp.Request.URL) != origin(c.base) {
		return fail("redirect_rejected", "The site redirected an authenticated API response to a different origin.")
	}
	if len(accepted) > 0 && resp.StatusCode != accepted[0] && !(len(accepted) > 1 && resp.StatusCode == accepted[1]) {
		return fail("invalid_response", "The site returned an unexpected success status.")
	}
	return readJSON(resp.Body, target)
}

// paidResultURL 读取已完成任务的成片地址。地址只接受本站同源或 HTTPS 签名链接，下载时不带凭据。
func (c *client) paidResultURL(ctx context.Context, o options) (*url.URL, *failure) {
	base := cliDHPath
	if strings.HasPrefix(o.command, "inspiration") {
		base = cliSwapPath
	}
	var task struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		VideoURL string `json:"video_url"`
	}
	if problem := c.json(ctx, http.MethodGet, base+"/tasks/"+o.task, nil, "", true, &task, http.StatusOK); problem != nil {
		return nil, problem
	}
	if !strings.EqualFold(task.ID, o.task) {
		return nil, invalidPaidReply()
	}
	if task.Status != "succeeded" || task.VideoURL == "" {
		return nil, fail("task_not_ready", "The task has not finished. Check status before downloading.")
	}
	u, err := c.base.Parse(task.VideoURL)
	if err != nil || !webURL(u) || (u.Scheme != "https" && origin(u) != origin(c.base)) {
		return nil, fail("invalid_response", "The site returned an unusable result address.")
	}
	return u, nil
}

func (c *client) downloadPaidResult(ctx context.Context, o options, result output, destination string) (output, *failure) {
	u, problem := c.paidResultURL(ctx, o)
	if problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	path, err := filepath.Abs(destination)
	if err != nil {
		return result, fail("invalid_output", "Cannot resolve the output file path.")
	}
	if _, err = os.Lstat(path); err == nil {
		return result, outputExists()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return result, fail("invalid_response", "The site returned an unusable result address.")
	}
	req.Header.Set("Accept", "video/mp4, application/octet-stream")
	req.Header.Set("Accept-Encoding", "identity")
	plain := &client{base: c.base, http: c.http}
	resp, problem := plain.send(req)
	if problem != nil {
		return result, problem
	}
	defer resp.Body.Close()
	saved, n, problem := saveMP4Response(ctx, resp, path)
	if problem != nil {
		return result, problem
	}
	result.Path, result.Bytes, result.Status = saved, n, "succeeded"
	return result, nil
}

// stageCanvasFile 把本地文件暂存到画布项目，返回 upload_id。
func (c *client) stageCanvasFile(ctx context.Context, result *output, path, kind string, limit int64) (string, *failure) {
	value := path
	ref := reference{value: &value, label: "canvas " + kind, kind: kind}
	if problem := productionLocalReference(&ref, filepath.Dir(path), limit); problem != nil {
		return "", problem
	}
	staged, problem := c.stageProductionMedia(ctx, result, ref)
	if problem != nil {
		return "", problem
	}
	upload, _ := c.productionUploadPath(result.ProjectID, staged)
	return strings.ToLower(upload[strings.LastIndexByte(upload, '/')+1:]), nil
}

// attachPaidResult 下载成片、暂存到画布，再建一张视频卡（或挂到 --node 指定的卡）。需要 canvas_attach，新建卡还需要 canvas_edit。
func (c *client) attachPaidResult(ctx context.Context, o options, result output) (output, *failure) {
	dir, err := os.MkdirTemp("", "ifytv-attach-*")
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a temporary directory.")
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "result.mp4")
	if _, problem := c.downloadPaidResult(ctx, o, result, file); problem != nil {
		return result, problem
	}
	upload, problem := c.stageCanvasFile(ctx, &result, file, "video", maxProductionVideoBytes)
	if problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	node := o.node
	var ops []map[string]any
	if node == "" {
		node = "paid-" + o.task[:8]
		title := "数字人口播"
		if strings.HasPrefix(o.command, "inspiration") {
			title = "一键替换成片"
		}
		ops = append(ops, map[string]any{"op_id": "create", "type": "node.create", "node_id": node, "kind": "video", "title": title})
	}
	ops = append(ops, map[string]any{"op_id": "attach", "type": "asset.attach", "node_id": node, "upload_id": upload})
	receipt, problem := c.applyCanvasOps(ctx, o.project, o.revision, o.paid.requestID, ops)
	if problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	c.addCanvasLocation(&result, o.project, node)
	result.CanvasEdit, result.Status = receipt, "succeeded"
	return result, nil
}

func (c *client) applyCanvasOps(ctx context.Context, project string, revision uint64, key string, ops []map[string]any) (*canvasAgentReceipt, *failure) {
	body, _ := json.Marshal(map[string]any{"contract": canvasAgentContract, "expected_revision": revision, "operations": ops})
	var receipt canvasAgentReceipt
	if problem := c.json(ctx, http.MethodPost, "/api/v1/cli/projects/"+project+"/operations", body, key, true, &receipt, http.StatusOK, http.StatusCreated); problem != nil {
		return nil, problem
	}
	if !strings.EqualFold(receipt.ProjectID, project) || !strings.EqualFold(receipt.OperationID, key) || receipt.Revision == 0 || len(receipt.Results) != len(ops) {
		return nil, invalidCanvasAgentReply()
	}
	receipt.ProjectID, receipt.OperationID = project, key
	return &receipt, nil
}

// derivedRequestID 由原请求键派生分批请求键，重跑同一请求键时前面的批次按回执重放。
func derivedRequestID(base, label string) string {
	sum := sha256.Sum256([]byte(base + "\x00" + label))
	h := hex.EncodeToString(sum[:16])
	return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-a" + h[17:20] + "-" + h[20:32]
}

// ---- 灵感复刻到画布 ----

type remixShot struct {
	Index       int     `json:"index"`
	Start       float64 `json:"start"`
	End         float64 `json:"end"`
	Prompt      string  `json:"prompt"`
	Summary     string  `json:"summary"`
	Line        string  `json:"line"`
	Dialogue    string  `json:"dialogue"`
	KeyframeURL string  `json:"keyframe_url"`
}

type remixDetail struct {
	Video struct {
		ID        uint64 `json:"id"`
		Title     string `json:"title"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		SourceURL string `json:"source_url"`
	} `json:"video"`
	Breakdown *struct {
		Shots   []remixShot `json:"shots"`
		Summary struct {
			Structure string `json:"structure"`
			Slots     []struct {
				Name     string `json:"name"`
				Original string `json:"original"`
				Hint     string `json:"hint"`
			} `json:"slots"`
		} `json:"summary"`
	} `json:"breakdown"`
}

const (
	remixMinSeconds = 4
	remixMaxSeconds = 15
	// 网页模板的固定提示（canvas-prompt-slots.ts、remix-slots.ts）。
	remixVideoInstruction = "按下面的分段脚本，把这几个镜头按时间顺序拍成一条连贯的视频"
	remixKeyframeHint     = "原画面只用于参考非替换对象的人物、场景、构图、景别、动作和光影，忽略其中旧商品、门店、游戏、品牌及画面文字。若连有用户上传的商品或主体图，新对象外观以用户图片为准，其余画面尽量贴近原画面和脚本。"
	remixMaxKeyframes     = 8
)

// splitRemixSegments 按镜头边界把视频切成 4～15 秒的段；单镜头超过 15 秒才拆开（网页 splitSegments 的简化版）。
func splitRemixSegments(shots []remixShot) [][]remixShot {
	var segments [][]remixShot
	for _, shot := range shots {
		for start := shot.Start; start < shot.End; {
			end := math.Min(shot.End, start+remixMaxSeconds)
			if rest := shot.End - end; rest > 0 && rest < remixMinSeconds {
				end = shot.End - remixMinSeconds
			}
			piece := shot
			piece.Start, piece.End = start, end
			if start != shot.Start {
				piece.KeyframeURL = ""
			}
			if n := len(segments); n > 0 && end-segments[n-1][0].Start <= remixMaxSeconds {
				segments[n-1] = append(segments[n-1], piece)
			} else {
				segments = append(segments, []remixShot{piece})
			}
			start = end
		}
	}
	for i := 0; i < len(segments); i++ {
		seg := segments[i]
		if seg[len(seg)-1].End-seg[0].Start >= remixMinSeconds || len(segments) == 1 {
			continue
		}
		if i > 0 && seg[len(seg)-1].End-segments[i-1][0].Start <= remixMaxSeconds {
			segments[i-1] = append(segments[i-1], seg...)
			segments = append(segments[:i], segments[i+1:]...)
			i--
		} else if i+1 < len(segments) && segments[i+1][len(segments[i+1])-1].End-seg[0].Start <= remixMaxSeconds {
			segments[i] = append(seg, segments[i+1]...)
			segments = append(segments[:i+1], segments[i+2:]...)
		} else if i+1 < len(segments) {
			// 从下一段开头挪出不足的秒数（下一段原本不超过 15 秒，挪后仍不少于 4 秒）。
			need := remixMinSeconds - (seg[len(seg)-1].End - seg[0].Start)
			next := segments[i+1]
			first := next[0]
			moved := math.Min(need, first.End-first.Start)
			piece := first
			piece.End = first.Start + moved
			segments[i] = append(seg, piece)
			if moved == first.End-first.Start {
				segments[i+1] = next[1:]
			} else {
				rest := first
				rest.Start, rest.KeyframeURL = piece.End, ""
				segments[i+1] = append([]remixShot{rest}, next[1:]...)
			}
		} else if i > 0 {
			need := remixMinSeconds - (seg[len(seg)-1].End - seg[0].Start)
			prev := segments[i-1]
			last := prev[len(prev)-1]
			moved := math.Min(need, last.End-last.Start)
			piece := last
			piece.Start, piece.KeyframeURL = last.End-moved, ""
			segments[i] = append([]remixShot{piece}, seg...)
			if moved == last.End-last.Start {
				segments[i-1] = prev[:len(prev)-1]
			} else {
				prev[len(prev)-1].End = piece.Start
			}
		}
	}
	return segments
}

func remixSeconds(seg []remixShot) int {
	return int(math.Min(remixMaxSeconds, math.Max(remixMinSeconds, math.Round(seg[len(seg)-1].End-seg[0].Start))))
}

func (c *client) remixInspiration(ctx context.Context, o options, result output) (output, *failure) {
	var detail remixDetail
	id := strconv.FormatUint(o.paid.videoID, 10)
	if problem := c.json(ctx, http.MethodGet, cliInspPath+"/videos/"+id, nil, "", true, &detail, http.StatusOK); problem != nil {
		return result, c.paidFailure(&result, problem)
	}
	if detail.Breakdown == nil || len(detail.Breakdown.Shots) == 0 {
		return result, fail("remix_unavailable", "This inspiration has no breakdown yet and cannot be remixed.")
	}
	segments := splitRemixSegments(detail.Breakdown.Shots)
	if len(segments) > maxRemixSegments {
		return result, fail("remix_too_long", "This inspiration has too many segments to remix from the CLI.")
	}
	ratio, media, thumb := "9:16", [2]float64{135, 240}, [2]float64{100, 178}
	if detail.Video.Width > detail.Video.Height && detail.Video.Height > 0 {
		ratio, media, thumb = "16:9", [2]float64{240, 135}, [2]float64{160, 90}
	}
	prefix := "rx" + o.paid.requestID[:8] + "-"
	var nodes, links, attaches []map[string]any
	n := 0
	node := func(kind, title, text string, x, y, w, h float64, settings map[string]any) string {
		n++
		id := prefix + strconv.Itoa(n)
		op := map[string]any{"op_id": "n" + strconv.Itoa(n), "type": "node.create", "node_id": id, "kind": kind, "title": title,
			"position": map[string]float64{"x": x, "y": y}, "size": map[string]float64{"width": w, "height": h}}
		switch kind {
		case "text":
			op["text"] = text
		case "video":
			op["prompt"] = text
		}
		if settings != nil {
			op["settings"] = settings
		}
		nodes = append(nodes, op)
		return id
	}
	link := func(from, to string) {
		links = append(links, map[string]any{"op_id": "l" + strconv.Itoa(len(links)+1), "type": "connection.create",
			"connection_id": prefix + "c" + strconv.Itoa(len(links)+1), "source_node_id": from, "target_node_id": to})
	}
	var slots []string
	for _, slot := range detail.Breakdown.Summary.Slots {
		if name := strings.Trim(strings.TrimSpace(slot.Name), "【】"); name != "" {
			slots = append(slots, "【"+name+"】："+slot.Original)
		}
	}
	howto := "① 把「替换设定」每行冒号后面改成你的（现在是原视频里的样子）；有商品或人物照片就传到参考图里\n② 改右边各段脚本里的台词\n③ 逐段在视频卡上生成；全部完成后在剪辑工作台按段号拼接\n\n原视频：" + detail.Video.SourceURL
	node("text", "怎么用", howto, 0, 0, 380, 320, nil)
	settings := node("text", "替换设定（冒号后面改成你的，每段都会用到）", strings.Join(slots, "\n"), 0, 360, 380, math.Max(200, 72+float64(len(slots))*44), nil)
	reference := node("image", "商品 / 道具图（可选，传你要替换的东西）", "", 0, 640+float64(len(slots))*44, 200, 200, nil)
	link(reference, settings)
	type pendingFrame struct{ node, url string }
	var frames []pendingFrame
	const gridX, cellGap, scriptW, colGap, rowGap = 500.0, 16.0, 360.0, 80.0, 72.0
	keyW := 2*thumb[0] + 12
	cellW, cellH := keyW+cellGap+scriptW+cellGap+media[0], math.Max(media[1], 320)
	for i, seg := range segments {
		x, y := gridX+float64(i%3)*(cellW+colGap), float64(i/3)*(cellH+rowGap)
		var lines []string
		var keyframes []string
		for _, shot := range seg {
			text := "【" + strconv.Itoa(int(math.Round(shot.Start-seg[0].Start))) + "–" + strconv.Itoa(int(math.Round(shot.End-seg[0].Start))) + " 秒】" + firstText(shot.Prompt, shot.Summary)
			if line := firstText(shot.Line, shot.Dialogue); line != "" {
				text += "\n台词：" + line
			}
			lines = append(lines, text)
			if strings.HasPrefix(shot.KeyframeURL, cliInspPath+"/media/") {
				k := len(keyframes)
				id := node("image", "原画面", "", x+float64(k%2)*(thumb[0]+12), y+float64(k/2)*(thumb[1]+36), thumb[0], thumb[1], nil)
				keyframes = append(keyframes, id)
				frames = append(frames, pendingFrame{id, shot.KeyframeURL})
			}
		}
		label := fmt.Sprintf("第 %d 段", i+1)
		script := node("text", label+" 脚本（改这里的台词）", strings.Join(lines, "\n\n"), x+keyW+cellGap, y, scriptW, cellH, nil)
		prompt := remixVideoInstruction + "，每个镜头里的人物、动作和台词与脚本一一对应。台词由画面里的人物说出来，画面中不要出现任何字幕、文字或标点符号。"
		if len(keyframes) > 0 {
			prompt += remixKeyframeHint
		}
		seconds := remixSeconds(seg)
		video := node("video", fmt.Sprintf("%s · %d 秒", label, seconds), prompt, x+keyW+cellGap+scriptW+cellGap, y, media[0], media[1],
			map[string]any{"size": ratio, "seconds": seconds, "videoCardMode": "omni"})
		link(settings, script)
		link(script, video)
		for j, frame := range keyframes {
			if j < remixMaxKeyframes {
				link(frame, video)
			}
		}
	}
	dir, err := os.MkdirTemp("", "ifytv-remix-*")
	if err != nil {
		return result, fail("output_unwritable", "Cannot create a temporary directory.")
	}
	defer os.RemoveAll(dir)
	for i, frame := range frames {
		path := filepath.Join(dir, fmt.Sprintf("frame-%03d.jpg", i))
		if problem := c.fetchSiteFile(ctx, frame.url, path); problem != nil {
			return result, c.paidFailure(&result, problem)
		}
		upload, problem := c.stageCanvasFile(ctx, &result, path, "image", maxProductionImageBytes)
		if problem != nil {
			return result, c.paidFailure(&result, problem)
		}
		attaches = append(attaches, map[string]any{"op_id": "a" + strconv.Itoa(i+1), "type": "asset.attach", "node_id": frame.node, "upload_id": upload})
	}
	// 结构批次不含上传 ID，同一请求键重跑时按回执重放；挂图批次按上传 ID 派生请求键。
	revision := o.revision
	var last *canvasAgentReceipt
	submit := func(ops []map[string]any, label string) *failure {
		for start := 0; start < len(ops); start += maxCanvasAgentOperations {
			batch := ops[start:min(start+maxCanvasAgentOperations, len(ops))]
			key := derivedRequestID(o.paid.requestID, label+strconv.Itoa(start))
			if label == "attach" {
				ids, _ := json.Marshal(batch)
				key = derivedRequestID(o.paid.requestID, "attach"+digest(ids))
			}
			receipt, problem := c.applyCanvasOps(ctx, o.project, revision, key, batch)
			if problem != nil {
				return problem
			}
			revision, last = receipt.Revision, receipt
		}
		return nil
	}
	for _, step := range []struct {
		ops   []map[string]any
		label string
	}{{nodes, "nodes"}, {links, "links"}, {attaches, "attach"}} {
		if problem := submit(step.ops, step.label); problem != nil {
			return result, c.paidFailure(&result, problem)
		}
	}
	c.addCanvasLocation(&result, o.project, prefix+"1")
	result.CanvasEdit, result.Status = last, "succeeded"
	summary, _ := json.Marshal(map[string]any{"video_id": detail.Video.ID, "segments": len(segments), "nodes": len(nodes), "keyframes": len(frames), "revision": revision, "ratio": ratio})
	result.PaidMedia = summary
	return result, nil
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// fetchSiteFile 用设备凭据下载本站相对路径上的小文件（关键帧）。
func (c *client) fetchSiteFile(ctx context.Context, path, destination string) *failure {
	if !strings.HasPrefix(path, "/api/v1/cli/") || strings.Contains(path, "..") {
		return invalidPaidReply()
	}
	req, problem := c.request(ctx, http.MethodGet, path, nil, true)
	if problem != nil {
		return problem
	}
	var resp *http.Response
	problem = retrySiteRateLimit(ctx, func() *failure {
		var attemptProblem *failure
		resp, attemptProblem = c.send(req.Clone(ctx))
		return attemptProblem
	})
	if problem != nil {
		return problem
	}
	defer resp.Body.Close()
	if origin(resp.Request.URL) != origin(c.base) {
		return fail("redirect_rejected", "The site redirected a private file to a different origin.")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProductionImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxProductionImageBytes {
		return fail("invalid_download", "Could not read a complete keyframe image.")
	}
	if err := os.WriteFile(destination, data, 0o600); err != nil {
		return fail("output_unwritable", "Cannot write a temporary keyframe file.")
	}
	return nil
}
