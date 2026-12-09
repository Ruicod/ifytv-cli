package ifytvcli

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// canvasAgentVideoModes maps the web card mode names to the gateway modes the
// site accepts (services/api/video.ts normalizeVideoGatewayMode).
var canvasAgentVideoModes = map[string]string{
	"text": "text_to_video", "motion": "image_to_video", "edit": "omni", "extend": "omni",
}

// normalizeCanvasNodeSpec checks the web card options in a quote or generate
// spec before any request and maps card mode names. The site repeats every
// check; this only fails fast. Quote and generate send the same bytes.
func normalizeCanvasNodeSpec(raw json.RawMessage) (json.RawMessage, *failure) {
	var fields map[string]json.RawMessage
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&fields) != nil || fields == nil {
		return nil, fail("invalid_spec", "The card spec must be one JSON object.")
	}
	bad := func(message string) (json.RawMessage, *failure) { return nil, fail("invalid_spec", message) }
	text := func(key string) (string, bool, bool) {
		value, found := fields[key]
		if !found {
			return "", false, true
		}
		var s string
		return s, true, json.Unmarshal(value, &s) == nil
	}
	number := func(key string) (float64, bool, bool) {
		value, found := fields[key]
		if !found {
			return 0, false, true
		}
		var s string
		if json.Unmarshal(value, &s) != nil {
			s = string(value)
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return n, true, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	if size, found, ok := text("size"); found && (!ok || !validCanvasImageSize(size)) {
		return bad("Image size must be WxH on a 16px grid, long edge up to 3840, 655360-8294400 pixels and aspect ratio up to 3.")
	}
	if quality, found, ok := text("quality"); found && (!ok || (quality != "low" && quality != "medium" && quality != "high")) {
		return bad("Image quality must be low, medium or high.")
	}
	if bg, found, ok := text("background"); found && (!ok || (bg != "auto" && bg != "opaque" && bg != "transparent")) {
		return bad("Image background must be auto, opaque or transparent.")
	}
	if mask, found, ok := text("mask_asset_id"); found && (!ok || !validUUID(mask)) {
		return bad("Use a canvas PNG asset UUID for mask_asset_id.")
	}
	changed := false
	if count, found, ok := number("count"); found {
		if !ok || count != 1 {
			return bad("Card generation makes one image per approved run; keep count at 1 and start another approved run for more candidates.")
		}
		if string(fields["count"]) != "1" {
			fields["count"] = json.RawMessage("1")
			changed = true
		}
	}
	if format, found, ok := text("format"); found && (!ok || (format != "mp3" && format != "wav")) {
		return bad("Audio format must be mp3 or wav.")
	}
	for _, r := range []struct {
		key       string
		low, high float64
		whole     bool
		message   string
	}{
		{"speed", 0.25, 4, false, "Audio speed must be between 0.25 and 4."},
		{"volume", 0, 2, false, "Audio volume must be between 0 and 2."},
		{"pitch", -12, 12, true, "Audio pitch must be a whole number of semitones between -12 and 12."},
	} {
		if n, found, ok := number(r.key); found && (!ok || n < r.low || n > r.high || (r.whole && n != math.Trunc(n))) {
			return bad(r.message)
		}
	}
	for _, key := range []string{"polyphone", "instructions"} {
		if value, found, ok := text(key); found && (!ok || !validProductionText(value, 16<<10)) {
			return bad("Audio " + key + " must be nonempty text.")
		}
	}
	mode, found, ok := text("mode")
	if mapped := canvasAgentVideoModes[mode]; found && ok && mapped != "" {
		fields["mode"], _ = json.Marshal(mapped)
		changed = true
	}
	if !changed {
		return raw, nil
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return bad("The card spec could not be encoded.")
	}
	return out, nil
}

// validCanvasImageSize mirrors the web validateImageSize limits.
func validCanvasImageSize(size string) bool {
	w, h, found := strings.Cut(strings.ToLower(size), "x")
	width, errW := strconv.Atoi(w)
	height, errH := strconv.Atoi(h)
	if !found || errW != nil || errH != nil || strconv.Itoa(width) != w || strconv.Itoa(height) != h ||
		width <= 0 || height <= 0 || width%16 != 0 || height%16 != 0 {
		return false
	}
	long, short := max(width, height), min(width, height)
	return long <= 3840 && long <= short*3 && width*height >= 655_360 && width*height <= 8_294_400
}

type canvasSkillAnalysis struct {
	ProjectID   string          `json:"project_id"`
	OperationID string          `json:"operation_id"`
	Revision    uint64          `json:"revision"`
	Duplicate   bool            `json:"duplicate"`
	NodeID      string          `json:"node_id"`
	AnalysisID  string          `json:"analysis_id"`
	Version     int             `json:"version"`
	Model       string          `json:"model,omitempty"`
	Analysis    json.RawMessage `json:"analysis"`
}

// analyzeCanvasSkill runs the platform skill analysis on one skill card. The
// site gathers the connected cards and writes the result into the card.
func (c *client) analyzeCanvasSkill(ctx context.Context, o options, result output, project string) (output, *failure) {
	payload, _ := json.Marshal(map[string]any{"contract": canvasAgentContract, "expected_revision": o.revision})
	var analysis canvasSkillAnalysis
	path := project + "/nodes/" + url.PathEscape(o.node) + "/analyze"
	if problem := c.json(ctx, http.MethodPost, path, payload, o.production.requestID, true, &analysis, http.StatusOK); problem != nil {
		return result, c.canvasAgentFailure(&result, problem)
	}
	if !strings.EqualFold(analysis.ProjectID, o.project) || analysis.NodeID != o.node ||
		!strings.EqualFold(analysis.OperationID, o.production.requestID) || (analysis.Revision <= o.revision && !analysis.Duplicate) ||
		analysis.AnalysisID == "" || analysis.Version < 1 || !jsonObject(analysis.Analysis) {
		return result, invalidCanvasAgentReply()
	}
	analysis.ProjectID, analysis.OperationID = o.project, o.production.requestID
	result.SkillAnalysis, result.Status = &analysis, "succeeded"
	if analysis.Duplicate {
		duplicate := true
		result.Duplicate = &duplicate
	}
	return result, nil
}
