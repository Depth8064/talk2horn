package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os/exec"
	"testing"
	"time"
)

func TestEncodedOutputLimit(t *testing.T) {
	output := &boundedBuffer{limit: 32}
	reader := io.LimitReader(bytes.NewReader(bytes.Repeat([]byte{1}, 64)), 64)
	if _, err := io.Copy(output, reader); err == nil || output.buffer.Len() > output.limit {
		t.Fatal("subprocess output copying bypassed the size limit")
	}
}

func TestFramesRejectsInvalidAudio(t *testing.T) {
	valid := bytes.Repeat([]byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}, 53)
	if frames, err := Frames(valid); err != nil || len(frames) != 53 {
		t.Fatalf("valid frames: %d %v", len(frames), err)
	}
	for _, tc := range []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"truncated-header", func(b []byte) []byte { return b[:3] }},
		{"truncated-frame", func(b []byte) []byte { return b[:len(b)-1] }},
		{"wrong-profile", func(b []byte) []byte { b[2] ^= 0x40; return b }},
		{"wrong-rate", func(b []byte) []byte { b[2] ^= 0x04; return b }},
		{"stereo", func(b []byte) []byte { b[3] = 0x80; return b }},
		{"multiple-blocks", func(b []byte) []byte { b[6] |= 1; return b }},
		{"junk-prefix", func(b []byte) []byte { return append([]byte{0}, b...) }},
		{"too-long", func(b []byte) []byte { return bytes.Repeat(b, 15) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Frames(tc.mutate(bytes.Clone(valid))); err == nil {
				t.Fatal("invalid audio was accepted")
			}
		})
	}
}

func TestFFmpegToneLevelAndEnvelope(t *testing.T) {
	if testing.Short() {
		t.Skip("FFmpeg encode/decode integration; run without -short for full validation")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg not installed; packaged runtime is checked by container smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	frames, err := Tone(ctx, ToneOptions{LevelPercent: 1, DurationSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "aac", "-i", "pipe:0", "-f", "s16le", "-ac", "1", "-ar", "24000", "pipe:1")
	cmd.Stdin = bytes.NewReader(bytes.Join(frames, nil))
	decoded, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, len(decoded)/2)
	peak := 0.0
	for i := range samples {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(decoded[i*2:]))) / 32768
		peak = math.Max(peak, math.Abs(samples[i]))
	}
	if peak < 0.004 || peak > 0.0125 {
		t.Fatalf("decoded tone peak %f is silent or exceeds the conservative signal limit", peak)
	}
	rms := func(start, end float64) float64 {
		var sum float64
		window := samples[int(start*SampleRate):int(end*SampleRate)]
		for _, value := range window {
			sum += value * value
		}
		return math.Sqrt(sum / float64(len(window)))
	}
	duration := float64(len(samples)) / SampleRate
	if duration < 2.2 || duration > 2.6 || rms(0, 0.8) > 0.0001 || rms(duration-0.15, duration) > 0.0001 {
		t.Fatal("tone duration or leading/trailing silence is incorrect")
	}
	middle := rms(1.3, 1.6)
	if middle < 0.004 || rms(0.95, 1.05) >= middle*0.8 || rms(1.8, 1.9) >= middle*0.8 {
		t.Fatal("tone is missing its gentle fade envelope")
	}
	crossings := 0
	for i := int(1.3*SampleRate) + 1; i < int(1.6*SampleRate); i++ {
		if samples[i] >= 0 && samples[i-1] < 0 {
			crossings++
		}
	}
	if crossings < 130 || crossings > 134 {
		t.Fatalf("unexpected tone frequency: %d positive zero crossings in 300 ms", crossings)
	}
}

func TestToneAdjustments(t *testing.T) {
	for _, bitrate := range []int{0, 32000, 128000} {
		if _, err := ToneAtBitrate(context.Background(), ToneOptions{LevelPercent: 1, DurationSeconds: 1}, bitrate); err == nil {
			t.Fatalf("invalid experiment bitrate accepted: %d", bitrate)
		}
	}
	for _, options := range []ToneOptions{
		{LevelPercent: -1, DurationSeconds: 1},
		{LevelPercent: 101, DurationSeconds: 1},
		{LevelPercent: 1, DurationSeconds: 0},
		{LevelPercent: 1, DurationSeconds: 31},
	} {
		if _, err := Tone(context.Background(), options); err == nil {
			t.Fatalf("invalid tone options accepted: %+v", options)
		}
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg not installed")
	}
	for _, options := range []ToneOptions{
		{LevelPercent: 0, DurationSeconds: 1},
		{LevelPercent: 20, DurationSeconds: 2},
		{LevelPercent: 100, DurationSeconds: 30},
	} {
		t.Run(fmt.Sprintf("%d-percent-%d-seconds", options.LevelPercent, options.DurationSeconds), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			frames, err := Tone(ctx, options)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
				"-f", "aac", "-i", "pipe:0", "-f", "s16le", "-ac", "1", "-ar", "24000", "pipe:1")
			cmd.Stdin = bytes.NewReader(bytes.Join(frames, nil))
			decoded, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			duration := float64(len(decoded)) / (2 * SampleRate)
			if duration < float64(options.DurationSeconds)+1.2 || duration > float64(options.DurationSeconds)+1.5 {
				t.Fatalf("incorrect decoded duration: %f", duration)
			}
			var peak float64
			for i := 0; i+1 < len(decoded); i += 2 {
				peak = math.Max(peak, math.Abs(float64(int16(binary.LittleEndian.Uint16(decoded[i:])))/32768))
			}
			if options.LevelPercent == 0 && peak > 0.0001 {
				t.Fatalf("zero level produced non-silent audio: %f", peak)
			}
			if options.LevelPercent > 0 && peak < float64(options.LevelPercent)/100*0.8 {
				t.Fatalf("decoded signal peak is too low: %f", peak)
			}
			if options.LevelPercent == 20 && peak > 0.25 {
				t.Fatalf("decoded signal peak is too high: %f", peak)
			}
		})
	}
}

func TestToneBitrateExperiment(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg not installed")
	}
	for _, bitrate := range []int{48000, 64000} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		frames, err := ToneAtBitrate(ctx, ToneOptions{LevelPercent: 1, DurationSeconds: 1}, bitrate)
		cancel()
		if err != nil || len(frames) < 50 || len(frames) > 60 {
			t.Fatalf("bitrate %d did not produce bounded AAC-LC 24 kHz mono frames: %d %v", bitrate, len(frames), err)
		}
	}
}
