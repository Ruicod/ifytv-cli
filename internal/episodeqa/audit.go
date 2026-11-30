// Package episodeqa measures a local MP4 and compares supplied dialogue evidence.
package episodeqa

import (
	"context"
	"slices"
	"strings"
	"unicode"
)

const (
	passed     = "passed"
	failed     = "failed"
	unverified = "unverified"
)

type Report struct {
	Media   string        `json:"media"`
	Status  string        `json:"status"`
	Machine MachineReport `json:"machine"`
	Lines   []LineResult  `json:"lines"`
	Repairs []ShotRepair  `json:"repairs"`
}

type MachineReport struct {
	DecodeStatus            string `json:"decode_status"`
	DecodeSignal            string `json:"decode_signal"`
	DurationStatus          string `json:"duration_status"`
	DurationSignal          string `json:"duration_signal"`
	DurationMS              int64  `json:"duration_ms"`
	DecodedDurationMS       int64  `json:"decoded_duration_ms,omitempty"`
	ExpectedDurationMS      *int64 `json:"expected_duration_ms,omitempty"`
	TimingToleranceMS       int64  `json:"timing_tolerance_ms"`
	DurationToleranceMS     int64  `json:"duration_tolerance_ms"`
	HasVideo                bool   `json:"has_video"`
	HasAudio                bool   `json:"has_audio"`
	Language                string `json:"language"`
	LanguageSource          string `json:"language_source"`
	TranscriptSignal        string `json:"transcript_signal"`
	SpeakerSignal           string `json:"speaker_signal"`
	MouthSignal             string `json:"mouth_signal"`
	VoiceTimbreSignal       string `json:"voice_timbre_signal"`
	SpeechRecognitionStatus string `json:"speech_recognition_status,omitempty"`
	SpeechAudioStream       string `json:"speech_audio_stream,omitempty"`
}

type LineResult struct {
	LineID            string   `json:"line_id"`
	ShotID            string   `json:"shot_id"`
	CharacterID       string   `json:"character_id"`
	StartMS           int64    `json:"start_ms"`
	EndMS             int64    `json:"end_ms"`
	Status            string   `json:"status"`
	TranscriptStatus  string   `json:"transcript_status"`
	TranscriptSource  string   `json:"transcript_source,omitempty"`
	TranscriptFinding string   `json:"transcript_finding,omitempty"`
	ModelTranscript   string   `json:"model_transcript,omitempty"`
	SpeakerStatus     string   `json:"speaker_status"`
	MouthStatus       string   `json:"mouth_status"`
	VoiceStatus       string   `json:"voice_status"`
	Reasons           []string `json:"reasons"`
}

type ShotRepair struct {
	ShotID  string   `json:"shot_id"`
	LineIDs []string `json:"line_ids"`
	Reasons []string `json:"reasons"`
}

// Audit measures the file locally and compares caller-supplied observations
// against the planned dialogue. The supplied observations are independent of
// FFmpeg measurements and do not constitute speaker or lip-motion detection.
func Audit(ctx context.Context, specPath string) (Report, error) {
	if err := interrupted(ctx); err != nil {
		return Report{}, err
	}
	spec, mediaPath, err := loadSpec(specPath)
	if err != nil {
		return Report{}, err
	}
	machine := MachineReport{
		DecodeStatus: unverified, DecodeSignal: unverified,
		DurationStatus: unverified, DurationSignal: unverified,
		ExpectedDurationMS: spec.DurationMS,
		TimingToleranceMS:  defaultTimingToleranceMS, DurationToleranceMS: defaultDurationToleranceMS,
		Language: "und", LanguageSource: unverified,
		TranscriptSignal: "supplied_observations", SpeakerSignal: "supplied_observations",
		MouthSignal: "supplied_observations", VoiceTimbreSignal: unverified,
	}
	if spec.Language != "" {
		machine.Language, machine.LanguageSource = spec.Language, "declared"
	}
	if spec.TimingToleranceMS != nil {
		machine.TimingToleranceMS = *spec.TimingToleranceMS
	}
	if spec.DurationToleranceMS != nil {
		machine.DurationToleranceMS = *spec.DurationToleranceMS
	}

	toolContext, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	if err := measureMedia(toolContext, mediaPath, &machine, machine.DurationToleranceMS); err != nil {
		return Report{}, err
	}
	var speech []speechFinding
	if spec.SpeechModel != "" {
		if machine.DecodeStatus == passed && machine.HasAudio {
			speech, machine.SpeechRecognitionStatus = recognizeDialogue(ctx, spec, mediaPath, machine.DecodedDurationMS)
		} else {
			machine.SpeechRecognitionStatus = "audio_unavailable"
		}
		if err := interrupted(ctx); err != nil {
			return Report{}, err
		}
		if len(speech) > 0 {
			machine.TranscriptSignal = "supplied_observations_and_whisper_local"
			machine.SpeechAudioStream = "0:a:0"
		}
	}
	if machine.DecodeStatus == passed && machine.HasAudio {
		for _, line := range spec.Lines {
			if line.Observed != nil && line.Observed.VoiceMatchesReference != nil {
				machine.VoiceTimbreSignal = "supplied_observations"
				break
			}
		}
	}
	report := Report{Media: spec.Media, Status: passed, Machine: machine,
		Lines: make([]LineResult, 0, len(spec.Lines)), Repairs: []ShotRepair{}}
	switch {
	case machine.DecodeStatus == failed || machine.DurationStatus == failed:
		report.Status = failed
	case machine.DecodeStatus == unverified || machine.DecodedDurationMS == 0:
		report.Status = unverified
	}
	repairs := make(map[string]int)
	for index, specLine := range spec.Lines {
		finding := speechFinding{}
		if len(speech) != 0 {
			finding = speech[index]
		}
		line := compareLine(specLine, machine, finding)
		report.Lines = append(report.Lines, line)
		switch line.Status {
		case failed:
			report.Status = failed
			report.addRepair(repairs, line)
		case unverified:
			if report.Status == passed {
				report.Status = unverified
			}
		}
	}
	return report, nil
}

func compareLine(spec lineSpec, machine MachineReport, speech speechFinding) LineResult {
	report := LineResult{
		LineID: spec.LineID, ShotID: spec.ShotID, CharacterID: spec.CharacterID,
		StartMS: *spec.StartMS, EndMS: *spec.EndMS, Status: unverified,
		TranscriptStatus: unverified, SpeakerStatus: unverified, MouthStatus: unverified,
		VoiceStatus: unverified, Reasons: []string{},
	}
	if machine.DecodeStatus != passed {
		return report
	}

	duration := machine.DurationMS
	if machine.DecodedDurationMS > 0 && (duration == 0 || machine.DecodedDurationMS < duration) {
		duration = machine.DecodedDurationMS
	}
	if duration > 0 && report.EndMS > duration+machine.DurationToleranceMS {
		report.Reasons = append(report.Reasons, "line_outside_media")
	}
	o := spec.Observed
	if !machine.HasAudio {
		report.TranscriptStatus = failed
		report.Reasons = append(report.Reasons, "audio_missing")
	} else if o != nil {
		if o.Transcript != nil {
			report.TranscriptSource = "supplied_observations"
			report.TranscriptStatus = passed
			if normalizeText(spec.Text) != normalizeText(*o.Transcript) {
				report.TranscriptStatus = failed
				report.Reasons = append(report.Reasons, "transcript_mismatch")
			}
		}
		if o.CharacterID != nil {
			report.SpeakerStatus = passed
			if spec.CharacterID != *o.CharacterID {
				report.SpeakerStatus = failed
				report.Reasons = append(report.Reasons, "speaker_mismatch")
			}
		}
		if o.VoiceMatchesReference != nil {
			report.VoiceStatus = passed
			if !*o.VoiceMatchesReference {
				report.VoiceStatus = failed
				report.Reasons = append(report.Reasons, "voice_mismatch")
			}
		}
	}
	if machine.HasAudio && report.TranscriptSource == "" && speech.kind != "" {
		report.TranscriptSource = "whisper_local"
		report.TranscriptFinding = speech.kind
		report.ModelTranscript = speech.text
		if speech.kind == "matched" {
			report.TranscriptStatus = passed
		}
	}
	if o != nil && o.MouthStartMS != nil && o.MouthEndMS != nil {
		report.MouthStatus = passed
		switch {
		case duration > 0 && *o.MouthEndMS > duration+machine.DurationToleranceMS:
			report.MouthStatus = failed
			report.Reasons = append(report.Reasons, "mouth_outside_media")
		case *o.MouthStartMS == *o.MouthEndMS:
			report.MouthStatus = failed
			report.Reasons = append(report.Reasons, "mouth_not_observed")
		case compareTiming(*o.MouthStartMS, report.StartMS, machine.TimingToleranceMS) == failed ||
			compareTiming(*o.MouthEndMS, report.EndMS, machine.TimingToleranceMS) == failed:
			report.MouthStatus = failed
			report.Reasons = append(report.Reasons, "mouth_timing_mismatch")
		}
	}
	switch {
	case len(report.Reasons) > 0:
		report.Status = failed
	case report.TranscriptStatus == passed && report.SpeakerStatus == passed && report.MouthStatus == passed:
		report.Status = passed
	}
	return report
}

func (r *Report) addRepair(index map[string]int, line LineResult) {
	pos, exists := index[line.ShotID]
	if !exists {
		pos = len(r.Repairs)
		index[line.ShotID] = pos
		r.Repairs = append(r.Repairs, ShotRepair{ShotID: line.ShotID})
	}
	repair := &r.Repairs[pos]
	repair.LineIDs = append(repair.LineIDs, line.LineID)
	for _, reason := range line.Reasons {
		if !slices.Contains(repair.Reasons, reason) {
			repair.Reasons = append(repair.Reasons, reason)
		}
	}
}

func compareTiming(observed, expected, tolerance int64) string {
	delta := observed - expected
	if delta < -tolerance || delta > tolerance {
		return failed
	}
	return passed
}

// This is a literal Unicode text comparison with common transcript formatting
// normalized. It does not infer phonetics, paraphrases, or language identity.
func normalizeText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, value)
	return strings.Join(strings.Fields(value), " ")
}
