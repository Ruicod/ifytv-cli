package episode

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestExportTimelineTrimAndAudioLayers(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	ff(t, dir, "-f", "lavfi", "-i", "color=c=red:s=160x90:r=30:d=0.4",
		"-f", "lavfi", "-i", "color=c=blue:s=160x90:r=30:d=0.4",
		"-f", "lavfi", "-i", "sine=frequency=330:sample_rate=48000:duration=0.8",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[picture]", "-map", "[picture]", "-map", "2:a",
		"-c:v", "libx264", "-threads", "1", "-c:a", "aac", "-pix_fmt", "yuv420p", "two colors.mp4")
	tone(t, filepath.Join(dir, "music.wav"), 880, 300)
	tone(t, filepath.Join(dir, "voice.wav"), 440, 100)
	spec := writeSpec(t, dir, `{
		"ratio":"16:9",
		"clips":[
			{"video":"two colors.mp4","in_ms":400,"out_ms":800,"keep_original_audio":true,"original_audio_gain_db":-6,
			 "dialogue":[{"audio":"voice.wav","start_ms":100,"end_ms":250,"text":"FIRST"}]},
			{"video":"two colors.mp4","in_ms":0,"out_ms":400}
		],
		"audio_tracks":[{"audio":"music.wav","start_ms":300,"in_ms":50,"out_ms":250,"gain_db":-6}]
	}`)
	out := filepath.Join(dir, "episode.mp4")
	result, err := Export(context.Background(), spec, out)
	if err != nil || result.Shots != 2 || result.DurationMS != 800 {
		t.Fatalf("timeline export = %+v, %v", result, err)
	}
	frame := func(at string) []byte {
		return ff(t, dir, "-ss", at, "-i", out, "-frames:v", "1", "-vf", "scale=160:90", "-pix_fmt", "rgb24", "-threads", "1", "-f", "rawvideo", "pipe:1")
	}
	first, second := frame("0.05"), frame("0.55")
	pixel := (45*160 + 80) * 3
	if len(first) <= pixel+2 || len(second) <= pixel+2 || first[pixel+2] < 150 || second[pixel] < 150 {
		t.Fatal("trimmed blue clip must play before the red clip")
	}
	audio := ff(t, dir, "-i", out, "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-c:a", "pcm_s16le", "-f", "s16le", "pipe:1")
	if original := toneLevel(audio, 30, 85, 330); original < 0.03 || original > 0.09 {
		t.Fatalf("original clip audio gain = %f", original)
	}
	if voice := toneLevel(audio, 130, 180, 440); voice < 0.1 {
		t.Fatalf("dialogue missing in the mixed output: %f", voice)
	}
	if left, right := toneLevel(audio, 330, 380, 880), toneLevel(audio, 425, 475, 880); left < 0.08 || right < 0.08 {
		t.Fatalf("global audio did not survive the clip boundary: %f, %f", left, right)
	}
	if audioLevel := toneLevel(audio, 550, 650, 330) + toneLevel(audio, 550, 650, 880); audioLevel > 0.02 {
		t.Fatalf("an audio track leaked past its clip or timeline window: %f", audioLevel)
	}
}

func TestExportTimelineMoreThan24ClipsAnd120Seconds(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	ff(t, dir, "-f", "lavfi", "-i", "color=c=red:s=160x90:r=30:d=5.2",
		"-c:v", "libx264", "-threads", "1", "-pix_fmt", "yuv420p", "shot.mp4")
	clips := make([]map[string]any, 26)
	for i := range clips {
		clips[i] = map[string]any{"video": "shot.mp4", "in_ms": 0, "out_ms": 5001}
	}
	body, err := json.Marshal(map[string]any{"ratio": "16:9", "clips": clips})
	if err != nil {
		t.Fatal(err)
	}
	path := writeSpec(t, dir, string(body))
	result, err := Export(context.Background(), path, filepath.Join(dir, "episode.mp4"))
	if err != nil || result.Shots != len(clips) || result.DurationMS != 130_026 || result.Bytes < 1 {
		t.Fatalf("long timeline export = %+v, %v", result, err)
	}
}

func TestExportTimelineRejectsLayerOutsideOrShorterThanWindow(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	makeVideo(t, dir, "shot.mp4", "red")
	tone(t, filepath.Join(dir, "one.wav"), 440, 100)
	const front = `{"ratio":"16:9","clips":[{"video":"shot.mp4","in_ms":0,"out_ms":700}],"audio_tracks":[`
	out := filepath.Join(dir, "result.mp4")
	path := writeSpec(t, dir, front+`{"audio":"one.wav","start_ms":650,"out_ms":100}]}`)
	_, err := Export(context.Background(), path, out)
	requireError(t, err, "invalid_episode_spec")
	path = writeSpec(t, dir, front+`{"audio":"one.wav","start_ms":0,"out_ms":250}]}`)
	_, err = Export(context.Background(), path, out)
	requireError(t, err, "audio_track_too_short")
	requireAbsent(t, out)
}
