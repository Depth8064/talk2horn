package protect

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/config"
)

func TestOpusRTPFramesAndEndpoint(t *testing.T) {
	listener, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.LocalAddr().(*net.UDPAddr).Port

	type receivedPacket struct {
		packet []byte
		at     time.Time
	}
	received := make(chan receivedPacket, 3)
	readErr := make(chan error, 1)
	go func() {
		for range 3 {
			_ = listener.SetReadDeadline(time.Now().Add(2 * time.Second))
			buffer := make([]byte, 1500)
			n, _, err := listener.ReadFromUDP(buffer)
			if err != nil {
				readErr <- err
				return
			}
			received <- receivedPacket{packet: append([]byte(nil), buffer[:n]...), at: time.Now()}
		}
	}()

	var endpointRequests int
	const sessionCookie = "fixture-session"
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: sessionCookie, Path: "/"})
			w.Header().Set("X-CSRF-Token", "fixture-csrf")
			return
		}
		if r.URL.Path != "/proxy/protect/api/tcp/talkback" {
			t.Errorf("unexpected Protect request path %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		endpointRequests++
		cookie, cookieErr := r.Cookie("TOKEN")
		if r.Method != http.MethodGet || r.URL.Query().Get("camera") != "horn & id" ||
			r.URL.Query().Get("source") != "ucore" || r.Header.Get("X-CSRF-Token") != "fixture-csrf" ||
			cookieErr != nil || cookie.Value != sessionCookie {
			t.Error("Opus negotiation did not use the authenticated Protect session and expected query")
		}
		fmt.Fprintf(w, `{"audioRemoteTrackUrl":"rtp://127.0.0.1:%d"}`, port)
	}))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	frames, err := audio.OpusTone(context.Background(), audio.ToneOptions{LevelPercent: 1, DurationSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	var progress []ToneProgress
	if err := client.TestOpusTone(context.Background(), "horn & id", "127.0.0.1", frames[:3], func(update ToneProgress) {
		progress = append(progress, update)
	}); err != nil {
		t.Fatal(err)
	}
	if endpointRequests != 1 {
		t.Fatalf("made %d negotiation requests, want one", endpointRequests)
	}

	packets := make([]receivedPacket, 3)
	for i := range packets {
		select {
		case packets[i] = <-received:
		case err := <-readErr:
			t.Fatal(err)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out receiving an RTP packet")
		}
	}
	var firstSequence uint16
	var firstTimestamp uint32
	var ssrc uint32
	for i, received := range packets {
		packet := received.packet
		if len(packet) < rtpHeaderSize+2 || packet[0] != 0x80 || packet[1] != opusRTPPayloadType {
			t.Fatalf("packet %d is not RTP version 2 with Opus payload type 111", i)
		}
		sequence := binary.BigEndian.Uint16(packet[2:4])
		timestamp := binary.BigEndian.Uint32(packet[4:8])
		packetSSRC := binary.BigEndian.Uint32(packet[8:12])
		if i == 0 {
			firstSequence, firstTimestamp, ssrc = sequence, timestamp, packetSSRC
		} else if sequence != firstSequence+uint16(i) || timestamp != firstTimestamp+uint32(i*960) || packetSSRC != ssrc {
			t.Fatalf("RTP sequence, timestamp, or SSRC is discontinuous at packet %d", i)
		}
		if string(packet[rtpHeaderSize:]) != string(frames[i]) {
			t.Fatalf("RTP payload %d does not contain exactly one Opus packet", i)
		}
		if i > 0 && received.at.Sub(packets[i-1].at) < 15*time.Millisecond {
			t.Fatal("RTP packets were sent in a catch-up burst")
		}
	}
	if len(progress) < 5 || progress[0].Stage != "opus_endpoint" || progress[0].HTTPStatus != http.StatusOK ||
		progress[1].Phase != "transport_ready" || progress[len(progress)-1].Phase != "draining" ||
		progress[len(progress)-1].FramesSent != 3 {
		t.Fatalf("unexpected Opus progress sequence: %+v", progress)
	}
}

func TestOpusRTPRejectsUntrustedOrInvalidEndpoints(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"wrong host", "rtp://127.0.0.2:5004"},
		{"wrong scheme", "udp://127.0.0.1:5004"},
		{"missing port", "rtp://127.0.0.1"},
		{"bad port", "rtp://127.0.0.1:65536"},
		{"user info", "rtp://user@127.0.0.1:5004"},
		{"path", "rtp://127.0.0.1:5004/private"},
		{"query", "rtp://127.0.0.1:5004?token=private"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := parseOpusTarget(test.url, netip.MustParseAddr("127.0.0.1"))
			if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "127.0.0.") {
				t.Fatalf("invalid RTP address leaked or was accepted: %v", err)
			}
		})
	}
}

func TestOpusRTPNegotiationErrorsAreBoundedAndSanitized(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusUnauthorized} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture-session", Path: "/"})
					return
				}
				http.Error(w, "private filterAddr error", status)
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SignIn(context.Background(), ""); err != nil {
				t.Fatal(err)
			}
			frames, err := audio.OpusTone(context.Background(), audio.ToneOptions{LevelPercent: 1, DurationSeconds: 1})
			if err != nil {
				t.Fatal(err)
			}
			err = client.TestOpusTone(context.Background(), "horn", "127.0.0.1", frames[:1], nil)
			var failure *TalkbackSetupError
			if !errors.As(err, &failure) || failure.Stage != "opus_endpoint" || failure.HTTPStatus != status ||
				strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "127.0.0.1") {
				t.Fatalf("unexpected or unsafe endpoint error: %v", err)
			}
			if status == http.StatusUnauthorized && client.Authenticated() {
				t.Fatal("401 did not invalidate Protect authentication")
			}
		})
	}
}

func TestOpusPacketDurationAndRTPWrapping(t *testing.T) {
	for _, test := range []struct {
		packet  []byte
		samples uint32
		ok      bool
	}{
		{[]byte{0xf8, 0x00}, 960, true},
		{[]byte{0xf9, 0x00}, 1920, true},
		{[]byte{0xfb}, 0, false},
		{[]byte{0xfb, 0x00}, 0, false},
		{[]byte{0xff, 0x31}, 0, false},
	} {
		samples, err := opusPacketDuration(test.packet)
		if test.ok && (err != nil || samples != test.samples) {
			t.Fatalf("packet %x duration = %d, %v; want %d", test.packet, samples, err, test.samples)
		}
		if !test.ok && err == nil {
			t.Fatalf("invalid Opus packet %x accepted", test.packet)
		}
	}

	state := rtpState{sequence: 65535, timestamp: ^uint32(0), ssrc: 7}
	first := state.packet([]byte{0xf8, 0x00})
	if binary.BigEndian.Uint16(first[2:4]) != 65535 || binary.BigEndian.Uint32(first[4:8]) != ^uint32(0) {
		t.Fatal("RTP packet lost its initial sequence or timestamp")
	}
	state.sequence++
	state.timestamp += 960
	second := state.packet([]byte{0xf8, 0x00})
	if binary.BigEndian.Uint16(second[2:4]) != 0 || binary.BigEndian.Uint32(second[4:8]) != 959 {
		t.Fatal("RTP sequence or timestamp did not wrap")
	}
}
