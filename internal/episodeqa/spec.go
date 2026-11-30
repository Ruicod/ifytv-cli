package episodeqa

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxSpecBytes  = 1 << 20
	maxLines      = 4096
	maxDurationMS = 24 * 60 * 60 * 1000

	defaultTimingToleranceMS   = 120
	defaultDurationToleranceMS = 100
)

var (
	shotIDPattern   = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.:-]{0,127}$`)
	languagePattern = regexp.MustCompile(`^[a-zA-Z]{2,8}(-[a-zA-Z0-9]{1,8})*$`)
)

// Error describes why an audit could not start or finish. Media quality
// failures themselves are returned as part of Report.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	return e.Message
}

func invalidSpec(path, message string) *Error {
	return &Error{Code: "invalid_episode_audit_spec", Message: path + ": " + message}
}

type auditSpec struct {
	Media               string     `json:"media"`
	DurationMS          *int64     `json:"duration_ms"`
	Language            string     `json:"language"`
	SpeechModel         string     `json:"speech_model"`
	TimingToleranceMS   *int64     `json:"timing_tolerance_ms"`
	DurationToleranceMS *int64     `json:"duration_tolerance_ms"`
	Lines               []lineSpec `json:"lines"`
	speechModelPath     string
}

type lineSpec struct {
	LineID      string       `json:"line_id"`
	ShotID      string       `json:"shot_id"`
	CharacterID string       `json:"character_id"`
	Text        string       `json:"text"`
	StartMS     *int64       `json:"start_ms"`
	EndMS       *int64       `json:"end_ms"`
	Observed    *observation `json:"observed"`
}

type observation struct {
	Transcript            *string `json:"transcript"`
	CharacterID           *string `json:"character_id"`
	MouthStartMS          *int64  `json:"mouth_start_ms"`
	MouthEndMS            *int64  `json:"mouth_end_ms"`
	VoiceMatchesReference *bool   `json:"voice_matches_reference"`
}

func loadSpec(path string) (auditSpec, string, error) {
	var spec auditSpec
	absolute, err := localPath(".", path)
	if err != nil {
		return spec, "", invalidSpec("specification", "use a readable local JSON file")
	}
	file, err := os.Open(absolute)
	if err != nil {
		return spec, "", invalidSpec("specification", "cannot open the file")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxSpecBytes+4))
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if err != nil || len(raw) > maxSpecBytes || !utf8.Valid(raw) {
		return spec, "", invalidSpec("specification", "use UTF-8 JSON at most 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&spec) != nil || d.Decode(new(any)) != io.EOF {
		return spec, "", invalidSpec("specification", "use one JSON object with the documented audit fields")
	}
	if err := spec.validate(); err != nil {
		return spec, "", err
	}
	mediaPath, err := localPath(filepath.Dir(absolute), spec.Media)
	if err != nil || !strings.EqualFold(filepath.Ext(mediaPath), ".mp4") {
		return spec, "", invalidSpec("media", "use a readable local MP4 file")
	}
	if spec.SpeechModel != "" {
		spec.speechModelPath, _ = localPath(filepath.Dir(absolute), spec.SpeechModel)
	}
	return spec, mediaPath, nil
}

func (s auditSpec) validate() error {
	switch {
	case strings.TrimSpace(s.Media) == "":
		return invalidSpec("media", "is required")
	case s.DurationMS != nil && (*s.DurationMS <= 0 || *s.DurationMS > maxDurationMS):
		return invalidSpec("duration_ms", "must be positive and at most 24 hours")
	case s.Language != "" && !languagePattern.MatchString(s.Language):
		return invalidSpec("language", "use a language tag such as en, zh-CN or und")
	case s.SpeechModel != "" && (strings.TrimSpace(s.SpeechModel) == "" || !localPathSyntax(s.SpeechModel)):
		return invalidSpec("speech_model", "use a local whisper.cpp GGML model path")
	case !inRange(s.TimingToleranceMS, 0, 2000):
		return invalidSpec("timing_tolerance_ms", "must be between 0 and 2000")
	case !inRange(s.DurationToleranceMS, 0, 5000):
		return invalidSpec("duration_tolerance_ms", "must be between 0 and 5000")
	case s.Lines == nil || len(s.Lines) > maxLines:
		return invalidSpec("lines", "supply an array of at most 4096 dialogue lines")
	}
	ids := make(map[string]bool, len(s.Lines))
	for i, line := range s.Lines {
		path := fmt.Sprintf("lines[%d].", i)
		switch {
		case !validID(line.LineID) || ids[line.LineID]:
			return invalidSpec(path+"line_id", "must be a unique line ID")
		case !shotIDPattern.MatchString(line.ShotID):
			return invalidSpec(path+"shot_id", "must be a valid shot ID")
		case !validID(line.CharacterID):
			return invalidSpec(path+"character_id", "must be a valid character ID")
		case len(line.Text) > 16<<10 || normalizeText(line.Text) == "":
			return invalidSpec(path+"text", "must contain dialogue text at most 16 KiB")
		case line.StartMS == nil || !inRange(line.StartMS, 0, maxDurationMS-1):
			return invalidSpec(path+"start_ms", "must be a nonnegative timestamp below 24 hours")
		case line.EndMS == nil || !inRange(line.EndMS, *line.StartMS+1, maxDurationMS):
			return invalidSpec(path+"end_ms", "must be after start_ms and at most 24 hours")
		}
		if o := line.Observed; o != nil {
			if err := o.validate(path + "observed."); err != nil {
				return err
			}
		}
		ids[line.LineID] = true
	}
	return nil
}

func (o observation) validate(path string) error {
	switch {
	case o.Transcript != nil && len(*o.Transcript) > 16<<10:
		return invalidSpec(path+"transcript", "must be at most 16 KiB")
	case o.CharacterID != nil && !validID(*o.CharacterID):
		return invalidSpec(path+"character_id", "must be a valid character ID")
	case !inRange(o.MouthStartMS, 0, maxDurationMS):
		return invalidSpec(path+"mouth_start_ms", "must be between 0 and 24 hours")
	case !inRange(o.MouthEndMS, 0, maxDurationMS):
		return invalidSpec(path+"mouth_end_ms", "must be between 0 and 24 hours")
	case o.MouthStartMS != nil && o.MouthEndMS != nil && *o.MouthEndMS < *o.MouthStartMS:
		return invalidSpec(path+"mouth_end_ms", "must be at or after mouth_start_ms")
	}
	return nil
}

func inRange(value *int64, minimum, maximum int64) bool {
	return value == nil || (*value >= minimum && *value <= maximum)
}

func validID(id string) bool {
	return id != "" && len(id) <= 256 && strings.IndexFunc(id, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) == -1
}

func localPath(base, path string) (string, error) {
	if path == "" || !localPathSyntax(path) {
		return "", os.ErrInvalid
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || !localPathSyntax(resolved) {
		return "", os.ErrInvalid
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	return resolved, nil
}

func localPathSyntax(path string) bool {
	slash := strings.ReplaceAll(path, "\\", "/")
	return !strings.HasPrefix(slash, "//") && !strings.Contains(slash, "://") &&
		!strings.ContainsAny(path, "\x00\r\n") && (filepath.VolumeName(path) == "" || filepath.IsAbs(path))
}
