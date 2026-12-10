package web

import (
	"bytes"
	"context"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
)

func TestAudioDescriptor(t *testing.T) {
	var reads atomic.Int32
	var upstreamStatus atomic.Int32
	var block atomic.Bool
	entered, release := make(chan struct{}, 1), make(chan struct{})
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-session-token", Path: "/"})
		case "/proxy/protect/api/talkback/speaker/horn":
			reads.Add(1)
			if r.Method != http.MethodGet {
				t.Error("diagnostic changed device settings")
			}
			if block.Load() {
				entered <- struct{}{}
				<-release
			}
			if status := int(upstreamStatus.Load()); status != 0 {
				w.WriteHeader(status)
				io.WriteString(w, "private-response-must-not-escape")
			} else {
				io.WriteString(w, `{"typeFmt":"aac","typeIn":"serverudp","samplingRate":32000,"channels":1,"bindPort":7004,"token":"private-token","host":"private-address"}`)
			}
		default:
			t.Error("diagnostic opened a stream, minted a token or contacted an unexpected endpoint")
			w.WriteHeader(500)
		}
	}))
	defer console.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	settings := config.Protect{Host: console.URL, Username: "fixture", Password: "private-password", InsecureTLS: true}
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
	var logs bytes.Buffer
	yes, no := true, false
	s := &server{
		store: store, pages: pages, client: client, signedIn: true, discovered: true,
		logger: slog.New(slog.NewTextHandler(&logs, nil)), discoverySlots: make(chan struct{}, 1),
		devices: []protect.Device{
			{ID: "horn", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &yes},
			{ID: "unadopted", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &no},
			{ID: "camera", Type: "AI Horn Speaker", Resource: "cameras", IsAdopted: &yes},
		},
	}
	request := func(form url.Values, enhanced bool) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/protect/audio-descriptor", nil)
		r.PostForm = form
		if enhanced {
			r.Header.Set("HX-Request", "true")
		}
		return r
	}
	for _, form := range []url.Values{
		{"connection_generation": {"old"}, "device_id": {"horn"}},
		{"connection_generation": {"0"}, "device_id": {"unadopted"}},
		{"connection_generation": {"0"}, "device_id": {"camera"}},
		{"connection_generation": {"0"}, "device_id": {"forged"}},
	} {
		response := httptest.NewRecorder()
		s.audioDescriptor(response, request(form, true), auth.Session{})
		if response.Code != 422 || reads.Load() != 0 {
			t.Fatal("invalid diagnostic selection contacted Protect")
		}
	}
	form := url.Values{"connection_generation": {"0"}, "device_id": {"horn"}}
	for _, enhanced := range []bool{false, true} {
		response := httptest.NewRecorder()
		s.audioDescriptor(response, request(form, enhanced), auth.Session{})
		body := response.Body.String()
		if response.Code != 200 || !strings.Contains(body, "Talkback descriptor HTTP status: 200.") ||
			!strings.Contains(body, "<dd>32000</dd>") || !strings.Contains(body, "<dd>7004</dd>") ||
			!strings.Contains(body, "Not reported") || !strings.Contains(body, "single-tone test uses 24 kHz Opus over WebRTC") ||
			strings.Count(body, `action="/protect/audio-descriptor"`) != 1 || s.tone != nil || s.toneAttempts != 0 {
			t.Fatalf("read-only diagnostic did not render the actual format: %s", body)
		}
		for _, private := range []string{"private-", "typeFmt", "bitsPerSample"} {
			if strings.Contains(body, private) {
				t.Fatal("diagnostic included raw response data")
			}
		}
	}
	upstreamStatus.Store(404)
	response := httptest.NewRecorder()
	s.audioDescriptor(response, request(form, true), auth.Session{})
	if response.Code != 502 || !strings.Contains(response.Body.String(), "Talkback descriptor HTTP status: 404.") ||
		!strings.Contains(response.Body.String(), "no format is assumed") ||
		strings.Contains(response.Body.String(), "<dd>32000</dd>") || strings.Contains(response.Body.String(), "private-") {
		t.Fatal("404 diagnostic hid failure or retained a successful descriptor")
	}
	upstreamStatus.Store(401)
	response = httptest.NewRecorder()
	s.audioDescriptor(response, request(form, true), auth.Session{})
	if response.Code != 502 || s.signedIn || !strings.Contains(response.Body.String(), "HTTP status: 401.") {
		t.Fatal("refused diagnostic did not require sign-in")
	}
	if err := client.SignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	s.signedIn = true
	upstreamStatus.Store(0)
	block.Store(true)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result := httptest.NewRecorder()
		s.audioDescriptor(result, request(form, true), auth.Session{})
		done <- result
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not contact Protect")
	}
	before := reads.Load()
	response = httptest.NewRecorder()
	s.audioDescriptor(response, request(form, true), auth.Session{})
	if response.Code != 422 || reads.Load() != before {
		t.Fatal("overlapping diagnostics were queued")
	}
	audioForm := url.Values{"tone_level": {"1"}, "tone_duration": {"1"}, "connection_generation": {"0"}, "device_id": {"horn"}, "confirm_audio": {"yes"}, "confirm_opus": {"yes"}}
	response = httptest.NewRecorder()
	s.testTone(response, request(audioForm, true), auth.Session{})
	if response.Code != 422 || s.tone != nil || s.toneAttempts != 0 {
		t.Fatal("audio started during a diagnostic")
	}
	s.mu.Lock()
	s.connectionGeneration++
	s.client = nil
	s.signedIn = false
	s.mu.Unlock()
	unblock()
	select {
	case result := <-done:
		if result.Code != 422 || s.signedIn || strings.Contains(result.Body.String(), "data-audio-descriptor") ||
			!strings.Contains(result.Body.String(), "connection settings changed") {
			t.Fatal("replaced client's diagnostic or sign-in state was published")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not release its operation")
	}
	for _, private := range []string{"private-", console.URL, "/speaker/horn"} {
		if strings.Contains(logs.String(), private) {
			t.Fatal("diagnostic logs leaked private data")
		}
	}
	if !strings.Contains(logs.String(), "http_status=404") || !strings.Contains(logs.String(), "http_status=401") {
		t.Fatal("diagnostic log omitted upstream status")
	}
}

func TestAudioDescriptorRouteGuards(t *testing.T) {
	b := newBrowser(t)
	if response := b.request(http.MethodPost, "/protect/audio-descriptor", nil, nil); response.Header().Get("Location") != "/login" {
		t.Fatal("diagnostic was not application-authenticated")
	}
	b.unlock()
	if response := b.request(http.MethodPost, "/protect/audio-descriptor", url.Values{"device_id": {"horn"}}, nil); response.Code != 403 {
		t.Fatal("diagnostic bypassed CSRF")
	}
	token := csrf(t, b.request(http.MethodGet, "/", nil, nil))
	response := b.request(http.MethodPost, "/protect/audio-descriptor", url.Values{
		"csrf": {token}, "connection_generation": {"0"}, "device_id": {"horn"},
	}, nil)
	if response.Code != 422 || !strings.Contains(response.Body.String(), "sign in and select an adopted AI Horn") {
		t.Fatal("diagnostic started without discovered signed-in inventory")
	}
	if response := b.request(http.MethodGet, "/protect/audio-descriptor", nil, nil); response.Code != 405 {
		t.Fatal("GET started a diagnostic")
	}
}
