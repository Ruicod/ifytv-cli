package episode

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
)

type binaries struct {
	ffmpeg  string
	ffprobe string
}

// Check verifies the local media tools before starting production tasks.
func Check(ctx context.Context) error {
	_, err := checkTools(ctx)
	return err
}

func checkTools(ctx context.Context) (binaries, error) {
	if err := interrupted(ctx); err != nil {
		return binaries{}, err
	}
	ffmpeg, encoderErr := exec.LookPath("ffmpeg")
	ffprobe, probeErr := exec.LookPath("ffprobe")
	unavailable := fail("ffmpeg_unavailable", "Install FFmpeg and FFprobe and make both available on PATH.")
	if encoderErr != nil || probeErr != nil {
		return binaries{}, unavailable
	}
	if err := exec.CommandContext(ctx, ffprobe, "-version").Run(); err != nil {
		if interruption := interrupted(ctx); interruption != nil {
			return binaries{}, interruption
		}
		return binaries{}, unavailable
	}
	for _, list := range []struct {
		option string
		names  []string
	}{
		{"-encoders", []string{"libx264", "aac", "pcm_f32le"}},
		{"-filters", []string{"subtitles", "tpad"}},
		{"-demuxers", []string{"concat", "f32le"}},
	} {
		raw, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", list.option).Output()
		if err != nil {
			if interruption := interrupted(ctx); interruption != nil {
				return binaries{}, interruption
			}
			return binaries{}, unavailable
		}
		names := make(map[string]bool)
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				names[fields[1]] = true
			}
		}
		for _, name := range list.names {
			if !names[name] {
				return binaries{}, fail("ffmpeg_unsupported", "Install an FFmpeg build with H.264 (libx264), AAC, float PCM, concat and the subtitles filter (libass).")
			}
		}
	}
	return binaries{ffmpeg: ffmpeg, ffprobe: ffprobe}, nil
}

type mediaStream struct {
	CodecName   string `json:"codec_name"`
	CodecType   string `json:"codec_type"`
	Duration    string `json:"duration"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Disposition struct {
		AttachedPicture int `json:"attached_pic"`
	} `json:"disposition"`
}

func (stream mediaStream) duration() float64 {
	seconds, err := strconv.ParseFloat(stream.Duration, 64)
	if err != nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0
	}
	return seconds
}

func (tools binaries) probe(ctx context.Context, path string, videoOnly bool) ([]mediaStream, error) {
	args := []string{"-v", "error"}
	if videoOnly {
		args = append(args, "-select_streams", "v:0")
	}
	args = append(args, "-show_entries", "stream=codec_name,codec_type,duration,width,height:stream_disposition=attached_pic", "-of", "json")
	args = append(args, localInput("mov", path)...)
	raw, err := exec.CommandContext(ctx, tools.ffprobe, args...).Output()
	if err != nil {
		return nil, err
	}
	var probe struct {
		Streams []mediaStream `json:"streams"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, err
	}
	return probe.Streams, nil
}

const framesPerSecond = 30

func (tools binaries) validateShots(ctx context.Context, spec episodeSpec) error {
	probed := make(map[string]float64)
	for i, shot := range spec.Shots {
		duration, known := probed[shot.Video]
		if !known {
			streams, err := tools.probe(ctx, shot.Video, true)
			if interruption := interrupted(ctx); interruption != nil {
				return interruption
			}
			if err != nil || len(streams) != 1 || streams[0].CodecType != "video" ||
				streams[0].Disposition.AttachedPicture != 0 || streams[0].duration() == 0 {
				return fail("invalid_episode_media", fmt.Sprintf("Shot %d has no readable timed MP4 video stream.", i+1))
			}
			duration = streams[0].duration()
			probed[shot.Video] = duration
		}
		// The encoded clip can be one frame shorter than its nominal duration.
		if duration+1.0/framesPerSecond < float64(shot.sourceInMS+shot.DurationMS)/1000 {
			return fail("shot_too_short", fmt.Sprintf("Shot %d video ends before its requested trim boundary.", i+1))
		}
	}
	return nil
}

func (tools binaries) verifyMP4(ctx context.Context, spec episodeSpec, path string) error {
	streams, err := tools.probe(ctx, path, false)
	if interruption := interrupted(ctx); interruption != nil {
		return interruption
	}
	width, height := spec.dimensions()
	duration := float64(spec.durationMS) / 1000
	if err != nil || len(streams) != 2 || streams[0].CodecName != "h264" ||
		streams[0].Width != width || streams[0].Height != height || streams[1].CodecName != "aac" ||
		math.Abs(streams[0].duration()-duration) > 1.0/framesPerSecond+0.001 ||
		math.Abs(streams[1].duration()-duration) > 0.024 {
		return fail("episode_export_failed", "The render did not produce a complete H.264 and AAC episode at the requested duration.")
	}
	return nil
}

func localInput(format, path string) []string {
	args := []string{"-protocol_whitelist", "file", "-f", format}
	if format == "mov" {
		args = append(args, "-enable_drefs", "0")
	}
	return append(args, "-i", path)
}

func encoderArgs() []string {
	return []string{"-hide_banner", "-v", "error", "-nostdin", "-xerror"}
}

type captionWarnings struct {
	tail         string
	missingGlyph bool
}

func (warnings *captionWarnings) Write(data []byte) (int, error) {
	const marker = "failed to find any fallback with glyph"
	if !warnings.missingGlyph {
		text := warnings.tail + string(data)
		warnings.missingGlyph = strings.Contains(text, marker)
		// FFmpeg warnings can be split across writes.
		warnings.tail = text[max(0, len(text)-len(marker)+1):]
	}
	return len(data), nil
}
