package episode

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

const (
	sampleRate    = 48_000
	channels      = 2
	pcmSampleSize = 4
	pcmBytesPerMS = sampleRate / 1000 * channels * pcmSampleSize
)

type audioLayer struct {
	input, format, description string
	atMS, inMS, durationMS     int
	gainDB                     float64
	dialogue, requireFull      bool
}

func (spec episodeSpec) soundtrackLayers() []audioLayer {
	var layers []audioLayer
	var elapsedMS int
	for i, shot := range spec.Shots {
		if shot.keepOriginalAudio {
			layers = append(layers, audioLayer{
				input: shot.Video, format: "mov", description: fmt.Sprintf("Shot %d original audio", i+1),
				atMS: elapsedMS, inMS: shot.sourceInMS, durationMS: shot.DurationMS, gainDB: shot.originalAudioGainDB,
			})
		}
		for j, cue := range shot.Dialogue {
			layers = append(layers, audioLayer{
				input: cue.Audio, format: audioFormat(cue.Audio), description: fmt.Sprintf("Shot %d dialogue %d", i+1, j+1),
				atMS: elapsedMS + cue.StartMS, durationMS: cue.EndMS - cue.StartMS, dialogue: true,
			})
		}
		elapsedMS += shot.DurationMS
	}
	for i, track := range spec.AudioTracks {
		layers = append(layers, audioLayer{
			input: track.Audio, format: audioFormat(track.Audio), description: fmt.Sprintf("Audio track %d", i+1),
			atMS: track.StartMS, inMS: track.InMS, durationMS: track.OutMS - track.InMS, gainDB: track.GainDB, requireFull: true,
		})
	}
	return layers
}

func (tools binaries) mixSoundtrack(ctx context.Context, spec episodeSpec, path string) error {
	mix, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fail("output_unwritable", "Cannot create the temporary episode soundtrack.")
	}
	defer mix.Close()
	if err := mix.Truncate(int64(spec.durationMS) * pcmBytesPerMS); err != nil {
		return fail("output_unwritable", "Cannot allocate the episode soundtrack. Check available disk space.")
	}
	layers := spec.soundtrackLayers()
	if len(layers) == 0 {
		if err := mix.Close(); err != nil {
			return fail("output_unwritable", "Cannot save the episode soundtrack.")
		}
		return nil
	}

	// Only one decoded layer is staged at a time. The backing mix is
	// floating point so adding overlapping speech and music cannot clip an
	// intermediate result. Silent portions read as zero bytes.
	scratch, err := os.CreateTemp(filepath.Dir(path), "layer-*.f32le")
	if err != nil {
		return fail("output_unwritable", "Cannot create temporary audio storage.")
	}
	defer os.Remove(scratch.Name())
	defer scratch.Close()
	for _, layer := range layers {
		length, err := tools.decodeLayer(ctx, scratch, layer)
		if err != nil {
			return err
		}
		if err := overlayPCM(ctx, mix, scratch, layer.atMS, length, layer.gainDB); err != nil {
			return err
		}
	}
	if err := mix.Close(); err != nil {
		return fail("output_unwritable", "Cannot save the episode soundtrack.")
	}
	return nil
}

type audioWindowWriter struct {
	target    io.Writer
	remaining int64
	tooLong   bool
	writeErr  error
}

func (writer *audioWindowWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > writer.remaining {
		writer.tooLong = true
		return 0, fail("audio_window_exceeded", "Decoded audio exceeds its time window.")
	}
	n, err := writer.target.Write(data)
	writer.remaining -= int64(n)
	writer.writeErr = err
	return n, err
}

func (tools binaries) decodeLayer(ctx context.Context, scratch *os.File, layer audioLayer) (int64, error) {
	if err := scratch.Truncate(0); err != nil {
		return 0, fail("output_unwritable", "Cannot reset temporary audio storage.")
	}
	if _, err := scratch.Seek(0, io.SeekStart); err != nil {
		return 0, fail("output_unwritable", "Cannot reset temporary audio storage.")
	}
	window := int64(layer.durationMS) * pcmBytesPerMS
	output := &audioWindowWriter{target: scratch, remaining: window}
	args := encoderArgs()
	if layer.inMS != 0 {
		args = append(args, "-ss", secondsArg(layer.inMS))
	}
	args = append(args, localInput(layer.format, layer.input)...)
	// Decode dialogue fully so an undersized cue stays an error. Source
	// trims for background and native audio intentionally discard the tail.
	if !layer.dialogue {
		args = append(args, "-t", secondsArg(layer.durationMS))
	}
	args = append(args, "-map", "0:a:0", "-c:a", "pcm_f32le", "-ar", strconv.Itoa(sampleRate),
		"-ac", strconv.Itoa(channels), "-f", "f32le", "pipe:1")
	cmd := exec.CommandContext(ctx, tools.ffmpeg, args...)
	cmd.Stdout = output
	err := cmd.Run()
	if interruption := interrupted(ctx); interruption != nil {
		return 0, interruption
	}
	if output.tooLong {
		if layer.dialogue {
			return 0, fail("dialogue_too_long", layer.description+" exceeds its time window. Use a longer window or shorter source audio.")
		}
		return 0, fail("invalid_episode_media", layer.description+" could not be trimmed to its time window.")
	}
	if output.writeErr != nil {
		return 0, fail("output_unwritable", "Cannot write the decoded audio.")
	}
	length := window - output.remaining
	if err != nil || length%(channels*pcmSampleSize) != 0 {
		return 0, fail("invalid_episode_media", "Cannot decode "+layer.description+". Supply a readable audio stream.")
	}
	if layer.requireFull && length != window {
		return 0, fail("audio_track_too_short", layer.description+" ends before its requested trim boundary.")
	}
	if length == 0 {
		return 0, fail("invalid_episode_media", layer.description+" has no samples in the requested time window.")
	}
	return length, nil
}

func overlayPCM(ctx context.Context, mix, layer *os.File, startMS int, length int64, gainDB float64) error {
	const bufferSize = 32 << 10
	var source, target [bufferSize]byte
	gain := float32(math.Pow(10, gainDB/20))
	start := int64(startMS) * pcmBytesPerMS
	for pos := int64(0); pos < length; {
		if err := interrupted(ctx); err != nil {
			return err
		}
		n := min(int64(len(source)), length-pos)
		if _, err := layer.ReadAt(source[:n], pos); err != nil {
			return fail("output_unwritable", "Cannot read the decoded audio layer.")
		}
		if _, err := mix.ReadAt(target[:n], start+pos); err != nil {
			return fail("output_unwritable", "Cannot read the temporary episode soundtrack.")
		}
		for i := 0; i < int(n); i += pcmSampleSize {
			sample := math.Float32frombits(binary.LittleEndian.Uint32(source[i:]))
			previous := math.Float32frombits(binary.LittleEndian.Uint32(target[i:]))
			mixed := previous + gain*sample
			if math.IsInf(float64(mixed), 0) || math.IsNaN(float64(mixed)) {
				return fail("invalid_episode_media", "The decoded audio contains non-finite samples.")
			}
			binary.LittleEndian.PutUint32(target[i:], math.Float32bits(mixed))
		}
		if _, err := mix.WriteAt(target[:n], start+pos); err != nil {
			return fail("output_unwritable", "Cannot mix the decoded audio layer. Check available disk space.")
		}
		pos += n
	}
	return nil
}
