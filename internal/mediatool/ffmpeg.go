package mediatool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Tools locates the system FFmpeg and FFprobe, the same binaries episode export uses.
type Tools struct{ FFmpeg, FFprobe string }

// FindTools looks both binaries up on PATH.
func FindTools() (Tools, error) {
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		return Tools{}, fail("ffmpeg_unavailable", "Install FFmpeg and FFprobe and make both available on PATH.")
	}
	return Tools{ffmpeg, ffprobe}, nil
}

// fileArg pins the file protocol so a path is never read as an option or URL.
func fileArg(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return "file:" + path
}

func (t Tools) run(ctx context.Context, args ...string) error {
	_, err := t.runLog(ctx, "error", args...)
	return err
}

func (t Tools) runLog(ctx context.Context, level string, args ...string) (string, error) {
	full := append([]string{"-hide_banner", "-nostdin", "-v", level, "-n"}, args...)
	cmd := exec.CommandContext(ctx, t.FFmpeg, full...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fail("ffmpeg_failed", "FFmpeg failed: %s", lastLine(stderr.String()))
	}
	return stderr.String(), nil
}

func lastLine(log string) string {
	lines := strings.Split(strings.TrimSpace(log), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	return "no diagnostic output"
}

// Info summarizes the streams of a media file.
type Info struct {
	DurationSec float64
	HasVideo    bool
	HasAudio    bool
	Width       int
	Height      int
	Channels    int
}

// DurationMS returns the duration rounded to milliseconds.
func (i Info) DurationMS() int64 { return int64(math.Round(i.DurationSec * 1000)) }

// Probe reads stream types, size, channels and duration with ffprobe.
func (t Tools) Probe(ctx context.Context, path string) (Info, error) {
	var info Info
	out, err := exec.CommandContext(ctx, t.FFprobe, "-v", "error", "-show_entries",
		"format=duration:stream=codec_type,width,height,channels,duration:stream_disposition=attached_pic",
		"-of", "json", fileArg(path)).Output()
	if err != nil {
		if ctx.Err() != nil {
			return info, ctx.Err()
		}
		return info, fail("invalid_media", "FFprobe cannot read %s.", filepath.Base(path))
	}
	var probe struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType   string `json:"codec_type"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			Channels    int    `json:"channels"`
			Duration    string `json:"duration"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &probe) != nil {
		return info, fail("invalid_media", "FFprobe returned unreadable stream data for %s.", filepath.Base(path))
	}
	info.DurationSec, _ = strconv.ParseFloat(probe.Format.Duration, 64)
	for _, s := range probe.Streams {
		switch {
		case s.CodecType == "video" && s.Disposition.AttachedPic == 0 && !info.HasVideo:
			info.HasVideo, info.Width, info.Height = true, s.Width, s.Height
		case s.CodecType == "audio" && !info.HasAudio:
			info.HasAudio, info.Channels = true, s.Channels
		}
		if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && info.DurationSec <= 0 {
			info.DurationSec = d
		}
	}
	if math.IsNaN(info.DurationSec) || math.IsInf(info.DurationSec, 0) || info.DurationSec < 0 {
		info.DurationSec = 0
	}
	return info, nil
}

// produce runs fn against a temporary name next to out and publishes the
// result only when it is complete and nonempty.
func produce(out string, fn func(temp string) error) error {
	if err := ensureNew(out); err != nil {
		return err
	}
	temp, err := tempBeside(out)
	if err != nil {
		return err
	}
	os.Remove(temp) // FFmpeg runs with -n and must create the file itself.
	if err := fn(temp); err != nil {
		os.Remove(temp)
		return err
	}
	if info, err := os.Stat(temp); err != nil || info.Size() == 0 {
		os.Remove(temp)
		return fail("ffmpeg_failed", "FFmpeg produced no output for %s.", filepath.Base(out))
	}
	return publish(temp, out)
}

func seconds(ms int64) string { return strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64) }

var fastH264 = []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p"}

func audioCodec(path string) ([]string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav":
		return []string{"-c:a", "pcm_s16le"}, nil
	case ".mp3":
		return []string{"-c:a", "libmp3lame", "-q:a", "2"}, nil
	case ".m4a":
		return []string{"-c:a", "aac", "-b:a", "192k"}, nil
	}
	return nil, fail("invalid_output", "Write audio as .wav, .mp3 or .m4a.")
}

func videoOutput(path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mov":
		return nil
	}
	return fail("invalid_output", "Write video as .mp4 or .mov.")
}

// Frame saves one video frame as PNG. at is "first", "last" or seconds.
func (t Tools) Frame(ctx context.Context, in, at, out string) error {
	if !strings.EqualFold(filepath.Ext(out), ".png") {
		return fail("invalid_output", "Frames are saved as PNG. Use an output path ending in .png.")
	}
	info, err := t.Probe(ctx, in)
	if err != nil {
		return err
	}
	if !info.HasVideo {
		return fail("no_video_track", "%s has no video track.", filepath.Base(in))
	}
	var args []string
	switch at {
	case "first", "0":
		args = []string{"-i", fileArg(in), "-map", "0:v:0", "-frames:v", "1"}
	case "last":
		back := math.Min(1, math.Max(info.DurationSec, 0.05))
		args = []string{"-sseof", "-" + strconv.FormatFloat(back, 'f', 3, 64), "-i", fileArg(in), "-map", "0:v:0", "-update", "1"}
	default:
		sec, perr := strconv.ParseFloat(at, 64)
		if perr != nil || sec < 0 || math.IsNaN(sec) || (info.DurationSec > 0 && sec >= info.DurationSec) {
			return fail("invalid_time", "Use --at first, last or a time in seconds inside the %.3f-second video.", info.DurationSec)
		}
		args = []string{"-ss", strconv.FormatFloat(sec, 'f', 3, 64), "-i", fileArg(in), "-map", "0:v:0", "-frames:v", "1"}
	}
	return produce(out, func(temp string) error {
		return t.run(ctx, append(args, "-f", "image2", "-c:v", "png", fileArg(temp))...)
	})
}

func checkRange(info Info, startMS, endMS int64) error {
	limit := info.DurationMS()
	if startMS < 0 || endMS <= startMS || (limit > 0 && startMS >= limit) {
		return fail("invalid_time", "Use 0 <= --start-ms < --end-ms inside the %d ms source.", limit)
	}
	return nil
}

// Trim cuts [startMS, endMS) from a video or audio file. Video uses stream copy
// when mode allows it and the start lands on a keyframe; otherwise it
// re-encodes for an exact cut. It returns "copy", "encode" or "audio".
func (t Tools) Trim(ctx context.Context, in string, startMS, endMS int64, out, mode string) (string, error) {
	info, err := t.Probe(ctx, in)
	if err != nil {
		return "", err
	}
	if err := checkRange(info, startMS, endMS); err != nil {
		return "", err
	}
	if limit := info.DurationMS(); limit > 0 && endMS > limit {
		endMS = limit
	}
	if !info.HasVideo {
		if !info.HasAudio {
			return "", fail("invalid_media", "%s has no audio or video track.", filepath.Base(in))
		}
		codec, err := audioCodec(out)
		if err != nil {
			return "", err
		}
		args := append([]string{"-ss", seconds(startMS), "-i", fileArg(in), "-t", seconds(endMS - startMS), "-map", "0:a:0", "-vn"}, codec...)
		return "audio", produce(out, func(temp string) error { return t.run(ctx, append(args, fileArg(temp))...) })
	}
	if err := videoOutput(out); err != nil {
		return "", err
	}
	sameContainer := strings.EqualFold(filepath.Ext(in), filepath.Ext(out))
	switch mode {
	case "", "auto":
		mode = "encode"
		if sameContainer && (startMS == 0 || t.keyframeAt(ctx, in, startMS)) {
			mode = "copy"
		}
	case "copy":
		if !sameContainer {
			return "", fail("invalid_output", "Stream copy keeps the container. Use the source's extension for --out.")
		}
	case "encode":
	default:
		return "", fail("usage", "Use --mode auto, copy or encode.")
	}
	return mode, produce(out, func(temp string) error {
		return t.run(ctx, t.cutArgs(in, startMS, endMS, mode == "copy", temp)...)
	})
}

func (t Tools) cutArgs(in string, startMS, endMS int64, copyStreams bool, temp string) []string {
	args := []string{"-ss", seconds(startMS), "-i", fileArg(in), "-t", seconds(endMS - startMS), "-map", "0:v:0", "-map", "0:a?"}
	if copyStreams {
		args = append(args, "-c", "copy", "-avoid_negative_ts", "make_zero")
	} else {
		args = append(args, "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1")
		args = append(args, fastH264...)
		args = append(args, "-c:a", "aac", "-b:a", "160k")
	}
	return append(args, "-movflags", "+faststart", fileArg(temp))
}

func (t Tools) keyframeAt(ctx context.Context, in string, ms int64) bool {
	out, err := exec.CommandContext(ctx, t.FFprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", fileArg(in)).Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.Split(strings.TrimSpace(line), ",")
		if len(parts) < 2 || !strings.HasPrefix(parts[1], "K") {
			continue
		}
		if sec, err := strconv.ParseFloat(parts[0], 64); err == nil && math.Abs(sec*1000-float64(ms)) <= 1 {
			return true
		}
	}
	return false
}

// Slice re-encodes [startMS, endMS) of a video for an exact cut.
func (t Tools) Slice(ctx context.Context, in string, startMS, endMS int64, out string) error {
	_, err := t.Trim(ctx, in, startMS, endMS, out, "encode")
	return err
}

// CropVideo crops a normalized rectangle (and optionally mirrors) with the
// same filter chain as the web's editVideoWithFfmpeg.
func (t Tools) CropVideo(ctx context.Context, in string, r Rect, hflip bool, out string) error {
	if err := videoOutput(out); err != nil {
		return err
	}
	info, err := t.Probe(ctx, in)
	if err != nil {
		return err
	}
	if !info.HasVideo {
		return fail("no_video_track", "%s has no video track.", filepath.Base(in))
	}
	ratio := func(v float64) string { return strconv.FormatFloat(math.Min(1, math.Max(0, v)), 'f', 6, 64) }
	filters := []string{fmt.Sprintf("crop=trunc(iw*%s/2)*2:trunc(ih*%s/2)*2:iw*%s:ih*%s", ratio(r.W), ratio(r.H), ratio(r.X), ratio(r.Y))}
	if hflip {
		filters = append(filters, "hflip")
	}
	filters = append(filters, "scale=trunc(iw/2)*2:trunc(ih/2)*2", "setsar=1")
	args := append([]string{"-i", fileArg(in), "-map", "0:v:0", "-map", "0:a?", "-vf", strings.Join(filters, ",")}, fastH264...)
	args = append(args, "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart")
	return produce(out, func(temp string) error { return t.run(ctx, append(args, fileArg(temp))...) })
}

// ExtractAudio writes the first audio track of a video to .wav, .mp3 or .m4a.
func (t Tools) ExtractAudio(ctx context.Context, in, out string) error {
	codec, err := audioCodec(out)
	if err != nil {
		return err
	}
	info, err := t.Probe(ctx, in)
	if err != nil {
		return err
	}
	if !info.HasAudio {
		return fail("no_audio_track", "%s has no audio track.", filepath.Base(in))
	}
	args := append([]string{"-i", fileArg(in), "-map", "0:a:0", "-vn"}, codec...)
	return produce(out, func(temp string) error { return t.run(ctx, append(args, fileArg(temp))...) })
}

// Tail saves the last frame and the last tailSec seconds of a video, the inputs
// of the web's 智能续写 (extend) recipe.
func (t Tools) Tail(ctx context.Context, in string, tailSec float64, frameOut, clipOut string) error {
	info, err := t.Probe(ctx, in)
	if err != nil {
		return err
	}
	if !info.HasVideo || info.DurationSec <= 0 {
		return fail("no_video_track", "%s has no video track with a known duration.", filepath.Base(in))
	}
	if tailSec <= 0 || math.IsNaN(tailSec) {
		return fail("usage", "Use a positive --seconds for the tail slice.")
	}
	if err := ensureNew(frameOut); err != nil {
		return err
	}
	if err := ensureNew(clipOut); err != nil {
		return err
	}
	if err := t.Frame(ctx, in, "last", frameOut); err != nil {
		return err
	}
	end := info.DurationMS()
	start := max(0, end-int64(math.Round(tailSec*1000)))
	return t.Slice(ctx, in, start, end, clipOut)
}

// Concat joins clips into one H.264/AAC MP4 at the first clip's frame size
// (letterboxed), 30 fps and 48 kHz stereo. Clips without audio get silence.
func (t Tools) Concat(ctx context.Context, ins []string, out string) error {
	if len(ins) < 2 || len(ins) > 64 {
		return fail("usage", "Concat needs 2 to 64 --in clips.")
	}
	if !strings.EqualFold(filepath.Ext(out), ".mp4") {
		return fail("invalid_output", "Concat writes .mp4.")
	}
	infos := make([]Info, len(ins))
	anyAudio := false
	for i, in := range ins {
		info, err := t.Probe(ctx, in)
		if err != nil {
			return err
		}
		if !info.HasVideo || info.DurationSec <= 0 {
			return fail("no_video_track", "%s has no video track with a known duration.", filepath.Base(in))
		}
		infos[i] = info
		anyAudio = anyAudio || info.HasAudio
	}
	w, h := infos[0].Width/2*2, infos[0].Height/2*2
	if w < 2 || h < 2 {
		return fail("invalid_media", "The first clip has no usable frame size.")
	}
	var graph, joins []string
	var args []string
	for i, in := range ins {
		args = append(args, "-i", fileArg(in))
		graph = append(graph, fmt.Sprintf("[%d:v:0]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=30,format=yuv420p[v%d]", i, w, h, w, h, i))
		join := fmt.Sprintf("[v%d]", i)
		if anyAudio {
			if infos[i].HasAudio {
				graph = append(graph, fmt.Sprintf("[%d:a:0]aresample=48000,aformat=sample_fmts=fltp:channel_layouts=stereo,apad,atrim=0:%.3f[a%d]", i, infos[i].DurationSec, i))
			} else {
				graph = append(graph, fmt.Sprintf("anullsrc=r=48000:cl=stereo,atrim=0:%.3f,aformat=sample_fmts=fltp:channel_layouts=stereo[a%d]", infos[i].DurationSec, i))
			}
			join += fmt.Sprintf("[a%d]", i)
		}
		joins = append(joins, join)
	}
	audio := 0
	if anyAudio {
		audio = 1
	}
	graph = append(graph, fmt.Sprintf("%sconcat=n=%d:v=1:a=%d[vout]%s", strings.Join(joins, ""), len(ins), audio, map[bool]string{true: "[aout]"}[anyAudio]))
	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", "[vout]")
	if anyAudio {
		args = append(args, "-map", "[aout]", "-c:a", "aac", "-b:a", "160k")
	}
	args = append(args, fastH264...)
	args = append(args, "-movflags", "+faststart")
	return produce(out, func(temp string) error { return t.run(ctx, append(args, fileArg(temp))...) })
}

// Shot is one detected shot of a video.
type Shot struct {
	Index      int    `json:"index"`
	StartMS    int64  `json:"start_ms"`
	EndMS      int64  `json:"end_ms"`
	DurationMS int64  `json:"duration_ms"`
	Frame      string `json:"frame,omitempty"`
}

var ptsTime = regexp.MustCompile(`pts_time:\s*([0-9.]+)`)

// Scenes detects shot changes with FFmpeg's scene score. Cuts closer than
// minShotMS to the previous boundary are merged.
func (t Tools) Scenes(ctx context.Context, in string, threshold float64, minShotMS int64) ([]Shot, Info, error) {
	info, err := t.Probe(ctx, in)
	if err != nil {
		return nil, info, err
	}
	if !info.HasVideo || info.DurationSec <= 0 {
		return nil, info, fail("no_video_track", "%s has no video track with a known duration.", filepath.Base(in))
	}
	if threshold <= 0 || threshold >= 1 {
		return nil, info, fail("usage", "Use a --threshold between 0 and 1 (0.3 is typical).")
	}
	filter := fmt.Sprintf("select='gt(scene,%s)',showinfo", strconv.FormatFloat(threshold, 'f', 3, 64))
	log, err := t.runLog(ctx, "info", "-i", fileArg(in), "-map", "0:v:0", "-vf", filter, "-an", "-f", "null", "-")
	if err != nil {
		return nil, info, err
	}
	end := info.DurationMS()
	bounds := []int64{0}
	for _, line := range strings.Split(log, "\n") {
		if !strings.Contains(line, "showinfo") {
			continue
		}
		m := ptsTime.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		sec, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		ms := int64(math.Round(sec * 1000))
		if ms-bounds[len(bounds)-1] >= minShotMS && end-ms >= minShotMS {
			bounds = append(bounds, ms)
		}
	}
	bounds = append(bounds, end)
	shots := make([]Shot, 0, len(bounds)-1)
	for i := 0; i+1 < len(bounds); i++ {
		shots = append(shots, Shot{Index: i + 1, StartMS: bounds[i], EndMS: bounds[i+1], DurationMS: bounds[i+1] - bounds[i]})
	}
	return shots, info, nil
}

// Stems splits stereo audio into a center (vocals) and side (background)
// approximation with exactly the web's pan filters, as 16-bit WAV.
func (t Tools) Stems(ctx context.Context, in, vocalsOut, backgroundOut string) error {
	info, err := t.Probe(ctx, in)
	if err != nil {
		return err
	}
	if !info.HasAudio {
		return fail("no_audio_track", "%s has no audio track.", filepath.Base(in))
	}
	if info.Channels != 2 {
		return fail("audio_not_stereo", "Vocal/background separation needs stereo audio; this input has %d channel(s). Mono audio has no center channel to extract.", info.Channels)
	}
	for _, out := range []string{vocalsOut, backgroundOut} {
		if !strings.EqualFold(filepath.Ext(out), ".wav") {
			return fail("invalid_output", "Stems are written as .wav.")
		}
		if err := ensureNew(out); err != nil {
			return err
		}
	}
	for _, job := range []struct{ filter, out string }{
		{"pan=stereo|c0=0.5*c0+0.5*c1|c1=0.5*c0+0.5*c1", vocalsOut},
		{"pan=stereo|c0=c0-c1|c1=c1-c0", backgroundOut},
	} {
		err := produce(job.out, func(temp string) error {
			return t.run(ctx, "-i", fileArg(in), "-map", "0:a:0", "-vn", "-af", job.filter, "-c:a", "pcm_s16le", fileArg(temp))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// IsMediaError reports whether err is a tool error with a stable code.
func IsMediaError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
