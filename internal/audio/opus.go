package audio

import (
	"context"
	"errors"
	"math"
	"time"

	goopus "github.com/tphakala/go-opus/opus"
)

const (
	OpusBitrate       = 48000
	OpusFrameSamples  = SampleRate / 50
	OpusFrameDuration = 20 * time.Millisecond
	OpusClockRate     = 48000
	opusPreRoll       = SampleRate * 900 / 1000
	opusTail          = SampleRate * 300 / 1000
	// The tone pulses as 250 ms beeps with 250 ms gaps so it stands out in noise.
	opusBeepOn       = SampleRate / 4
	opusBeepPeriod   = SampleRate / 2
	opusBeepRamp     = SampleRate / 100
	opusPacketBuffer = 1276
)

func OpusTone(ctx context.Context, options ToneOptions) ([][]byte, error) {
	return OpusToneAtBitrate(ctx, options, OpusBitrate)
}

func OpusToneAtBitrate(ctx context.Context, options ToneOptions, bitrate int) ([][]byte, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if bitrate != 24000 && bitrate != 48000 && bitrate != 64000 {
		return nil, errors.New("Opus experiment bitrate must be 24000, 48000 or 64000")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	encoder, err := goopus.NewEncoder(goopus.EncoderConfig{
		SampleRate: SampleRate, Channels: 1, Bitrate: bitrate, ConstrainedVBR: true,
	})
	if err != nil {
		return nil, errors.New("unable to initialize the Opus tone encoder")
	}

	totalSamples := opusPreRoll + options.DurationSeconds*SampleRate + opusTail
	if totalSamples%OpusFrameSamples != 0 {
		return nil, errors.New("Opus tone duration does not align to a 20 ms packet boundary")
	}
	frames := make([][]byte, 0, totalSamples/OpusFrameSamples)
	pcm := make([]int16, OpusFrameSamples)
	packet := make([]byte, opusPacketBuffer)
	toneSamples := options.DurationSeconds * SampleRate
	amplitude := float64(options.LevelPercent) / 100

	for frame := 0; frame < totalSamples/OpusFrameSamples; frame++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i := range pcm {
			sample := frame*OpusFrameSamples + i - opusPreRoll
			if sample < 0 || sample >= toneSamples {
				pcm[i] = 0
				continue
			}
			phase := sample % opusBeepPeriod
			if phase >= opusBeepOn {
				pcm[i] = 0
				continue
			}
			envelope := math.Min(1, float64(phase)/opusBeepRamp)
			envelope = math.Min(envelope, float64(opusBeepOn-phase)/opusBeepRamp)
			value := amplitude * envelope * math.Sin(2*math.Pi*440*float64(sample)/SampleRate)
			pcm[i] = int16(math.Round(value * math.MaxInt16))
		}

		n, err := encoder.Encode(pcm, packet)
		if err != nil {
			return nil, errors.New("unable to encode an Opus tone packet")
		}
		if n < 2 || n > 1275 {
			return nil, errors.New("Opus encoder returned an invalid packet size")
		}
		frames = append(frames, append([]byte(nil), packet[:n]...))
	}

	return frames, nil
}
