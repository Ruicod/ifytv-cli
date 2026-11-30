package episodeqa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	maxToolOutputBytes = 128 << 10
	toolTimeout        = 5 * time.Minute
)

type mediaProbe struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType   string `json:"codec_type"`
		Disposition struct {
			AttachedPicture int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
}

func measureMedia(ctx context.Context, path string, machine *MachineReport, tolerance int64) error {
	ffmpeg, encoderErr := exec.LookPath("ffmpeg")
	ffprobe, probeErr := exec.LookPath("ffprobe")
	if encoderErr != nil || probeErr != nil {
		return &Error{Code: "ffmpeg_unavailable", Message: "Install FFmpeg and FFprobe and make both available on PATH."}
	}

	// Decode only the local media in the caller's MP4. Force the MP4 demuxer
	// and disable external tracks, including MOV path aliases.
	input := localMP4Input(path)
	probeArgs := append([]string{"-v", "error", "-show_entries",
		"format=duration:stream=codec_type:stream_disposition=attached_pic", "-of", "json"}, input...)
	machine.DecodeSignal = "ffprobe_container"
	raw, err := runTool(ctx, ffprobe, probeArgs)
	if mediaFailure, problem := classifyToolError(ctx, err); problem != nil {
		return problem
	} else if mediaFailure {
		machine.DecodeStatus = failed
		return nil
	}

	var probe mediaProbe
	if json.Unmarshal(raw, &probe) != nil {
		return &Error{Code: "episode_audit_probe_failed", Message: "FFprobe did not report readable MP4 measurements."}
	}
	for _, stream := range probe.Streams {
		switch {
		case stream.CodecType == "video" && stream.Disposition.AttachedPicture == 0:
			machine.HasVideo = true
		case stream.CodecType == "audio":
			machine.HasAudio = true
		}
	}
	machine.DurationMS = milliseconds(probe.Format.Duration)
	if machine.DurationMS > 0 {
		machine.DurationSignal = "ffprobe_container"
	}
	if !machine.HasVideo {
		machine.DecodeStatus = failed
		return nil
	}

	decodeArgs := append([]string{"-nostdin", "-v", "error", "-xerror", "-err_detect", "explode", "-nostats", "-progress", "pipe:1"}, input...)
	decodeArgs = append(decodeArgs, "-map", "0:V", "-map", "0:a?", "-f", "null", "-")
	machine.DecodeSignal = "ffmpeg_local_eof"
	raw, err = runTool(ctx, ffmpeg, decodeArgs)
	if mediaFailure, problem := classifyToolError(ctx, err); problem != nil {
		return problem
	} else if mediaFailure {
		machine.DecodeStatus = failed
		return nil
	}

	duration, decoded := readDecodeProgress(raw)
	if !decoded {
		machine.DecodeStatus = failed
		return nil
	}
	machine.DecodeStatus = passed
	machine.DecodedDurationMS = duration
	if duration > 0 {
		machine.DurationSignal = "ffmpeg_output"
		if machine.DurationMS > 0 {
			machine.DurationSignal = "ffprobe_container_and_ffmpeg_output"
		}
		if machine.ExpectedDurationMS != nil {
			expected := *machine.ExpectedDurationMS
			machine.DurationStatus = compareTiming(duration, expected, tolerance)
			if machine.DurationMS > 0 && compareTiming(machine.DurationMS, expected, tolerance) == failed {
				machine.DurationStatus = failed
			}
		}
	}
	return nil
}

func milliseconds(seconds string) int64 {
	number, err := strconv.ParseFloat(seconds, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number <= 0 || number > float64(maxDurationMS)/1000 {
		return 0
	}
	return int64(math.Round(number * 1000))
}

func readDecodeProgress(raw []byte) (int64, bool) {
	var frames, micros int64
	ended := false
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		switch key {
		case "frame":
			frames, _ = strconv.ParseInt(value, 10, 64)
		case "out_time_us":
			micros, _ = strconv.ParseInt(value, 10, 64)
		case "progress":
			ended = value == "end"
		}
	}
	if micros < 0 || micros > maxDurationMS*1000 {
		micros = 0
	}
	return (micros + 500) / 1000, ended && frames > 0
}

// Only a process exit means the appointed media tool evaluated the media.
// Startup errors and interrupted processes are returned as audit errors.
func classifyToolError(ctx context.Context, err error) (mediaFailure bool, problem error) {
	if ctx.Err() != nil {
		return false, interrupted(ctx)
	}
	if err == nil {
		return false, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return true, nil
	}
	return false, &Error{Code: "episode_audit_tool_failed", Message: "The local media tool could not finish the audit."}
}

func interrupted(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Code: "episode_audit_timeout", Message: "Local media audit timed out. The media result is unverified."}
	}
	if ctx.Err() != nil {
		return &Error{Code: "episode_audit_canceled", Message: "Local media audit was canceled."}
	}
	return nil
}

type boundedOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *boundedOutput) Write(data []byte) (int, error) {
	if len(data) > maxToolOutputBytes-b.buffer.Len() {
		b.overflow = true
		return 0, errors.New("media tool output too large")
	}
	return b.buffer.Write(data)
}

func runTool(ctx context.Context, executable string, args []string) ([]byte, error) {
	return runToolAt(ctx, executable, args, "", false)
}

func localMP4Input(path string) []string {
	return []string{"-f", "mov", "-protocol_whitelist", "file,pipe", "-enable_drefs", "0", "-i", path}
}

func runToolAt(ctx context.Context, executable string, args []string, directory string, rejectErrorOutput bool) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = directory
	var output, diagnostics boundedOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	if rejectErrorOutput {
		cmd.Stderr = &diagnostics
	}
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if output.overflow || diagnostics.overflow {
		return nil, errors.New("media tool output too large")
	}
	if err == nil && len(bytes.TrimSpace(diagnostics.buffer.Bytes())) > 0 {
		return nil, errors.New("the media filter reported an error")
	}
	return output.buffer.Bytes(), err
}
