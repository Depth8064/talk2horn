package audio

import (
	"context"
	"math"
	"testing"

	goopus "github.com/tphakala/go-opus/opus"
)

func TestOpusTonePacketsAndEnvelope(t *testing.T) {
	frames, err := OpusTone(context.Background(), ToneOptions{LevelPercent: 1, DurationSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 110 {
		t.Fatalf("got %d packets, want 110 for 900 ms pre-roll, 1 s tone, and 300 ms tail", len(frames))
	}

	decoder, err := goopus.NewDecoder(SampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]int16, 0, len(frames)*OpusFrameSamples)
	for i, packet := range frames {
		pcm := make([]int16, OpusFrameSamples)
		n, err := decoder.Decode(packet, pcm)
		if err != nil || n != OpusFrameSamples {
			t.Fatalf("packet %d decoded to %d samples: %v", i, n, err)
		}
		samples = append(samples, pcm[:n]...)
	}
	if len(samples) != 52800 {
		t.Fatalf("decoded duration is %d samples, want 52800", len(samples))
	}

	rms := func(start, end float64) float64 {
		window := samples[int(start*SampleRate):int(end*SampleRate)]
		var sum float64
		for _, sample := range window {
			value := float64(sample)
			sum += value * value
		}
		return math.Sqrt(sum / float64(len(window)))
	}
	if rms(0, 0.8) > 20 || rms(2.05, 2.2) > 20 || rms(1.2, 1.35) > 20 {
		t.Fatal("Opus tone did not preserve the leading, trailing and between-beep silence")
	}
	if middle := rms(1.45, 1.6); middle < 150 || middle > 350 {
		t.Fatalf("decoded 1%% tone RMS %f is silent or exceeds the conservative signal limit", middle)
	}

	crossings := 0
	for i := int(1.45*SampleRate) + 1; i < int(1.6*SampleRate); i++ {
		if samples[i] >= 0 && samples[i-1] < 0 {
			crossings++
		}
	}
	if crossings < 63 || crossings > 69 {
		t.Fatalf("unexpected tone frequency: %d positive zero crossings in 150 ms", crossings)
	}
}

func TestOpusToneValidationAndCancellation(t *testing.T) {
	for _, options := range []ToneOptions{
		{LevelPercent: -1, DurationSeconds: 1},
		{LevelPercent: 101, DurationSeconds: 1},
		{LevelPercent: 1, DurationSeconds: 0},
		{LevelPercent: 1, DurationSeconds: 31},
	} {
		if _, err := OpusTone(context.Background(), options); err == nil {
			t.Fatalf("invalid tone options accepted: %+v", options)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpusTone(ctx, ToneOptions{LevelPercent: 1, DurationSeconds: 1}); err != context.Canceled {
		t.Fatalf("canceled encoding returned %v", err)
	}
}

func TestOpusToneZeroLevelIsSilence(t *testing.T) {
	frames, err := OpusTone(context.Background(), ToneOptions{LevelPercent: 0, DurationSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}

	decoder, err := goopus.NewDecoder(SampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, OpusFrameSamples)
	var peak int16
	for _, packet := range frames {
		n, err := decoder.Decode(packet, pcm)
		if err != nil || n != OpusFrameSamples {
			t.Fatalf("decode packet: %d samples, %v", n, err)
		}
		for _, sample := range pcm {
			if absolute := int16(math.Abs(float64(sample))); absolute > peak {
				peak = absolute
			}
		}
	}
	if peak > 1 {
		t.Fatalf("zero-level tone decoded with peak %d", peak)
	}
}

func TestOpusToneExperimentBitrates(t *testing.T) {
	options := ToneOptions{LevelPercent: 100, DurationSeconds: 1}
	sizes := make([]int, 0, 3)
	for _, bitrate := range []int{24000, 48000, 64000} {
		packets, err := OpusToneAtBitrate(context.Background(), options, bitrate)
		if err != nil {
			t.Fatalf("encode %d bps: %v", bitrate, err)
		}
		decoder, err := goopus.NewDecoder(SampleRate, 1)
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		pcm := make([]int16, OpusFrameSamples)
		for _, packet := range packets {
			n, err := decoder.Decode(packet, pcm)
			if err != nil || n != OpusFrameSamples {
				t.Fatalf("decode %d bps packet: %d samples, %v", bitrate, n, err)
			}
			total += len(packet)
		}
		sizes = append(sizes, total)
	}
	if sizes[0] >= sizes[1] || sizes[1] >= sizes[2] {
		t.Fatalf("encoded sizes did not increase with requested bitrates: %v", sizes)
	}
	if _, err := OpusToneAtBitrate(context.Background(), options, 32000); err == nil {
		t.Fatal("unsupported experiment bitrate was accepted")
	}
}
