package audio

import (
	"encoding/binary"
	"errors"
	"fmt"

	goopus "github.com/tphakala/go-opus/opus"
)

// OpusPreviewWAV decodes the test's Opus packets into a mono PCM WAV.
func OpusPreviewWAV(packets [][]byte) ([]byte, error) {
	if len(packets) == 0 || len(packets) > (opusPreRoll+30*SampleRate+opusTail)/OpusFrameSamples {
		return nil, errors.New("invalid number of Opus preview packets")
	}
	decoder, err := goopus.NewDecoder(SampleRate, 1)
	if err != nil {
		return nil, errors.New("unable to initialize the Opus preview decoder")
	}
	dataSize := len(packets) * OpusFrameSamples * 2
	wav := make([]byte, 44+dataSize)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+dataSize))
	copy(wav[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], SampleRate)
	binary.LittleEndian.PutUint32(wav[28:32], SampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataSize))
	pcm := make([]int16, OpusFrameSamples)
	for i, packet := range packets {
		if len(packet) < 2 || len(packet) > 1275 {
			return nil, fmt.Errorf("invalid Opus preview packet %d", i)
		}
		n, err := decoder.Decode(packet, pcm)
		if err != nil || n != len(pcm) {
			return nil, fmt.Errorf("unable to decode Opus preview packet %d", i)
		}
		for j, sample := range pcm {
			binary.LittleEndian.PutUint16(wav[44+(i*OpusFrameSamples+j)*2:], uint16(sample))
		}
	}
	return wav, nil
}
