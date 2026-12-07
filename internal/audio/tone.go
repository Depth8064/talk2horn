package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"
)

const SampleRate = 24000
const FrameSamples = 1024

// Tone encodes a fixed, low-level signal; it does not set physical speaker volume.
func Tone(ctx context.Context) ([][]byte, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("audio test requires FFmpeg on PATH; use the packaged Docker image or install FFmpeg")
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "aevalsrc=0.01*sin(2*PI*440*t):s=24000:d=1",
		"-af", "afade=t=in:d=0.2,afade=t=out:st=0.8:d=0.2,adelay=900:all=1,apad=pad_dur=0.3",
		"-c:a", "aac", "-profile:a", "aac_low", "-ar", "24000", "-ac", "1",
		"-b:a", "64000", "-threads", "1", "-f", "adts", "pipe:1")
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
	if len(frames) < 50 || len(frames) > 60 {
		return nil, fmt.Errorf("test tone must contain 50 to 60 frames, got %d", len(frames))
	}
	return frames, nil
}
