package protect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/coder/websocket"
)

func serveTalkbackAuth(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	t.Helper()
	switch r.URL.Path {
	case "/proxy/protect/api/bootstrap":
		if r.Method != http.MethodGet {
			t.Error("bootstrap must use GET")
		}
		w.Header().Set("X-CSRF-Token", "audio-csrf")
		fmt.Fprint(w, `{}`)
		return true
	case "/proxy/protect/api/auth/token":
		if r.Method != http.MethodPost || r.Header.Get("X-CSRF-Token") != "audio-csrf" {
			t.Error("token must use POST and refreshed CSRF")
		}
		if _, err := r.Cookie("TOKEN"); err != nil {
			t.Error("token minting requires the REST session cookie")
		}
		fmt.Fprint(w, `{"token":"fixture-audio-token"}`)
		return true
	}
	return false
}

func TestTalkbackFramesAndCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time transport pacing; run without -short for full validation")
	}
	for _, mode := range []string{"complete", "cancel", "startup", "buffered"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			received := make(chan []time.Time, 1)
			frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
			var console *httptest.Server
			console = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture-token", Path: "/"})
					http.SetCookie(w, &http.Cookie{Name: "unrelated", Value: "rest-only", Path: "/"})
					w.Header().Set("X-CSRF-Token", "rest-csrf")
					return
				}
				if serveTalkbackAuth(t, w, r) {
					return
				}
				cookie, err := r.Cookie("TOKEN")
				if err != nil || cookie.Value != "fixture-audio-token" || r.Header.Get("Origin") != console.URL ||
					len(r.Cookies()) != 1 || r.Header.Get("X-CSRF-Token") != "" ||
					r.Header.Get("X-Token") != "fixture-audio-token" || r.URL.Query().Get("token") != "fixture-audio-token" ||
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
				readCtx := ctx
				if mode == "startup" || mode == "buffered" {
					var stopReading context.CancelFunc
					readCtx, stopReading = context.WithTimeout(ctx, 100*time.Millisecond)
					defer stopReading()
				}
				var times []time.Time
				for {
					kind, data, err := conn.Read(readCtx)
					if err != nil {
						break
					}
					if kind != websocket.MessageBinary || !bytes.Equal(data, frame) {
						t.Error("message is not one complete binary ADTS frame")
					}
					times = append(times, time.Now())
					if mode == "buffered" && len(times) == 10 {
						readCtx = ctx
					}
					if (mode == "cancel" && len(times) == 2) || mode == "startup" {
						cancel()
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
			var progress []ToneProgress
			err = client.TestTone(ctx, "horn & id", frames, mode == "buffered", func(update ToneProgress) {
				progress = append(progress, update)
			})
			if mode != "complete" && mode != "buffered" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled stream: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			times := <-received
			if mode != "complete" && mode != "buffered" {
				if len(times) > 3 || time.Since(start) > 2*time.Second {
					t.Fatal("cancellation did not stop audio promptly")
				}
				if mode == "startup" && len(times) != 1 {
					t.Fatal("first audio frame did not arrive within the 100 ms startup deadline")
				}
			} else {
				if len(progress) != 56 || progress[0] != (ToneProgress{Phase: "connecting", Total: 53, AuthMode: TalkbackAuthProtectToken, TokenStatus: 200}) ||
					progress[1].Phase != "arming" ||
					progress[len(progress)-1] != (ToneProgress{Phase: "draining", FramesSent: 53, Total: 53}) {
					t.Fatalf("unexpected progress sequence: %+v", progress)
				}
				for i, update := range progress[2 : len(progress)-1] {
					if update != (ToneProgress{Phase: "sending", FramesSent: i + 1, Total: 53}) {
						t.Fatalf("unexpected frame progress: %+v", update)
					}
				}
				if len(times) != 53 {
					t.Fatal("wrong frame count")
				}
				elapsed := times[52].Sub(times[0])
				minimum, maximum, firstPaced := 2150*time.Millisecond, 2500*time.Millisecond, 1
				if mode == "buffered" {
					minimum, maximum, firstPaced = 1770*time.Millisecond, 2120*time.Millisecond, 10
					if times[9].Sub(times[0]) >= 100*time.Millisecond {
						t.Fatal("initial buffer was not sent within its startup deadline")
					}
					if time.Since(times[0]) < time.Duration(53*1024)*time.Second/24000+290*time.Millisecond {
						t.Fatal("stream closed before queued audio and the final drain completed")
					}
				}
				if elapsed < minimum || elapsed > maximum {
					t.Fatalf("incorrect frame pacing: %s", elapsed)
				}
				for i := firstPaced; i < len(times); i++ {
					if times[i].Sub(times[i-1]) < 15*time.Millisecond {
						t.Fatal("audio frames were sent in a catch-up burst")
					}
				}
			}
		})
	}
}

func TestTalkbackHandshakeLifetime(t *testing.T) {
	if testing.Short() {
		t.Skip("delayed handshake integration; run without -short for full validation")
	}
	for _, mode := range []string{"delayed", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
					return
				}
				if serveTalkbackAuth(t, w, r) {
					return
				}
				if mode == "cancel" {
					cancel()
					<-r.Context().Done()
					return
				}
				if err := waitUntil(r.Context(), time.Now().Add(3250*time.Millisecond)); err != nil {
					return
				}
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				_, _, _ = conn.Read(r.Context())
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SignIn(ctx, ""); err != nil {
				t.Fatal(err)
			}
			client.http.Timeout = 3 * time.Second
			frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
			frames := make([][]byte, 53)
			for i := range frames {
				frames[i] = frame
			}
			armed := false
			start := time.Now()
			err = client.TestTone(ctx, "fixture", frames, false, func(progress ToneProgress) {
				if progress.Phase == "arming" {
					armed = true
					cancel()
				}
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected operation cancellation, got %v", err)
			}
			if armed != (mode == "delayed") {
				t.Fatalf("unexpected handshake outcome: armed=%v", armed)
			}
			if mode == "cancel" && time.Since(start) > 2*time.Second {
				t.Fatal("cancellation did not interrupt the handshake promptly")
			}
			if client.http.Timeout != 3*time.Second || client.http.Jar == nil {
				t.Fatal("stream setup changed the REST client")
			}
		})
	}
}

func TestTalkbackMissingSessionCookie(t *testing.T) {
	upgrades := 0
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}
		upgrades++
		http.Error(w, "unexpected talkback request", http.StatusBadRequest)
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
	client.http.Jar.SetCookies(client.base, []*http.Cookie{{Name: "TOKEN", Path: "/", MaxAge: -1}})
	frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
	frames := make([][]byte, 53)
	for i := range frames {
		frames[i] = frame
	}
	err = client.TestTone(context.Background(), "fixture", frames, false, nil)
	if err == nil || !strings.Contains(err.Error(), "session cookie is unavailable") || upgrades != 0 || client.Authenticated() {
		t.Fatal("missing session cookie did not require explicit sign-in before dialing")
	}
}

func TestTalkbackRefusalRequiresExplicitSignIn(t *testing.T) {
	upgrades := 0
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}

		if serveTalkbackAuth(t, w, r) {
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
	err = client.TestTone(context.Background(), "fixture", frames, false, nil)
	if err == nil || strings.Contains(err.Error(), "private-response") || upgrades != 1 || client.Authenticated() {
		t.Fatal("refused session leaked its body, replayed audio, or retained authentication")
	}
}

func TestTalkbackTokenFailuresDoNotDialOrFallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stage  string
		status int
		body   string
		expire bool
	}{
		{"bootstrap refused", "bootstrap", 403, "private-response", true},
		{"token expired", "token", 401, "private-response", true},
		{"token forbidden", "token", 403, "private-response", true},
		{"bootstrap unavailable", "bootstrap", 404, "private-response", false},
		{"server failure", "token", 500, "private-response", false},
		{"redirect", "token", 307, "private-response", false},
		{"malformed", "token", 200, `{"token":`, false},
		{"empty", "token", 200, `{"token":""}`, false},
		{"missing", "token", 200, `{}`, false},
		{"null", "token", 200, `null`, false},
		{"invalid cookie", "token", 200, `{"token":"private-response;\r\nbad"}`, false},
		{"oversized", "token", 200, strings.Repeat("private-response", 1200), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-login-cookie", Path: "/"})
					return
				}
				if tc.stage == "bootstrap" || r.URL.Path == "/proxy/protect/api/auth/token" {
					w.Header().Set("Location", "/must-not-follow")
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.body)
					return
				}
				if serveTalkbackAuth(t, w, r) {
					return
				}
				t.Error("authorization failure caused an unexpected request")
				http.NotFound(w, r)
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
			err = client.TestTone(context.Background(), "fixture", frames, false, nil)
			wantRequests := 3
			if tc.stage == "bootstrap" {
				wantRequests = 2
			}
			if err == nil || strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), console.URL) ||
				len(paths) != wantRequests || client.Authenticated() == tc.expire {
				t.Fatalf("unsafe authorization result: err=%v paths=%v", err, paths)
			}
			var setup *TalkbackSetupError
			if !errors.As(err, &setup) || setup.Stage != tc.stage || setup.HTTPStatus != tc.status ||
				!strings.Contains(err.Error(), tc.stage+" request") {
				t.Fatalf("authorization failure omitted its stage/status: %v", err)
			}
		})
	}
}

func TestTalkbackTokenCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := 0
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}
		if r.URL.Path == "/proxy/protect/api/auth/token" {
			cancel()
			<-r.Context().Done()
			return
		}
		serveTalkbackAuth(t, w, r)
	}))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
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
	if !errors.Is(err, context.Canceled) || requests != 3 || time.Since(start) > time.Second {
		t.Fatalf("token cancellation did not stop setup promptly: %v", err)
	}
}

func TestTalkbackMintsFreshTokenForExplicitRetry(t *testing.T) {
	minted, upgrades := 0, 0
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "login-cookie", Path: "/"})
		case "/proxy/protect/api/auth/token":
			minted++
			fmt.Fprintf(w, `{"token":"fresh+token/%d=&"}`, minted)
		case "/proxy/protect/ws/talkback":
			upgrades++
			want := fmt.Sprintf("fresh+token/%d=&", upgrades)
			cookie, err := r.Cookie("TOKEN")
			if err != nil || cookie.Value != want || r.Header.Get("X-Token") != want || r.URL.Query().Get("token") != want {
				t.Error("talkback did not use the freshly minted token consistently")
			}
			http.Error(w, "private-response", http.StatusServiceUnavailable)
		default:
			if !serveTalkbackAuth(t, w, r) {
				t.Error("unexpected request")
			}
		}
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
	for attempt := 1; attempt <= 2; attempt++ {
		err := client.TestTone(context.Background(), "fixture", frames, false, nil)
		if err == nil || strings.Contains(err.Error(), "token/") || strings.Contains(err.Error(), "private-") ||
			minted != attempt || upgrades != attempt {
			t.Fatalf("unexpected explicit retry result: %v, minted=%d upgrades=%d", err, minted, upgrades)
		}
	}
}

func TestTalkbackToken404Compatibility(t *testing.T) {
	for _, mode := range []string{"existing", "rotated", "expired"} {
		t.Run(mode, func(t *testing.T) {
			requests, upgrades := 0, 0
			var console *httptest.Server
			console = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				switch r.URL.Path {
				case "/api/auth/login":
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "session-cookie", Path: "/"})
					http.SetCookie(w, &http.Cookie{Name: "unrelated", Value: "rest-only", Path: "/"})
				case "/proxy/protect/api/bootstrap":
					w.Header().Set("X-CSRF-Token", "fixture-csrf")
					fmt.Fprint(w, `{}`)
				case "/proxy/protect/api/auth/token":
					if r.Method != http.MethodPost || r.Header.Get("X-CSRF-Token") != "fixture-csrf" {
						t.Error("missing token preflight authorization")
					}
					if mode == "rotated" {
						http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "rotated-cookie", Path: "/"})
					} else if mode == "expired" {
						http.SetCookie(w, &http.Cookie{Name: "TOKEN", Path: "/", MaxAge: -1})
					}
					http.Error(w, "private-response", http.StatusNotFound)
				case "/proxy/protect/ws/talkback":
					upgrades++
					want := "session-cookie"
					if mode == "rotated" {
						want = "rotated-cookie"
					}
					cookie, err := r.Cookie("TOKEN")
					if err != nil || cookie.Value != want || len(r.Cookies()) != 1 ||
						r.URL.Query().Has("token") || len(r.URL.Query()) != 1 || r.URL.Query().Get("speaker") != "horn & id" ||
						len(r.Header.Values("X-Token")) != 0 || len(r.Header.Values("X-CSRF-Token")) != 0 ||
						r.Header.Get("Origin") != console.URL {
						t.Error("compatibility handshake did not use only the current session cookie and Origin")
					}
					conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.CloseNow()
					_ = conn.Close(websocket.StatusNormalClosure, "private-reason")
				default:
					t.Error("unexpected request")
				}
			}))
			defer console.Close()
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
			var progress []ToneProgress
			err = client.TestTone(ctx, "horn & id", frames, false, func(update ToneProgress) { progress = append(progress, update) })
			if err == nil || strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), "-cookie") {
				t.Fatalf("unsafe compatibility outcome: %v", err)
			}
			if mode == "expired" {
				var setup *TalkbackSetupError
				if requests != 3 || upgrades != 0 || len(progress) != 0 || client.Authenticated() ||
					!errors.As(err, &setup) || setup.Stage != "token" || setup.HTTPStatus != 404 {
					t.Fatal("expired session was used for compatibility")
				}
				return
			}
			var closed *TalkbackClosedError
			if requests != 4 || upgrades != 1 || !errors.As(err, &closed) ||
				len(progress) < 2 || progress[0].AuthMode != TalkbackAuthSession404 || progress[0].TokenStatus != 404 {
				t.Fatalf("404 compatibility was not explicit or replayed after closure: %v %+v", err, progress)
			}
		})
	}
}

type talkbackRoundTripper func(*http.Request) (*http.Response, error)

func (f talkbackRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type talkbackBodySignal struct {
	io.ReadCloser
	started chan struct{}
	once    sync.Once
}

func (b *talkbackBodySignal) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	return b.ReadCloser.Read(p)
}

func TestTalkbackCancellationAfterAuthorizationHeaders(t *testing.T) {
	for _, stage := range []string{"bootstrap", "token"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			bodyRead := make(chan struct{})
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
					return
				}
				if (stage == "bootstrap" && r.URL.Path == "/proxy/protect/api/bootstrap") ||
					(stage == "token" && r.URL.Path == "/proxy/protect/api/auth/token") {
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				if !serveTalkbackAuth(t, w, r) {
					t.Error("authorization cancellation dialed or replayed")
				}
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			transport := client.http.Transport
			client.http.Transport = talkbackRoundTripper(func(r *http.Request) (*http.Response, error) {
				response, err := transport.RoundTrip(r)
				if err == nil && ((stage == "bootstrap" && r.URL.Path == "/proxy/protect/api/bootstrap") ||
					(stage == "token" && r.URL.Path == "/proxy/protect/api/auth/token")) {
					response.Body = &talkbackBodySignal{ReadCloser: response.Body, started: bodyRead}
				}
				return response, err
			})
			if err := client.SignIn(ctx, ""); err != nil {
				t.Fatal(err)
			}
			frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
			frames := make([][]byte, 53)
			for i := range frames {
				frames[i] = frame
			}
			done := make(chan error, 1)
			go func() { done <- client.TestTone(ctx, "fixture", frames, false, nil) }()
			select {
			case <-bodyRead:
			case <-ctx.Done():
				t.Fatal("authorization body read never started")
			}
			cancel()
			select {
			case err := <-done:
				var setup *TalkbackSetupError
				if !errors.Is(err, context.Canceled) || !errors.As(err, &setup) || setup.Stage != stage || setup.HTTPStatus != 200 {
					t.Fatalf("body cancellation lost its context or stage/status: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("body cancellation did not stop setup promptly")
			}
		})
	}
}
