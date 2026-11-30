package episodeqa

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseWhisperSRTPreservesTimeAndText(t *testing.T) {
	data := []byte("\xef\xbb\xbf0\r\n00:00:00,100 --> 00:00:00,920\r\n先回家\r\n\r\n1\r\n00:00:01,020 --> 00:00:01,800\r\nThen we\r\ncan talk.\r\n")
	got, err := parseSpeechSRT(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []speechSegment{{100, 920, "先回家"}, {1020, 1800, "Then we can talk."}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("segments = %+v, want %+v", got, want)
	}
}

func TestParseWhisperSRTRejectsMalformedOutput(t *testing.T) {
	for _, raw := range []string{
		"not a subtitle",
		"0\n00:99:00,100 --> 00:00:01,100\ntext",
		"0\n00:00:01,100 --> 00:00:00,100\ntext",
		"0\n00:00:00,100 --> 00:00:01,001\n\x00",
		strings.Repeat(" ", maxToolOutputBytes+1),
	} {
		if _, err := parseSpeechSRT([]byte(raw)); err == nil {
			t.Fatalf("parsed malformed output of %d bytes", len(raw))
		}
	}
}

func TestSpeechEvidenceDoesNotAssignCrossLineSegments(t *testing.T) {
	lines := []lineSpec{
		dialogueWindow("唯一一句", 0, 1000),
		dialogueWindow("两句一起", 1000, 1900),
		dialogueWindow("不能过关", 1900, 2800),
		dialogueWindow("没有证据", 2800, 3500),
		dialogueWindow("真实台词", 4000, 4800),
	}
	segments := []speechSegment{
		{0, 900, "唯一一句。"}, {1200, 2100, "两句一起 不能过关"},
		{4100, 4700, "模型听错"},
	}
	got := speechEvidence(lines, segments, "zh-CN")
	want := []speechFinding{
		{kind: "matched", text: "唯一一句。"},
		{kind: "ambiguous"}, {kind: "ambiguous"}, {kind: "insufficient_evidence"},
		{kind: "text_mismatch_candidate", text: "模型听错"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("speech findings = %+v, want %+v", got, want)
	}
}

func TestSpeechSuggestionNeverCreatesRepairByItself(t *testing.T) {
	spec := dialogueWindow("Hello", 100, 500)
	spec.LineID, spec.ShotID, spec.CharacterID = "a", "shot-1", "speaker"
	machine := MachineReport{HasAudio: true, HasVideo: true, DecodeStatus: "passed", DurationMS: 1000}
	finding := speechFinding{kind: "text_mismatch_candidate", text: "Yellow"}
	result := compareLine(spec, machine, finding)
	if result.Status != "unverified" || result.TranscriptStatus != "unverified" || result.TranscriptSource != "whisper_local" ||
		result.TranscriptFinding != finding.kind || result.ModelTranscript != finding.text || len(result.Reasons) != 0 {
		t.Fatalf("unconfirmed model finding changed repair classification: %+v", result)
	}
	supplied := "Hello"
	spec.Observed = &observation{Transcript: &supplied}
	result = compareLine(spec, machine, finding)
	if result.TranscriptStatus != "passed" || result.TranscriptSource != "supplied_observations" || result.ModelTranscript != "" {
		t.Fatalf("automatic transcript displaced independent evidence: %+v", result)
	}
}

func TestAuditKeepsBaseMeasurementsWhenSpeechModelIsMissing(t *testing.T) {
	media := localFilm(t, true)
	spec := writeSpec(t, filepath.Dir(media), `{
		"media":"final.mp4","speech_model":"not-present.ggml","duration_ms":1000,
		"lines":[{"line_id":"a","shot_id":"shot-1","character_id":"speaker","text":"hello","start_ms":100,"end_ms":500}]
	}`)
	report, err := Audit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if report.Machine.DecodeStatus != "passed" || report.Machine.SpeechRecognitionStatus != "model_unavailable" ||
		report.Lines[0].TranscriptStatus != "unverified" || len(report.Repairs) != 0 {
		t.Fatalf("missing optional speech model masked the base audit: %+v", report)
	}
}

func TestAuditWithLocalWhisperModel(t *testing.T) {
	fixtures := os.Getenv("IFYTV_WHISPER_TEST_FIXTURES")
	if fixtures == "" {
		t.Skip("set IFYTV_WHISPER_TEST_FIXTURES to the directory with model.bin and sample.mp4")
	}
	spec := map[string]any{
		"media": filepath.Join(fixtures, "sample.mp4"), "speech_model": filepath.Join(fixtures, "model.bin"), "language": "en",
		"lines": []map[string]any{{
			"line_id": "a", "shot_id": "shot-1", "character_id": "jfk", "start_ms": 0, "end_ms": 10600,
			"text": "And so my fellow Americans ask not what your country can do for you, ask what you can do for your country.",
		}},
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Audit(context.Background(), writeSpec(t, t.TempDir(), string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if result.Machine.SpeechRecognitionStatus != "completed" || len(result.Lines) != 1 {
		t.Fatalf("recognition did not complete: %+v", result)
	}
	line := result.Lines[0]
	if line.TranscriptStatus != "passed" || line.TranscriptSource != "whisper_local" ||
		line.SpeakerStatus != "unverified" || line.MouthStatus != "unverified" || len(result.Repairs) != 0 {
		t.Fatalf("local model transcript was not associated with the planned line: %+v", result)
	}
}

func dialogueWindow(text string, start, end int64) lineSpec {
	return lineSpec{Text: text, StartMS: &start, EndMS: &end}
}
