package protect

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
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
