package episodeqa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAuditUsesIndependentEvidenceAndReturnsOnlyAffectedShots(t *testing.T) {
	media := localFilm(t, true)
	spec := writeSpec(t, filepath.Dir(media), `{
		"media":"final.mp4","duration_ms":1000,"language":"zh-CN","timing_tolerance_ms":40,
		"lines":[
			{"line_id":"line-1","shot_id":"shot-1","character_id":"mei","text":"你好，张伟！","start_ms":50,"end_ms":300,
			 "observed":{"transcript":"你好张伟","character_id":"mei","mouth_start_ms":85,"mouth_end_ms":320}},
			{"line_id":"line-2","shot_id":"shot-2","character_id":"wei","text":"你也好","start_ms":350,"end_ms":600,
			 "observed":{"transcript":"我们走吧","character_id":"mei","mouth_start_ms":500,"mouth_end_ms":590}},
			{"line_id":"line-3","shot_id":"shot-2","character_id":"wei","text":"再见","start_ms":650,"end_ms":800,
			 "observed":{"transcript":"再见"}},
			{"line_id":"line-4","shot_id":"shot-3","character_id":"mei","text":"明天再说","start_ms":850,"end_ms":990}
		]
	}`)
	report, err := Audit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if report.Media != "final.mp4" || report.Status != "failed" || report.Machine.DecodeStatus != "passed" ||
		report.Machine.DurationStatus != "passed" || report.Machine.DurationMS != 1000 ||
		report.Machine.DecodedDurationMS <= 0 || !report.Machine.HasVideo || !report.Machine.HasAudio {
		t.Fatalf("media was not measured independently: %+v", report)
	}
	if report.Machine.Language != "zh-CN" || report.Machine.LanguageSource != "declared" ||
		report.Machine.TranscriptSignal != "supplied_observations" || report.Machine.SpeakerSignal != "supplied_observations" ||
		report.Machine.MouthSignal != "supplied_observations" || report.Machine.VoiceTimbreSignal != "unverified" {
		t.Fatalf("unexpected evidence claims: %+v", report.Machine)
	}
	if len(report.Lines) != 4 {
		t.Fatalf("wrong line count: %+v", report.Lines)
	}
	if line := report.Lines[0]; line.Status != "passed" || line.TranscriptStatus != "passed" ||
		line.SpeakerStatus != "passed" || line.MouthStatus != "passed" {
		t.Fatalf("matching evidence failed: %+v", line)
	}
	if line := report.Lines[1]; line.Status != "failed" || line.TranscriptStatus != "failed" ||
		line.SpeakerStatus != "failed" || line.MouthStatus != "failed" {
		t.Fatalf("mismatches were not detected: %+v", line)
	}
	if line := report.Lines[2]; line.Status != "unverified" || line.TranscriptStatus != "passed" ||
		line.SpeakerStatus != "unverified" || line.MouthStatus != "unverified" {
		t.Fatalf("partial evidence was overstated: %+v", line)
	}
	if line := report.Lines[3]; line.Status != "unverified" || line.TranscriptStatus != "unverified" ||
		line.SpeakerStatus != "unverified" || line.MouthStatus != "unverified" {
		t.Fatalf("missing evidence was overstated: %+v", line)
	}
	wantRepairs := []ShotRepair{{
		ShotID: "shot-2", LineIDs: []string{"line-2"},
		Reasons: []string{"transcript_mismatch", "speaker_mismatch", "mouth_timing_mismatch"},
	}}
	if !reflect.DeepEqual(report.Repairs, wantRepairs) {
		t.Fatalf("repairs = %+v, want %+v", report.Repairs, wantRepairs)
	}
}

func TestAuditIdentifiesMissingAudioAndMeasuresDuration(t *testing.T) {
	media := localFilm(t, false)
	spec := writeSpec(t, filepath.Dir(media), `{
		"media":"final.mp4","duration_ms":1300,"duration_tolerance_ms":40,
		"lines":[{"line_id":"line-1","shot_id":"shot-1","character_id":"mei","text":"Greetings",
		 "start_ms":30,"end_ms":300,"observed":{"transcript":"Greetings","character_id":"mei"}}]
	}`)
	report, err := Audit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "failed" || report.Machine.DecodeStatus != "passed" ||
		report.Machine.HasAudio || report.Machine.DurationStatus != "failed" || report.Machine.Language != "und" {
		t.Fatalf("missing audio or duration went undetected: %+v", report)
	}
	want := []ShotRepair{{ShotID: "shot-1", LineIDs: []string{"line-1"}, Reasons: []string{"audio_missing"}}}
	if !reflect.DeepEqual(report.Repairs, want) {
		t.Fatalf("missing audio should only affect the corresponding shot: %+v", report)
	}
}

func TestAuditUsesSuppliedVoiceMatchOnlyForItsLine(t *testing.T) {
	media := localFilm(t, true)
	spec := writeSpec(t, filepath.Dir(media), `{
		"media":"final.mp4",
		"lines":[
			{"line_id":"line-1","shot_id":"shot-1","character_id":"mei","text":"Greetings","start_ms":30,"end_ms":300,
			 "observed":{"transcript":"Greetings","character_id":"mei","mouth_start_ms":30,"mouth_end_ms":300,"voice_matches_reference":false}},
			{"line_id":"line-2","shot_id":"shot-2","character_id":"mei","text":"Later","start_ms":320,"end_ms":600}
		]
	}`)
	report, err := Audit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if report.Machine.VoiceTimbreSignal != "supplied_observations" || report.Lines[0].VoiceStatus != "failed" ||
		report.Lines[0].SpeakerStatus != "passed" || report.Lines[1].VoiceStatus != "unverified" {
		t.Fatalf("voice evidence was not distinguished from speaker identity: %+v", report)
	}
	want := []ShotRepair{{ShotID: "shot-1", LineIDs: []string{"line-1"}, Reasons: []string{"voice_mismatch"}}}
	if !reflect.DeepEqual(report.Repairs, want) {
		t.Fatalf("voice repair targeted an unrelated line: %+v", report)
	}
}

func TestAuditRequiresDecodableMediaPayload(t *testing.T) {
	media := localFilm(t, true)
	data, err := os.ReadFile(media)
	if err != nil {
		t.Fatal(err)
	}
	mdat := bytes.Index(data, []byte("mdat"))
	if mdat < 4 || mdat+4 >= len(data) {
		t.Fatal("synthetic MP4 has no media block")
	}
	end := mdat - 4 + int(binary.BigEndian.Uint32(data[mdat-4:mdat]))
	if end <= mdat+4 || end > len(data) {
		t.Fatal("synthetic MP4 has an invalid media block")
	}
	// Preserve the container and track metadata, but corrupt the media payload.
	clear(data[mdat+4 : end])
	if err := os.WriteFile(media, data, 0600); err != nil {
		t.Fatal(err)
	}
	spec := writeSpec(t, filepath.Dir(media), `{"media":"final.mp4","duration_ms":1000,"lines":[]}`)
	report, err := Audit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "failed" || report.Machine.DecodeStatus != "failed" ||
		report.Machine.DurationStatus != "unverified" || report.Machine.DecodedDurationMS != 0 ||
		len(report.Repairs) != 0 {
		t.Fatalf("corrupt payload must not have a verified duration: %+v", report)
	}
	// Some FFprobe builds identify damaged media before returning its header
	// measurements. In either case, a header measurement is metadata only.
	if report.Machine.DurationMS != 0 &&
		(report.Machine.DurationMS != 1000 || report.Machine.DurationSignal != "ffprobe_container") {
		t.Fatalf("unexpected container metadata for corrupt payload: %+v", report.Machine)
	}
}

func TestAuditRejectsInvalidSpecBeforeCallingMediaTools(t *testing.T) {
	cases := []struct {
		name string
		json string
		path string
	}{
		{"remote input", `{"media":"https://example.invalid/movie.mp4","lines":[]}`, "media"},
		{"remote model", `{"media":"final.mp4","speech_model":"https://example.invalid/model.bin","lines":[]}`, "speech_model"},
		{"missing lines", `{"media":"final.mp4"}`, "lines"},
		{"missing start", `{"media":"final.mp4","lines":[{"line_id":"a","shot_id":"s","character_id":"m","text":"hi","end_ms":20}]}`, "lines[0].start_ms"},
		{"negative observation", `{"media":"final.mp4","lines":[{"line_id":"a","shot_id":"s","character_id":"m","text":"hi","start_ms":0,"end_ms":20,"observed":{"mouth_start_ms":-1}}]}`, "lines[0].observed.mouth_start_ms"},
		{"invalid tolerance", `{"media":"final.mp4","duration_tolerance_ms":999999,"lines":[]}`, "duration_tolerance_ms"},
		{"unknown field", `{"media":"final.mp4","lines":[],"made_up":10}`, "specification"},
		{"bad encoding", "\"" + string([]byte{0xff}) + "\"", "specification"},
		{"excess size", strings.Repeat(" ", 1<<20) + `{"media":"final.mp4","lines":[]}`, "specification"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Audit(context.Background(), writeSpec(t, t.TempDir(), tc.json))
			var problem *Error
			if !errors.As(err, &problem) || problem.Code != "invalid_episode_audit_spec" || !strings.Contains(problem.Message, tc.path) {
				t.Fatalf("Audit error = %v, want an invalid spec at %s", err, tc.path)
			}
		})
	}
}

func localFilm(t *testing.T, audio bool) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg is unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("FFprobe is unavailable")
	}
	path := filepath.Join(t.TempDir(), "final.mp4")
	args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=color=red:size=96x96:rate=20:duration=1"}
	if audio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=400:sample_rate=48000:duration=1", "-c:a", "aac")
	}
	args = append(args, "-c:v", "mpeg4", "-movflags", "+faststart", path)
	if log, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("make synthetic MP4: %v\n%s", err, log)
	}
	return path
}

func writeSpec(t *testing.T, dir, data string) string {
	t.Helper()
	path := filepath.Join(dir, "audit.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
