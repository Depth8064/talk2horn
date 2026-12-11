package audio

import (
	"context"
	"encoding/binary"
	"testing"

	goopus "github.com/tphakala/go-opus/opus"
)

func TestOpusPreviewWAVDecodesGeneratedPackets(t *testing.T) {
	packets, err := OpusTone(context.Background(), ToneOptions{LevelPercent: 30, DurationSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	wav, err := OpusPreviewWAV(packets)
	if err != nil {
		t.Fatal(err)
	}
	if string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" ||
		binary.LittleEndian.Uint32(wav[24:28]) != SampleRate ||
		len(wav) != 44+len(packets)*OpusFrameSamples*2 {
		t.Fatal("invalid preview WAV format or length")
	}
	decoder, err := goopus.NewDecoder(SampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, OpusFrameSamples)
	for i, packet := range packets {
		n, err := decoder.Decode(packet, pcm)
		if err != nil || n != len(pcm) {
			t.Fatalf("decode packet %d: %v", i, err)
		}
		for j, sample := range pcm {
			got := int16(binary.LittleEndian.Uint16(wav[44+(i*OpusFrameSamples+j)*2:]))
			if got != sample {
				t.Fatalf("preview differs from decoded packet %d sample %d", i, j)
			}
		}
	}
}

func TestOpusPreviewWAVRejectsInvalidPackets(t *testing.T) {
	for _, packets := range [][][]byte{nil, {{1}}, make([][]byte, 1561)} {
		if _, err := OpusPreviewWAV(packets); err == nil {
			t.Fatal("invalid packets accepted")
		}
	}
}
