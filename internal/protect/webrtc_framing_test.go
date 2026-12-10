package protect

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"testing"
)

func TestWebRTCFraming(t *testing.T) {
	frame, err := encodeWebRTCFrame(webRTCFrameHeader, webRTCFormatJSON, []byte(`{"type":"message"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := encodeWebRTCFrame(webRTCFrameBody, webRTCFormatText, []byte(`{"type":"offer"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeWebRTCFrames(append(frame, body...))
	if err != nil || len(got) != 2 || string(got[0].payload) != `{"type":"message"}` ||
		got[1].kind != webRTCFrameBody || string(got[1].payload) != `{"type":"offer"}` {
		t.Fatalf("invalid framed messages: %#v %v", got, err)
	}
}

func TestWebRTCFramingRejectsMalformedAndExpandedData(t *testing.T) {
	valid, err := encodeWebRTCFrame(webRTCFrameBody, webRTCFormatText, bytes.Repeat([]byte("x"), webRTCFrameLimit))
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(bytes.Repeat([]byte("x"), webRTCFrameLimit+1)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	bomb := make([]byte, 8+compressed.Len())
	bomb[0], bomb[1], bomb[2] = webRTCFrameBody, webRTCFormatText, 1
	binary.BigEndian.PutUint32(bomb[4:8], uint32(compressed.Len()))
	copy(bomb[8:], compressed.Bytes())
	for _, invalid := range [][]byte{valid[:7], valid[:len(valid)-1], bomb, {9, 1, 0, 0, 0, 0, 0, 0}} {
		if _, err := decodeWebRTCFrames(invalid); err == nil {
			t.Fatal("accepted malformed frame")
		}
	}
}

func TestWebRTCFrameDecoderSplitMessages(t *testing.T) {
	header, err := encodeWebRTCFrame(webRTCFrameHeader, webRTCFormatJSON, []byte(`{"statusCode":500}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := encodeWebRTCFrame(webRTCFrameBody, webRTCFormatBytes, []byte("private body"))
	if err != nil {
		t.Fatal(err)
	}
	var decoder webRTCFrameDecoder
	var frames []webRTCFrame
	accept := func(frame webRTCFrame) error {
		frames = append(frames, frame)
		return nil
	}
	if err := decoder.feed(header[:3], accept); err != nil || len(frames) != 0 {
		t.Fatalf("partial header: %v, frames %d", err, len(frames))
	}
	if err := decoder.feed(append(header[3:], body[:8]...), accept); err != nil || len(frames) != 1 {
		t.Fatalf("complete header and partial body: %v, frames %d", err, len(frames))
	}
	if err := decoder.feed(body[8:], accept); err != nil || len(frames) != 2 ||
		string(frames[1].payload) != "private body" || len(decoder.pending) != 0 {
		t.Fatalf("split body: %v, frames %d", err, len(frames))
	}
}

func TestWebRTCFrameDecoderBoundsAndCallback(t *testing.T) {
	var decoder webRTCFrameDecoder
	oversized := make([]byte, 8)
	oversized[0], oversized[1] = webRTCFrameBody, webRTCFormatBytes
	for _, size := range []uint32{webRTCFrameLimit, ^uint32(0)} {
		binary.BigEndian.PutUint32(oversized[4:], size)
		if err := decoder.feed(oversized, func(webRTCFrame) error { return nil }); err == nil {
			t.Fatal("accepted oversized declared frame")
		}
		decoder = webRTCFrameDecoder{}
	}
	frame, err := encodeWebRTCFrame(webRTCFrameHeader, webRTCFormatJSON, []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	decoder = webRTCFrameDecoder{}
	stop := errors.New("stop")
	count := 0
	err = decoder.feed(append(frame, frame...), func(webRTCFrame) error {
		count++
		return stop
	})
	if !errors.Is(err, stop) || count != 1 {
		t.Fatalf("callback failure did not stop decoding: %v, frames %d", err, count)
	}
	decoder = webRTCFrameDecoder{}
	if err := decoder.feed(bytes.Repeat(frame, 65), func(webRTCFrame) error { return nil }); err == nil {
		t.Fatal("accepted too many frames in one message")
	}
}
