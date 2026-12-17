package mediatool

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFrameUsesVideoTrackWhenCoverComesFirst(t *testing.T) {
	tools := requireTools(t)
	dir := t.TempDir()
	clip, frame := filepath.Join(dir, "cover.mp4"), filepath.Join(dir, "frame.png")
	cmd := exec.Command(tools.FFmpeg, "-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "color=blue:size=160x120:duration=0.5", "-f", "lavfi", "-i", "color=red:size=32x32",
		"-map", "0:v", "-map", "1:v", "-c:v:0", "libx264", "-c:v:1", "mjpeg",
		"-frames:v:1", "1", "-disposition:v:1", "attached_pic", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create clip with cover: %v %s", err, out)
	}
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	// Put the cover metadata first inside moov so FFprobe enumerates the
	// cover before the video track. Reordering leaves sample offsets intact.
	findBox := func(boxes []byte, name string) (int, int) {
		for at := 0; at+8 <= len(boxes); {
			size := int(binary.BigEndian.Uint32(boxes[at:]))
			if size < 8 || size > len(boxes)-at {
				break
			}
			if string(boxes[at+4:at+8]) == name {
				return at, at + size
			}
			at += size
		}
		t.Fatalf("fixture is missing MP4 box %s", name)
		return 0, 0
	}
	start, end := findBox(data, "moov")
	children := data[start+8 : end]
	first, after := findBox(children, "udta")
	metadata := append([]byte(nil), children[first:after]...)
	copy(children[len(metadata):], children[:first])
	copy(children, metadata)
	if err := os.WriteFile(clip, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tools.Frame(context.Background(), clip, "first", frame); err != nil {
		t.Fatal(err)
	}
	img, err := LoadImage(context.Background(), frame)
	if err != nil {
		t.Fatal(err)
	}
	if img.Rect.Dx() != 160 || img.Rect.Dy() != 120 {
		t.Fatalf("got %v, want the 160x120 video frame", img.Rect)
	}
}

func requireTools(t *testing.T) Tools {
	t.Helper()
	tools, err := FindTools()
	if err != nil {
		t.Skip("ffmpeg/ffprobe not on PATH")
	}
	return tools
}

// makeClip renders a short H.264/AAC test clip with lavfi. Stereo audio has
// different left and right channels so the side (background) stem is not silent.
func makeClip(t *testing.T, tools Tools, path string, seconds string, audio string, extra ...string) {
	t.Helper()
	args := []string{"-hide_banner", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=30:duration=" + seconds}
	switch audio {
	case "stereo":
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration="+seconds, "-f", "lavfi", "-i", "sine=frequency=660:duration="+seconds,
			"-filter_complex", "[1:a][2:a]join=inputs=2:channel_layout=stereo[a]", "-map", "0:v", "-map", "[a]")
	case "mono":
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration="+seconds, "-map", "0:v", "-map", "1:a")
	}
	args = append(args, extra...)
	args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "15", "-c:a", "aac", "-shortest", path)
	if out, err := exec.Command(tools.FFmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("make clip: %v %s", err, out)
	}
}

func TestVideoTools(t *testing.T) {
	tools := requireTools(t)
	ctx := context.Background()
	dir := t.TempDir()
	clip := filepath.Join(dir, "clip.mp4")
	makeClip(t, tools, clip, "2", "stereo")
	silent := filepath.Join(dir, "silent.mp4")
	makeClip(t, tools, silent, "1", "")

	for _, tc := range []struct {
		name, at string
		ok       bool
	}{{"first", "first", true}, {"last", "last", true}, {"middle", "1.2", true}, {"past", "5", false}, {"bad", "x", false}} {
		out := filepath.Join(dir, "frame-"+tc.name+".png")
		err := tools.Frame(ctx, clip, tc.at, out)
		if (err == nil) != tc.ok {
			t.Fatalf("frame %s: %v", tc.name, err)
		}
		if tc.ok {
			img, err := LoadImage(ctx, out)
			if err != nil || img.Rect.Dx() != 160 || img.Rect.Dy() != 120 {
				t.Fatalf("frame %s not a 160x120 PNG: %v", tc.name, err)
			}
		}
	}
	if err := tools.Frame(ctx, clip, "first", filepath.Join(dir, "frame-first.png")); err == nil {
		t.Fatal("frame overwrote an existing output")
	}

	for _, tc := range []struct {
		name         string
		start, end   int64
		mode, want   string
		out          string
		wantDuration float64
	}{
		{"copy from start", 0, 1000, "auto", "copy", "t1.mp4", 1},
		{"keyframe copy", 500, 1500, "auto", "copy", "t2.mp4", 1}, // -g 15 at 30 fps: keyframe every 0.5 s
		{"exact encode", 700, 1600, "auto", "encode", "t3.mp4", 0.9},
		{"other container", 0, 1000, "auto", "encode", "t4.mov", 1},
	} {
		out := filepath.Join(dir, tc.out)
		mode, err := tools.Trim(ctx, clip, tc.start, tc.end, out, tc.mode)
		if err != nil || mode != tc.want {
			t.Fatalf("%s: mode %q err %v", tc.name, mode, err)
		}
		info, err := tools.Probe(ctx, out)
		if err != nil || !info.HasVideo || !info.HasAudio || info.DurationSec < tc.wantDuration-0.15 || info.DurationSec > tc.wantDuration+0.15 {
			t.Fatalf("%s: duration %.3f err %v", tc.name, info.DurationSec, err)
		}
	}
	if _, err := tools.Trim(ctx, clip, 1500, 1000, filepath.Join(dir, "bad.mp4"), "auto"); err == nil {
		t.Fatal("reversed range accepted")
	}

	cropped := filepath.Join(dir, "crop.mp4")
	if err := tools.CropVideo(ctx, clip, Rect{0.5, 0, 0.5, 0.5}, true, cropped); err != nil {
		t.Fatal(err)
	}
	if info, _ := tools.Probe(ctx, cropped); info.Width != 80 || info.Height != 60 {
		t.Fatalf("crop size %dx%d", info.Width, info.Height)
	}

	audio := filepath.Join(dir, "audio.wav")
	if err := tools.ExtractAudio(ctx, clip, audio); err != nil {
		t.Fatal(err)
	}
	if info, _ := tools.Probe(ctx, audio); info.HasVideo || !info.HasAudio || info.Channels != 2 {
		t.Fatalf("extracted audio %+v", info)
	}
	if err := tools.ExtractAudio(ctx, silent, filepath.Join(dir, "none.wav")); err == nil || err.(*Error).Code != "no_audio_track" {
		t.Fatalf("missing audio track not reported: %v", err)
	}
	if mode, err := tools.Trim(ctx, audio, 200, 700, filepath.Join(dir, "audio-trim.mp3"), "auto"); err != nil || mode != "audio" {
		t.Fatalf("audio trim: %v", err)
	}

	frame, tail := filepath.Join(dir, "last.png"), filepath.Join(dir, "tail.mp4")
	if err := tools.Tail(ctx, clip, 0.5, frame, tail); err != nil {
		t.Fatal(err)
	}
	if info, _ := tools.Probe(ctx, tail); info.DurationSec < 0.4 || info.DurationSec > 0.65 {
		t.Fatalf("tail duration %.3f", info.DurationSec)
	}

	joined := filepath.Join(dir, "joined.mp4")
	if err := tools.Concat(ctx, []string{clip, silent, cropped}, joined); err != nil {
		t.Fatal(err)
	}
	if info, _ := tools.Probe(ctx, joined); info.Width != 160 || info.Height != 120 || !info.HasAudio || info.DurationSec < 4.8 || info.DurationSec > 5.3 {
		t.Fatalf("concat result %+v", info)
	}
}

func TestScenesAndStems(t *testing.T) {
	tools := requireTools(t)
	ctx := context.Background()
	dir := t.TempDir()
	cuts := filepath.Join(dir, "cuts.mp4")
	out, err := exec.Command(tools.FFmpeg, "-hide_banner", "-v", "error", "-y",
		"-filter_complex", "color=c=red:s=160x120:d=1:r=30[a];color=c=blue:s=160x120:d=1.5:r=30[b];testsrc=s=160x120:d=1:r=30[c];[a][b][c]concat=n=3[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p", cuts).CombinedOutput()
	if err != nil {
		t.Fatalf("make cuts: %v %s", err, out)
	}
	shots, _, err := tools.Scenes(ctx, cuts, 0.3, 300)
	if err != nil {
		t.Fatal(err)
	}
	if len(shots) != 3 || abs(shots[1].StartMS-1000) > 50 || abs(shots[2].StartMS-2500) > 50 || shots[2].EndMS < 3400 {
		t.Fatalf("unexpected shots %+v", shots)
	}

	stereo := filepath.Join(dir, "stereo.mp4")
	makeClip(t, tools, stereo, "1", "stereo")
	vocals, background := filepath.Join(dir, "vocals.wav"), filepath.Join(dir, "background.wav")
	if err := tools.Stems(ctx, stereo, vocals, background); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{vocals, background} {
		info, err := tools.Probe(ctx, path)
		if err != nil || info.Channels != 2 || info.DurationSec < 0.9 {
			t.Fatalf("stem %s: %+v %v", filepath.Base(path), info, err)
		}
	}
	mono := filepath.Join(dir, "mono.mp4")
	makeClip(t, tools, mono, "1", "mono")
	err = tools.Stems(ctx, mono, filepath.Join(dir, "v2.wav"), filepath.Join(dir, "b2.wav"))
	if e, ok := IsMediaError(err); !ok || e.Code != "audio_not_stereo" {
		t.Fatalf("mono input not rejected clearly: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "v2.wav")); err == nil {
		t.Fatal("mono rejection left a partial stem")
	}
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
