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

type webRTCFrameDecoder struct {
	pending []byte
}

func validWebRTCFrameHeader(header []byte) bool {
	return (header[0] == webRTCFrameHeader || header[0] == webRTCFrameBody) &&
		header[1] >= webRTCFormatJSON && header[1] <= webRTCFormatBytes &&
		header[2] <= 1 && header[3] == 0
}

func (d *webRTCFrameDecoder) feed(data []byte, accept func(webRTCFrame) error) error {
	total, count := 0, 0
	for len(data) > 0 || len(d.pending) >= 8 {
		if len(d.pending) < 8 {
			n := min(8-len(d.pending), len(data))
			d.pending = append(d.pending, data[:n]...)
			data = data[n:]
			if len(d.pending) < 8 {
				return nil
			}
		}
		size := binary.BigEndian.Uint32(d.pending[4:8])
		if !validWebRTCFrameHeader(d.pending) || size > webRTCFrameLimit-8 {
			return errors.New("invalid WebRTC data channel frame")
		}
		frameLength := 8 + int(size)
		n := min(frameLength-len(d.pending), len(data))
		d.pending = append(d.pending, data[:n]...)
		data = data[n:]
		if len(d.pending) < frameLength {
			return nil
		}
		count++
		if count > 64 {
			return errors.New("too many WebRTC data channel frames")
		}
		frames, err := decodeWebRTCFrames(d.pending)
		if err != nil {
			return err
		}
		d.pending = nil
		total += len(frames[0].payload)
		if total > webRTCFrameLimit {
			return errors.New("WebRTC data channel message is too large")
		}
		if err := accept(frames[0]); err != nil {
			return err
		}
	}
	return nil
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
		kind, format, compressed := data[0], data[1], data[2]
		valid := validWebRTCFrameHeader(data)
		size := binary.BigEndian.Uint32(data[4:8])
		data = data[8:]
		if !valid || size > uint32(len(data)) {
			return nil, errors.New("invalid WebRTC data channel frame")
		}
		payload := data[:int(size)]
		data = data[int(size):]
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
