package protect

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/coder/websocket"
)

func TestTalkbackFramesAndCancellation(t *testing.T) {
	for _, mode := range []string{"complete", "cancel", "close-timeout"} {
		t.Run(mode, func(t *testing.T) {
			timeout := 8 * time.Second
			if mode == "close-timeout" {
				timeout = 3500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			received := make(chan []time.Time, 1)
			frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
			var console *httptest.Server
			console = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture-token", Path: "/"})
					return
				}
				cookie, err := r.Cookie("TOKEN")
				if err != nil || cookie.Value != "fixture-token" || r.Header.Get("Origin") != console.URL ||
					r.URL.Path != "/proxy/protect/ws/talkback" || r.URL.Query().Get("speaker") != "horn & id" {
					t.Error("wrong authenticated audio destination or headers")
					http.Error(w, "refused", 403)
					return
				}
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				var times []time.Time
				for {
					kind, data, err := conn.Read(ctx)
					if err != nil {
						break
					}
					if kind != websocket.MessageBinary || !bytes.Equal(data, frame) {
						t.Error("message is not one complete binary ADTS frame")
					}
					times = append(times, time.Now())
					if mode == "cancel" && len(times) == 2 {
						cancel()
					}
					if mode == "close-timeout" && len(times) == 53 {
						<-ctx.Done()
						break
					}
				}
				received <- times
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture-password", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SignIn(ctx, ""); err != nil {
				t.Fatal(err)
			}
			frames := make([][]byte, 53)
			for i := range frames {
				frames[i] = frame
			}
			start := time.Now()
			err = client.TestTone(ctx, "horn & id", frames)
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled stream: %v", err)
				}
			} else if mode == "close-timeout" {
				if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 4*time.Second {
					t.Fatalf("close handshake did not honor the session deadline: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			times := <-received
			if mode == "cancel" {
				if len(times) > 3 || time.Since(start) > 2*time.Second {
					t.Fatal("cancellation did not stop audio promptly")
				}
			} else {
				if len(times) != 53 || times[0].Sub(start) < 350*time.Millisecond {
					t.Fatal("wrong frame count or missing arming wait")
				}
				elapsed := times[52].Sub(times[0])
				if elapsed < 2150*time.Millisecond || elapsed > 2500*time.Millisecond {
					t.Fatalf("incorrect frame pacing: %s", elapsed)
				}
				for i := 1; i < len(times); i++ {
					if times[i].Sub(times[i-1]) < 15*time.Millisecond {
						t.Fatal("audio frames were sent in a catch-up burst")
					}
				}
			}
		})
	}
}

func TestTalkbackRefusalRequiresExplicitSignIn(t *testing.T) {
	upgrades := 0
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}

		upgrades++
		http.Error(w, "private-response-must-not-escape", 403)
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
	frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
	frames := make([][]byte, 53)
	for i := range frames {
		frames[i] = frame
	}
	err = client.TestTone(context.Background(), "fixture", frames)
	if err == nil || strings.Contains(err.Error(), "private-response") || upgrades != 1 || client.Authenticated() {
		t.Fatal("refused session leaked its body, replayed audio, or retained authentication")
	}
}
