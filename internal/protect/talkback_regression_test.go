package protect

import (
	"context"
	"net/http"
	"net/http/httptest"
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
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if err := conn.Write(r.Context(), websocket.MessageText, []byte("unexpected")); err != nil {
			t.Error(err)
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
	err = client.TestTone(ctx, "fixture", frames)
	if err == nil || !strings.Contains(err.Error(), "unexpected audio-session message") || time.Since(start) > 2*time.Second {
		t.Fatalf("unexpected message did not terminate session promptly: %v", err)
	}
}

func TestSlowWriteDoesNotCauseBurst(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	frames := make([][]byte, 4)
	var started, finished []time.Time
	_, err := sendFrames(ctx, frames, func(ctx context.Context, _ []byte) error {
		started = append(started, time.Now())
		if len(started) == 1 {
			if err := waitUntil(ctx, time.Now().Add(80*time.Millisecond)); err != nil {
				return err
			}
		}
		finished = append(finished, time.Now())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if gap := started[1].Sub(finished[0]); gap < 40*time.Millisecond {
		t.Fatalf("slow write caused a catch-up burst: %s", gap)
	}
}
