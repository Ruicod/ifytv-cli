package episode

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type videoSegment struct {
	input    string
	inMS     int
	frames   int
	captions string
}

// Render each segment separately so even a long episode has a bounded FFmpeg
// command line and does not open every source at once.
func (tools binaries) render(ctx context.Context, spec episodeSpec, dir, soundtrack, target string) error {
	const manifest = "segments.ffconcat"
	manifestPath := filepath.Join(dir, manifest)
	defer os.Remove(manifestPath)
	var entries strings.Builder
	entries.WriteString("ffconcat version 1.0\n")
	encoded := make(map[videoSegment]string)
	width, height := spec.dimensions()
	var endMS, fromFrame int
	var fromUS int64
	for i, clip := range spec.Shots {
		endMS += clip.DurationMS
		// Rounding cumulative boundaries avoids accumulating a frame of drift
		// at each cut. The manifest uses the same boundaries at microseconds.
		toFrame := (endMS*framesPerSecond + 500) / 1000
		toUS := (int64(toFrame)*1_000_000 + framesPerSecond/2) / framesPerSecond
		captions := episodeSpec{Ratio: spec.Ratio, Shots: []shot{clip}}.subtitles()
		segment := videoSegment{input: clip.Video, inMS: clip.sourceInMS, frames: toFrame - fromFrame, captions: captions}
		name, ok := encoded[segment]
		if !ok {
			name = fmt.Sprintf("segment-%03d.mp4", i)
			defer os.Remove(filepath.Join(dir, name))
			if err := tools.renderSegment(ctx, segment, dir, name, i, width, height); err != nil {
				return err
			}
			encoded[segment] = name
		}
		// Only names produced above enter the concat manifest. External input
		// paths are handled by FFmpeg as separate arguments, never as syntax.
		fmt.Fprintf(&entries, "file %s\nduration %.6f\n", name, float64(toUS-fromUS)/1_000_000)
		fromFrame, fromUS = toFrame, toUS
	}
	if err := os.WriteFile(manifestPath, []byte(entries.String()), 0600); err != nil {
		return fail("output_unwritable", "Cannot write the temporary episode segment list.")
	}

	args := append(encoderArgs(), "-protocol_whitelist", "file", "-f", "concat", "-safe", "1", "-i", manifest)
	args = append(args, "-ar", strconv.Itoa(sampleRate), "-ac", strconv.Itoa(channels))
	args = append(args, localInput("f32le", soundtrack)...)
	args = append(args, "-map", "0:v:0", "-map", "1:a:0", "-t", secondsArg(spec.durationMS),
		"-c:v", "copy", "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart", "-f", "mp4", "-n", target)
	cmd := exec.CommandContext(ctx, tools.ffmpeg, args...)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		if interruption := interrupted(ctx); interruption != nil {
			return interruption
		}
		return fail("episode_export_failed", "FFmpeg could not assemble the episode. Check available disk space and the source media.")
	}
	return nil
}

func (tools binaries) renderSegment(ctx context.Context, piece videoSegment, dir, name string, index, width, height int) error {
	filter := fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,"+
		"scale=w='max(2,trunc(min(%d,%d*dar)/2)*2)':h='max(2,trunc(min(%d,%d/dar)/2)*2)',"+
		"setsar=1,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,format=yuv420p,"+
		"tpad=stop=3:stop_mode=clone,trim=end_frame=%d,setpts=PTS-STARTPTS",
		framesPerSecond, width, height, height, width, width, height, piece.frames)
	if piece.captions != "" {
		const captionFile = "captions.srt"
		path := filepath.Join(dir, captionFile)
		defer os.Remove(path)
		if err := os.WriteFile(path, []byte(piece.captions), 0600); err != nil {
			return fail("output_unwritable", "Cannot write the temporary subtitles.")
		}
		filter += ",subtitles=filename=" + captionFile + ":force_style='FontSize=12,Outline=1,MarginV=12,WrapStyle=0'"
	}
	args := append(encoderArgs(), "-v", "warning", "-filter_threads", "2", "-threads", "2")
	args = append(args, "-ss", secondsArg(piece.inMS))
	args = append(args, localInput("mov", piece.input)...)
	args = append(args, "-map", "0:v:0", "-an", "-vf", filter, "-frames:v", strconv.Itoa(piece.frames),
		"-c:v", "libx264", "-threads", "2", "-preset", "fast", "-crf", "20", "-pix_fmt", "yuv420p",
		"-bf", "0", "-r", strconv.Itoa(framesPerSecond), "-video_track_timescale", "30000", "-f", "mp4", "-n", name)
	cmd := exec.CommandContext(ctx, tools.ffmpeg, args...)
	cmd.Dir = dir
	var warnings captionWarnings
	cmd.Stderr = &warnings
	if err := cmd.Run(); err != nil {
		if interruption := interrupted(ctx); interruption != nil {
			return interruption
		}
		return fail("episode_export_failed", fmt.Sprintf("FFmpeg could not render shot %d. Check the source file, available disk space and subtitle fonts.", index+1))
	}
	if warnings.missingGlyph {
		return fail("subtitle_font_missing", "Install a font that supports the subtitle language, then retry the export.")
	}
	return nil
}

func secondsArg(ms int) string {
	return fmt.Sprintf("%d.%03d", ms/1000, ms%1000)
}
