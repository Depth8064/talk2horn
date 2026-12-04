package web

import (
	"context"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
)

func TestToneGuardsAndStop(t *testing.T) {
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/login" {
			t.Error("rejected/canceled test contacted an audio endpoint")
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
	}))
	defer console.Close()
	settings := config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true}
	client, err := protect.NewClient(settings)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProtect(settings); err != nil {
		t.Fatal(err)
	}
	pages, err := template.ParseFS(content, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	entered := make(chan struct{}, 1)
	var encodes atomic.Int32
	s := &server{
		store: store, pages: pages, client: client, signedIn: true, discovered: true,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), discoverySlots: make(chan struct{}, 1),
		devices: []protect.Device{
			{ID: "horn", Name: "Test horn", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &yes},
			{ID: "unadopted", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &no},
			{ID: "unknown", Type: "AI Horn Speaker", Resource: "speakers"},
			{ID: "camera", Type: "UVC G6 180", Resource: "cameras", IsAdopted: &yes, HasSpeaker: &yes},
		},
		encodeTone: func(ctx context.Context) ([][]byte, error) {
			encodes.Add(1)
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	request := func(form url.Values) *http.Request {
		r := httptest.NewRequest("POST", "http://example.test/protect/test-tone", nil)
		r.PostForm = form
		r.Header.Set("HX-Request", "true")
		return r
	}
	for _, form := range []url.Values{
		{"connection_generation": {"old"}, "device_id": {"horn"}, "confirm_audio": {"yes"}},
		{"connection_generation": {"0"}, "device_id": {"horn"}},
		{"connection_generation": {"0"}, "device_id": {"unknown"}, "confirm_audio": {"yes"}},
		{"connection_generation": {"0"}, "device_id": {"unadopted"}, "confirm_audio": {"yes"}},
		{"connection_generation": {"0"}, "device_id": {"camera"}, "confirm_audio": {"yes"}},
		{"connection_generation": {"0"}, "device_id": {"forged"}, "confirm_audio": {"yes"}},
	} {
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		if response.Code != http.StatusUnprocessableEntity || encodes.Load() != 0 {
			t.Fatal("invalid selection or unconfirmed/stale request started audio")
		}
		if strings.Count(response.Body.String(), `action="/protect/test-tone"`) != 1 ||
			!strings.Contains(response.Body.String(), `value="yes" required`) {
			t.Fatal("tone controls were offered for ineligible devices or without confirmation")
		}
	}
	form := url.Values{"connection_generation": {"0"}, "device_id": {"horn"}, "confirm_audio": {"yes"}}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		done <- response
	}()
	<-entered
	response := httptest.NewRecorder()
	s.testTone(response, request(form), auth.Session{})
	if response.Code != http.StatusUnprocessableEntity || encodes.Load() != 1 {
		t.Fatal("overlapping test was not rejected")
	}
	response = httptest.NewRecorder()
	s.saveProtect(response, request(url.Values{
		"host": {console.URL}, "username": {"fixture"}, "password": {"fixture"}, "insecure_tls": {"on"},
	}), auth.Session{})
	if response.Code != http.StatusUnprocessableEntity || s.connectionGeneration != 0 {
		t.Fatal("connection settings changed during an active audio test")
	}
	response = httptest.NewRecorder()
	s.stopTone(response, request(url.Values{"connection_generation": {"old"}, "device_id": {"horn"}}), auth.Session{})
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatal("stale stop was accepted")
	}
	select {
	case <-done:
		t.Fatal("stale stop canceled the test")
	default:
	}
	response = httptest.NewRecorder()
	s.stopTone(response, request(form), auth.Session{})
	if response.Code != http.StatusOK {
		t.Fatal("stop request failed")
	}
	select {
	case result := <-done:
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "Audio test stopped") ||
			s.tone != nil || len(s.discoverySlots) != 0 {
			t.Fatal("stop failed to cancel encoding or release the operation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel encoding promptly")
	}
}
