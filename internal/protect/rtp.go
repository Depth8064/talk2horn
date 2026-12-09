package protect

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
)

const (
	opusRTPPayloadType = 111
	opusRTPClockRate   = 48000
	rtpHeaderSize      = 12
	maxOpusPacketSize  = 1275
)

type rtpState struct {
	sequence  uint16
	timestamp uint32
	ssrc      uint32
}

func newRTPState() (rtpState, error) {
	var seed [10]byte
	if _, err := io.ReadFull(rand.Reader, seed[:]); err != nil {
		return rtpState{}, errors.New("unable to initialize the Opus RTP session")
	}
	return rtpState{
		sequence:  binary.BigEndian.Uint16(seed[0:2]),
		ssrc:      binary.BigEndian.Uint32(seed[2:6]),
		timestamp: binary.BigEndian.Uint32(seed[6:10]),
	}, nil
}

func (s rtpState) packet(payload []byte) []byte {
	packet := make([]byte, rtpHeaderSize+len(payload))
	packet[0] = 0x80
	packet[1] = opusRTPPayloadType
	binary.BigEndian.PutUint16(packet[2:4], s.sequence)
	binary.BigEndian.PutUint32(packet[4:8], s.timestamp)
	binary.BigEndian.PutUint32(packet[8:12], s.ssrc)
	copy(packet[rtpHeaderSize:], payload)
	return packet
}

func opusPacketDuration(packet []byte) (uint32, error) {
	if len(packet) == 0 || len(packet) > maxOpusPacketSize {
		return 0, errors.New("Opus packet has an invalid size")
	}

	config := int(packet[0] >> 3)
	var frameSamples uint32
	switch {
	case config < 12:
		frameSamples = [...]uint32{480, 960, 1920, 2880}[config&3]
	case config < 16:
		frameSamples = [...]uint32{480, 960}[config&1]
	default:
		frameSamples = 120 << (config & 3)
	}

	var frameCount uint32
	switch packet[0] & 3 {
	case 0:
		frameCount = 1
	case 1, 2:
		frameCount = 2
	default:
		if len(packet) < 2 {
			return 0, errors.New("Opus packet is missing its frame count")
		}
		frameCount = uint32(packet[1] & 0x3f)
		if frameCount == 0 {
			return 0, errors.New("Opus packet contains no frames")
		}
	}

	duration := frameSamples * frameCount
	if duration > 5760 {
		return 0, errors.New("Opus packet exceeds the 120 ms duration limit")
	}
	return duration, nil
}

func validateOpusFrames(frames [][]byte) error {
	if len(frames) == 0 || len(frames) > 1560 {
		return errors.New("Opus test packet count is outside its supported bounds")
	}
	for _, frame := range frames {
		duration, err := opusPacketDuration(frame)
		if err != nil || duration != opusRTPClockRate/50 {
			return errors.New("Opus test requires one valid 20 ms packet per RTP datagram")
		}
	}
	return nil
}
