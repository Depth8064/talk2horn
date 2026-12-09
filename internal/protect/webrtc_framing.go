package protect

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
)

const (
	webRTCFrameHeader = 1
	webRTCFrameBody   = 2
	webRTCFormatJSON  = 1
	webRTCFormatText  = 2
	webRTCFormatBytes = 3
	webRTCFrameLimit  = 256 << 10
)

type webRTCFrame struct {
	kind    byte
	format  byte
	payload []byte
}

func encodeWebRTCFrame(kind, format byte, payload []byte) ([]byte, error) {
	if len(payload) > webRTCFrameLimit || (kind != webRTCFrameHeader && kind != webRTCFrameBody) ||
		format < webRTCFormatJSON || format > webRTCFormatBytes {
		return nil, errors.New("invalid WebRTC data channel frame")
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(payload); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if compressed.Len() > webRTCFrameLimit {
		return nil, errors.New("WebRTC data channel frame is too large")
	}
	frame := make([]byte, 8+compressed.Len())
	frame[0], frame[1], frame[2] = kind, format, 1
	binary.BigEndian.PutUint32(frame[4:8], uint32(compressed.Len()))
	copy(frame[8:], compressed.Bytes())
	return frame, nil
}

func decodeWebRTCFrames(data []byte) ([]webRTCFrame, error) {
	if len(data) > webRTCFrameLimit {
		return nil, errors.New("WebRTC data channel message is too large")
	}
	var frames []webRTCFrame
	total := 0
	for len(data) > 0 {
		if len(frames) >= 64 {
			return nil, errors.New("too many WebRTC data channel frames")
		}
		if len(data) < 8 {
			return nil, errors.New("truncated WebRTC data channel frame")
		}
		kind, format, compressed, reserved := data[0], data[1], data[2], data[3]
		size := int(binary.BigEndian.Uint32(data[4:8]))
		data = data[8:]
		if (kind != webRTCFrameHeader && kind != webRTCFrameBody) ||
			format < webRTCFormatJSON || format > webRTCFormatBytes ||
			compressed > 1 || reserved != 0 || size > len(data) {
			return nil, errors.New("invalid WebRTC data channel frame")
		}
		payload := data[:size]
		data = data[size:]
		if compressed == 1 {
			reader, err := zlib.NewReader(bytes.NewReader(payload))
			if err != nil {
				return nil, errors.New("invalid compressed WebRTC frame")
			}
			payload, err = io.ReadAll(io.LimitReader(reader, webRTCFrameLimit+1))
			closeErr := reader.Close()
			if err != nil || closeErr != nil || len(payload) > webRTCFrameLimit {
				return nil, errors.New("invalid compressed WebRTC frame")
			}
		}
		total += len(payload)
		if total > webRTCFrameLimit {
			return nil, errors.New("WebRTC data channel message is too large")
		}
		frames = append(frames, webRTCFrame{kind: kind, format: format, payload: payload})
	}
	return frames, nil
}
