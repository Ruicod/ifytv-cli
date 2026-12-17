package episodeqa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxSpeechModelBytes = 2 << 30
	maxSpeechDurationMS = 20 * 60 * 1000
	speechToolTimeout   = 3 * time.Minute
	speechWindowSlackMS = 180
)

type speechSegment struct {
	start, end int64
	text       string
}

type speechFinding struct {
	kind string
	text string
}

func recognizeDialogue(ctx context.Context, spec auditSpec, media string, duration int64) ([]speechFinding, string) {
	if spec.SpeechModel == "" {
		return nil, ""
	}
	if !hasUnobservedTranscript(spec.Lines) {
		return nil, "not_needed"
	}
	if spec.speechModelPath == "" {
		return nil, "model_unavailable"
	}
	if duration <= 0 || duration > maxSpeechDurationMS {
		return nil, "duration_unavailable_or_too_long"
	}

	recognition, cancel := context.WithTimeout(ctx, speechToolTimeout)
	defer cancel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, "filter_unavailable"
	}
	filterHelp, err := runTool(recognition, ffmpeg, []string{"-hide_banner", "-h", "filter=whisper"})
	if err != nil {
		return nil, speechToolFailure(recognition)
	}
	if !bytes.Contains(filterHelp, []byte("Filter whisper")) {
		return nil, "filter_unavailable"
	}
	dir, err := os.MkdirTemp("", "ifytv-audit-speech-")
	if err != nil {
		return nil, "model_staging_failed"
	}
	defer os.Remove(dir)
	model := filepath.Join(dir, "speech.ggml")
	defer os.Remove(model)
	if status := stageSpeechModel(recognition, spec.speechModelPath, model); status != "" {
		return nil, status
	}

	// Filter options are passed as an argument, with a generated fixed model
	// basename. Neither the user's media path nor model path enters the graph.
	language := primaryLanguage(spec.Language)
	if language == "" || language == "und" {
		language = "auto"
	}
	filter := "aresample=async=1:first_pts=0,whisper=model=speech.ggml:use_gpu=false:queue=15:destination=-:format=srt:language=" + language
	args := append([]string{"-nostdin", "-v", "error", "-xerror", "-threads", "2", "-filter_threads", "1"}, localMP4Input(media)...)
	args = append(args, "-map", "0:a:0", "-vn", "-af", filter, "-t", "1200", "-f", "null", "-")
	// Whisper can log an internal chunk error and still give FFmpeg a clean
	// exit. Preserve only results from a run without error-level output.
	raw, err := runToolAt(recognition, ffmpeg, args, dir, true)
	if err != nil {
		return nil, speechToolFailure(recognition)
	}
	segments, err := parseSpeechSRT(raw)
	if err != nil {
		return nil, "invalid_output"
	}
	findings := speechEvidence(spec.Lines, segments, spec.Language)
	for _, finding := range findings {
		if finding.text != "" {
			return findings, "completed"
		}
	}
	return findings, "insufficient_evidence"
}

func hasUnobservedTranscript(lines []lineSpec) bool {
	for _, line := range lines {
		if line.Observed == nil || line.Observed.Transcript == nil {
			return true
		}
	}
	return false
}

func primaryLanguage(language string) string {
	value, _, _ := strings.Cut(language, "-")
	return strings.ToLower(value)
}

func speechToolFailure(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timed_out"
	}
	return "recognition_failed"
}

func stageSpeechModel(ctx context.Context, sourcePath, targetPath string) string {
	source, err := os.Open(sourcePath)
	if err != nil {
		return "model_unavailable"
	}
	defer source.Close()
	stat, err := source.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 4 || stat.Size() > maxSpeechModelBytes {
		return "invalid_model"
	}
	var magic [4]byte
	if _, err := io.ReadFull(source, magic[:]); err != nil || binary.LittleEndian.Uint32(magic[:]) != 0x67676d6c {
		return "invalid_model"
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "model_unavailable"
	}
	target, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "model_staging_failed"
	}
	_, copyErr := io.CopyN(target, contextReader{ctx, source}, stat.Size())
	closeErr := target.Close()
	if ctx.Err() != nil {
		return speechToolFailure(ctx)
	}
	if copyErr != nil || closeErr != nil {
		return "model_staging_failed"
	}
	return ""
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p)
}

func parseSpeechSRT(raw []byte) ([]speechSegment, error) {
	malformed := errors.New("invalid Whisper SRT")
	if len(raw) > maxToolOutputBytes || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, malformed
	}
	payload := strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(string(raw), "\ufeff"), "\r\n", "\n"))
	if payload == "" {
		return nil, nil
	}
	lines := strings.Split(payload, "\n")
	var result []speechSegment
	for i := 0; i < len(lines); {
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		number, err := strconv.Atoi(strings.TrimSpace(lines[i]))
		if err != nil || number < 0 || i+2 >= len(lines) {
			return nil, malformed
		}
		start, end, ok := strings.Cut(lines[i+1], " --> ")
		left, leftOK := srtTimestamp(strings.TrimSpace(start))
		right, rightOK := srtTimestamp(strings.TrimSpace(end))
		if !ok || !leftOK || !rightOK || left >= right || (len(result) > 0 && left < result[len(result)-1].start) {
			return nil, malformed
		}
		i += 2
		first := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		subtitle := strings.TrimSpace(strings.Join(lines[first:i], " "))
		if len(subtitle) > 16<<10 {
			return nil, malformed
		}
		result = append(result, speechSegment{left, right, subtitle})
	}
	return result, nil
}

func srtTimestamp(value string) (int64, bool) {
	if len(value) != 12 || value[2] != ':' || value[5] != ':' || value[8] != ',' {
		return 0, false
	}
	var parts [4]int64
	for i, digits := range []string{value[:2], value[3:5], value[6:8], value[9:]} {
		for _, digit := range digits {
			if digit < '0' || digit > '9' {
				return 0, false
			}
			parts[i] = parts[i]*10 + int64(digit-'0')
		}
	}
	if parts[1] >= 60 || parts[2] >= 60 {
		return 0, false
	}
	ms := (parts[0]*3600+parts[1]*60+parts[2])*1000 + parts[3]
	return ms, ms <= maxSpeechDurationMS+1000
}

func speechEvidence(lines []lineSpec, segments []speechSegment, language string) []speechFinding {
	findings := make([]speechFinding, len(lines))
	assigned := make([][]speechSegment, len(lines))
	ambiguous := make([]bool, len(lines))
	for _, segment := range segments {
		if !hasRecognizedWords(segment.text) {
			continue
		}
		var overlapping []int
		for index, line := range lines {
			if segment.end > *line.StartMS && segment.start < *line.EndMS {
				overlapping = append(overlapping, index)
			}
		}
		if len(overlapping) == 1 {
			index := overlapping[0]
			line := lines[index]
			if segment.start >= *line.StartMS-speechWindowSlackMS && segment.end <= *line.EndMS+speechWindowSlackMS {
				assigned[index] = append(assigned[index], segment)
				continue
			}
		}
		for _, index := range overlapping {
			ambiguous[index] = true
		}
	}

	separator := " "
	switch primaryLanguage(language) {
	case "zh", "ja", "yue":
		separator = ""
	}
	for i, line := range lines {
		if line.Observed != nil && line.Observed.Transcript != nil {
			continue
		}
		if ambiguous[i] {
			findings[i].kind = "ambiguous"
			continue
		}
		if len(assigned[i]) == 0 {
			findings[i].kind = "insufficient_evidence"
			continue
		}
		var part []string
		var lastEnd int64
		for _, segment := range assigned[i] {
			if segment.start < lastEnd {
				ambiguous[i] = true
				break
			}
			part = append(part, segment.text)
			lastEnd = segment.end
		}
		actual := strings.Join(part, separator)
		if ambiguous[i] || len(actual) > 16<<10 {
			findings[i].kind = "ambiguous"
			continue
		}
		findings[i] = speechFinding{kind: "text_mismatch_candidate", text: actual}
		if normalizeText(actual) == normalizeText(line.Text) {
			findings[i].kind = "matched"
		}
	}
	return findings
}

func hasRecognizedWords(value string) bool {
	// Whisper non-speech placeholders such as [BLANK_AUDIO] are not dialogue.
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return false
	}
	return normalizeText(value) != ""
}
