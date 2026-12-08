package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"time"
)

const SampleRate = 24000
const FrameSamples = 1024

type ToneOptions struct {
	LevelPercent    int
	DurationSeconds int
}

func (o ToneOptions) Validate() error {
	if o.LevelPercent < 0 || o.LevelPercent > 100 || o.DurationSeconds < 1 || o.DurationSeconds > 30 {
		return errors.New("tone level must be 0 to 100 percent and duration must be 1 to 30 seconds")
	}
	return nil
}

// Tone controls digital signal level, not physical speaker volume.
func Tone(ctx context.Context, options ToneOptions) ([][]byte, error) {
	return ToneAtBitrate(ctx, options, 64000)
}

func ToneAtBitrate(ctx context.Context, options ToneOptions, bitrate int) ([][]byte, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if bitrate != 48000 && bitrate != 64000 {
		return nil, errors.New("audio experiment bitrate must be 48000 or 64000")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("audio test requires FFmpeg on PATH; use the packaged Docker image or install FFmpeg")
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=(%d/100)*sin(2*PI*440*t):s=24000:d=%d", options.LevelPercent, options.DurationSeconds),
		"-af", fmt.Sprintf("afade=t=in:d=0.2,afade=t=out:st=%d.8:d=0.2,adelay=900:all=1,apad=pad_dur=0.3", options.DurationSeconds-1),
		"-c:a", "aac", "-profile:a", "aac_low", "-ar", "24000", "-ac", "1",
		"-b:a", strconv.Itoa(bitrate), "-threads", "1", "-f", "adts", "pipe:1")
	output := &boundedBuffer{limit: 256 << 10}
	cmd.Stdout, cmd.Stderr = output, io.Discard
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("FFmpeg could not encode the test tone; check that its native AAC encoder and audio filters are available")
	}
	return Frames(output.buffer.Bytes())
}

type boundedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		return 0, errors.New("encoded test tone exceeds its size limit")
	}
	return b.buffer.Write(p)
}

// Frames requires complete AAC-LC, 24 kHz mono ADTS frames, with no resynchronization.
func Frames(data []byte) ([][]byte, error) {
	var frames [][]byte
	for len(data) != 0 {
		if len(data) < 7 || data[0] != 0xff || data[1]&0xfe != 0xf0 ||
			data[2]>>6 != 1 || (data[2]>>2)&15 != 6 ||
			((data[2]&1)<<2|data[3]>>6) != 1 || data[6]&3 != 0 {
			return nil, errors.New("test tone is not complete AAC-LC 24 kHz mono ADTS")
		}
		size := int(data[3]&3)<<11 | int(data[4])<<3 | int(data[5])>>5
		header := 7
		if data[1]&1 == 0 {
			header = 9
		}
		if size <= header || size > len(data) {
			return nil, errors.New("test tone contains a truncated or empty ADTS frame")
		}
		frames = append(frames, data[:size])
		data = data[size:]
	}
	if len(frames) < 50 || len(frames) > 740 {
		return nil, fmt.Errorf("test tone must contain 50 to 740 frames, got %d", len(frames))
	}
	return frames, nil
}
