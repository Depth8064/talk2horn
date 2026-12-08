package protect

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/coder/websocket"
)

func TestTalkbackUnexpectedMessageStopsPromptly(t *testing.T) {
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}

		if serveTalkbackAuth(t, w, r) {
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if err := conn.Write(r.Context(), websocket.MessageText, []byte("unexpected")); err != nil {
			t.Error(err)
		}
		// Let the client reject the message before closing the transport.
		for {
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.SignIn(ctx, ""); err != nil {
		t.Fatal(err)
	}
	frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
	frames := make([][]byte, 53)
	for i := range frames {
		frames[i] = frame
	}
	start := time.Now()
	err = client.TestTone(ctx, "fixture", frames, false, nil)
	if err == nil || !strings.Contains(err.Error(), "unexpected audio-session message") || time.Since(start) > 2*time.Second {
		t.Fatalf("unexpected message did not terminate session promptly: %v", err)
	}
}

func TestTalkbackCloseDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		want string
	}{
		{"permission", 4403, "WebSocket code 4403"},
		{"normal", 1000, "WebSocket code 1000"},
		{"empty close frame", int(websocket.StatusNoStatusRcvd), "without a WebSocket close code"},
		{"abrupt", -1, "without a WebSocket close code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
					return
				}
				if serveTalkbackAuth(t, w, r) {
					return
				}
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				if tc.code >= 0 {
					if err := conn.Close(websocket.StatusCode(tc.code), "private-reason-must-not-escape"); err != nil {
						t.Error(err)
					}
				}
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := client.SignIn(ctx, ""); err != nil {
				t.Fatal(err)
			}
			frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
			frames := make([][]byte, 53)
			for i := range frames {
				frames[i] = frame
			}
			err = client.TestTone(ctx, "fixture", frames, false, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-reason-must-not-escape") {
				t.Fatalf("unexpected close diagnostic: %v", err)
			}
		})
	}
}

func TestSlowWriteDoesNotCauseBurst(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time write pacing; run without -short for full validation")
	}
	for _, startupBuffer := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		delayed := 1
		if startupBuffer {
			delayed = 11
		}
		frames := make([][]byte, delayed+3)
		var started, finished []time.Time
		_, err := sendFrames(ctx, frames, startupBuffer, func(ctx context.Context, _ []byte) error {
			started = append(started, time.Now())
			if len(started) == delayed {
				if err := waitUntil(ctx, time.Now().Add(80*time.Millisecond)); err != nil {
					return err
				}
			}
			finished = append(finished, time.Now())
			return nil
		})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if gap := started[delayed].Sub(finished[delayed-1]); gap < 40*time.Millisecond {
			t.Fatalf("slow write caused a catch-up burst (buffer=%t): %s", startupBuffer, gap)
		}
	}
}

func TestStartupBufferShortStreamAndCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("startup buffer timing; run without -short for full validation")
	}
	for _, stop := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		frames := [][]byte{{1}, {2}, {3}, {4}, {5}}
		start := time.Now()
		writes := 0
		end, err := sendFrames(ctx, frames, true, func(writeCtx context.Context, frame []byte) error {
			if writeCtx.Err() != nil || frame[0] != byte(writes+1) {
				t.Fatal("startup buffer lost frame order or cancellation")
			}
			writes++
			if stop && writes == 2 {
				cancel()
			}
			return nil
		})
		cancel()
		if stop {
			if !errors.Is(err, context.Canceled) || writes != 2 {
				t.Fatal("startup buffer continued writing after cancellation")
			}
		} else if err != nil || writes != 5 || time.Since(start) >= 100*time.Millisecond ||
			end.Sub(start) < time.Duration(5*1024)*time.Second/24000-time.Microsecond {
			t.Fatalf("short startup buffer did not preserve its queued duration: %d writes, %v", writes, err)
		}
	}
}

func TestLongTonePacing(t *testing.T) {
	if testing.Short() {
		t.Skip("long real-time pacing; run without -short for full validation")
	}
	if os.Getenv("TALK2HORN_LONG_AUDIO_TEST") != "1" {
		t.Skip("set TALK2HORN_LONG_AUDIO_TEST=1 for the real-time 30-second pacing test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	frames := make([][]byte, 733)
	count := 0
	var last time.Time
	_, err := sendFrames(ctx, frames, false, func(ctx context.Context, _ []byte) error {
		now := time.Now()
		if !last.IsZero() && now.Sub(last) < 40*time.Millisecond {
			t.Error("long stream sent a catch-up burst")
		}
		last = now
		count++
		return waitUntil(ctx, now.Add(2*time.Millisecond))
	})
	if err != nil || count != len(frames) {
		t.Fatalf("long stream stopped after %d frames: %v", count, err)
	}
}

func TestTalkbackWithheldPayloadStopsStream(t *testing.T) {
	release := make(chan struct{})
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}

		if serveTalkbackAuth(t, w, r) {
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		if err := rw.Flush(); err != nil {
			t.Error(err)
			return
		}
		for i := 0; i < 2; i++ {
			header := make([]byte, 2)
			if _, err := io.ReadFull(rw, header); err != nil {
				t.Error(err)
				return
			}
			length := int(header[1] & 0x7f)
			if length != 8 || header[1]&0x80 == 0 {
				t.Error("unexpected frame")
				return
			}
			if _, err := io.CopyN(io.Discard, rw, int64(length+4)); err != nil {
				t.Error(err)
				return
			}
		}
		// Send a data header but deliberately withhold the payload.
		if _, err := rw.Write([]byte{0x81, 0x7d}); err != nil {
			t.Error(err)
			return
		}
		if err := rw.Flush(); err != nil {
			t.Error(err)
			return
		}
		<-release
	}))
	defer console.Close()
	defer close(release)
	client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.SignIn(ctx, ""); err != nil {
		t.Fatal(err)
	}
	frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
	frames := make([][]byte, 53)
	for i := range frames {
		frames[i] = frame
	}
	start := time.Now()
	err = client.TestTone(ctx, "fixture", frames, false, nil)
	if err == nil || !strings.Contains(err.Error(), "unexpected audio-session message") || time.Since(start) > 4*time.Second {
		t.Fatalf("withheld payload blocked or hid shutdown failure: %v", err)
	}
}

func TestTalkbackWithheldPayloadCannotBlockShutdown(t *testing.T) {
	headerSent := make(chan struct{})
	release := make(chan struct{})
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		if _, err := rw.Write([]byte{0x81, 0x7d}); err != nil {
			t.Error(err)
			return
		}
		if err := rw.Flush(); err != nil {
			t.Error(err)
			return
		}
		close(headerSent)
		<-release
	}))
	defer console.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(console.URL, "https"), &websocket.DialOptions{HTTPClient: console.Client()})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-headerSent:
	case <-ctx.Done():
		t.Fatal("fixture did not send the withheld-payload header")
	}
	done := make(chan error, 1)
	go func() { done <- closeAudioSession(conn) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("close audio session: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("withheld payload blocked audio-session shutdown")
	}
}
