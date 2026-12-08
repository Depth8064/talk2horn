package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
	"github.com/coder/websocket"
)

func TestToneGuardsAndStop(t *testing.T) {
	frameReceived := make(chan struct{}, 1)
	var closeEarly atomic.Bool
	var closeAfter atomic.Int32
	var bootstrapStatus, tokenStatus, upgrades atomic.Int32
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
			return
		}
		if r.URL.Path == "/proxy/protect/api/bootstrap" {
			if status := bootstrapStatus.Load(); status != 0 {
				http.Error(w, "private-bootstrap-body", int(status))
				return
			}
			w.Header().Set("X-CSRF-Token", "fixture-csrf")
			io.WriteString(w, `{}`)
			return
		}
		if r.URL.Path == "/proxy/protect/api/auth/token" {
			if r.Method != http.MethodPost || r.Header.Get("X-CSRF-Token") != "fixture-csrf" {
				t.Error("missing audio-token authorization")
			}
			if status := tokenStatus.Load(); status != 0 {
				http.Error(w, "private-token-body", int(status))
				return
			}
			io.WriteString(w, `{"token":"fixture-audio-token"}`)
			return
		}
		if r.URL.Path != "/proxy/protect/ws/talkback" {
			t.Error("unexpected audio endpoint")
			http.NotFound(w, r)
			return
		}
		upgrades.Add(1)
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if closeEarly.Load() {
			if err := conn.Close(websocket.StatusCode(4403), "private-reason-must-not-escape"); err != nil {
				t.Error(err)
			}
			return
		}
		var received int32
		for {
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
			received++
			if limit := closeAfter.Load(); limit > 0 && received >= limit {
				if err := conn.Close(websocket.StatusCode(1000), "private-reason-must-not-escape"); err != nil {
					t.Error(err)
				}
				return
			}
			select {
			case frameReceived <- struct{}{}:
			default:
			}
		}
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
	entered := make(chan audio.ToneOptions, 1)
	var encodes atomic.Int32
	var logs bytes.Buffer
	s := &server{
		store: store, pages: pages, client: client, signedIn: true, discovered: true,
		logger: slog.New(slog.NewTextHandler(&logs, nil)), discoverySlots: make(chan struct{}, 1),
		devices: []protect.Device{
			{ID: "horn", Name: "Test horn", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &yes},
			{ID: "other", Name: "Other horn", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &yes},
			{ID: "unadopted", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &no},
			{ID: "unknown", Type: "AI Horn Speaker", Resource: "speakers"},
			{ID: "camera", Type: "UVC G6 180", Resource: "cameras", IsAdopted: &yes, HasSpeaker: &yes},
		},
		encodeTone: func(ctx context.Context, options audio.ToneOptions) ([][]byte, error) {
			encodes.Add(1)
			entered <- options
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
		{"connection_generation": {"0"}, "device_id": {"horn"}, "confirm_audio": {"yes"}, "startup_buffer": {"invalid"}},
	} {
		form.Set("tone_level", "1")
		form.Set("tone_duration", "1")
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		if response.Code != http.StatusUnprocessableEntity || encodes.Load() != 0 {
			t.Fatal("invalid selection or unconfirmed/stale request started audio")
		}
		if strings.Count(response.Body.String(), `action="/protect/test-tone"`) != 2 ||
			!strings.Contains(response.Body.String(), `value="yes" required`) {
			t.Fatal("tone controls were offered for ineligible devices or without confirmation")
		}
	}
	for _, settings := range [][2]string{{"-1", "1"}, {"101", "1"}, {"1", "0"}, {"1", "31"}, {"1.5", "1"}, {"1", ""}} {
		form := url.Values{"connection_generation": {"0"}, "device_id": {"horn"}, "confirm_audio": {"yes"}, "tone_level": {settings[0]}, "tone_duration": {settings[1]}}
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		if response.Code != http.StatusUnprocessableEntity || encodes.Load() != 0 {
			t.Fatalf("invalid tone settings accepted: %v", settings)
		}
	}
	form := url.Values{"connection_generation": {"0"}, "device_id": {"horn"}, "confirm_audio": {"yes"}, "tone_level": {"100"}, "tone_duration": {"30"}}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		done <- response
	}()
	if options := <-entered; options != (audio.ToneOptions{LevelPercent: 100, DurationSeconds: 30}) {
		t.Fatalf("selected settings not passed to encoder: %+v", options)
	}
	status := httptest.NewRecorder()
	s.toneStatus(status, httptest.NewRequest("GET", "/protect/tone-status", nil), auth.Session{})
	var progress struct {
		Phase    string `json:"phase"`
		DeviceID string `json:"device_id"`
		Duration int    `json:"duration"`
		Level    int    `json:"level"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &progress); err != nil ||
		progress.Phase != "preparing" || progress.DeviceID != "horn" || progress.Duration != 30 || progress.Level != 100 {
		t.Fatalf("unexpected active status: %+v, %v", progress, err)
	}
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
		if !strings.Contains(result.Body.String(), "Test stopped; buffered sound may continue briefly.") {
			t.Fatal("stopped state was not shown on the horn")
		}
		if !strings.Contains(result.Body.String(), `name="tone_level" min="0" max="100" step="1" value="100"`) ||
			!strings.Contains(result.Body.String(), `name="tone_duration" min="1" max="30" step="1" value="30"`) ||
			!strings.Contains(result.Body.String(), `name="tone_level" min="0" max="100" step="1" value="1"`) ||
			!strings.Contains(result.Body.String(), `name="tone_duration" min="1" max="30" step="1" value="1"`) {
			t.Fatal("selected settings were not retained or another horn lost its quiet defaults")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel encoding promptly")
	}
	status = httptest.NewRecorder()
	s.toneStatus(status, httptest.NewRequest("GET", "/protect/tone-status", nil), auth.Session{})
	if err := json.Unmarshal(status.Body.Bytes(), &progress); err != nil || progress.Phase != "idle" || strings.Contains(status.Body.String(), "horn") {
		t.Fatalf("status did not clear on stop: %s (%v)", status.Body.String(), err)
	}

	s.encodeTone = func(_ context.Context, _ audio.ToneOptions) ([][]byte, error) {
		frame := []byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}
		frames := make([][]byte, 53)
		for i := range frames {
			frames[i] = frame
		}
		return frames, nil
	}
	tokenStatus.Store(http.StatusNotFound)
	form.Set("startup_buffer", "yes")
	go func() {
		response := httptest.NewRecorder()
		s.testTone(response, request(form), auth.Session{})
		done <- response
	}()
	select {
	case <-frameReceived:
	case <-time.After(3 * time.Second):
		t.Fatal("audio frame was not sent")
	}
	deadline := time.Now().Add(time.Second)
	for {
		status = httptest.NewRecorder()
		s.toneStatus(status, httptest.NewRequest("GET", "/protect/tone-status", nil), auth.Session{})
		var sending struct {
			Phase       string `json:"phase"`
			FramesSent  int    `json:"frames_sent"`
			TotalFrames int    `json:"total_frames"`
			Notice      string `json:"notice"`
		}
		if err := json.Unmarshal(status.Body.Bytes(), &sending); err != nil {
			t.Fatal(err)
		}
		if sending.Phase == "sending" && sending.FramesSent > 0 && sending.TotalFrames == 53 {
			if sending.Notice != toneCompatibilityNotice {
				t.Fatal("compatibility was not visible during the test")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sent frames not reflected in status: %s", status.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	response = httptest.NewRecorder()
	s.stopTone(response, request(form), auth.Session{})
	if response.Code != http.StatusOK {
		t.Fatal("stop request failed during transmission")
	}
	if !strings.Contains(response.Body.String(), toneCompatibilityNotice) {
		t.Fatal("Stop response omitted compatibility notice")
	}
	select {
	case result := <-done:
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "Audio test stopped") {
			t.Fatal("stream did not stop cleanly")
		}
		if !strings.Contains(result.Body.String(), toneCompatibilityNotice) {
			t.Fatal("stopped result omitted compatibility notice")
		}
		if !strings.Contains(result.Body.String(), startupBufferNotice) ||
			!strings.Contains(result.Body.String(), `name="startup_buffer" value="yes" checked`) ||
			!strings.Contains(logs.String(), "startup_buffer_frames=10") {
			t.Fatal("startup buffer selection was not retained or identified")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not stop promptly")
	}

	tokenStatus.Store(0)
	form.Del("startup_buffer")
	closeEarly.Store(true)
	response = httptest.NewRecorder()
	s.testTone(response, request(form), auth.Session{})
	if response.Code != http.StatusBadGateway ||
		!strings.Contains(response.Body.String(), "WebSocket code 4403") ||
		!regexp.MustCompile(`Audio frames sent: [0-9]+\.`).MatchString(response.Body.String()) ||
		strings.Contains(response.Body.String(), "private-reason-must-not-escape") {
		t.Fatal("unexpected close did not surface a safe code and frame count")
	}

	closeEarly.Store(false)
	closeAfter.Store(2)
	response = httptest.NewRecorder()
	s.testTone(response, request(form), auth.Session{})
	match := regexp.MustCompile(`Audio frames sent: ([0-9]+)\.`).FindStringSubmatch(response.Body.String())
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "WebSocket code 1000") ||
		len(match) != 2 || strings.Contains(response.Body.String(), "private-reason-must-not-escape") {
		t.Fatal("mid-stream closure did not surface a safe diagnostic")
	}
	count, err := strconv.Atoi(match[1])
	if err != nil || count < 2 {
		t.Fatalf("mid-stream closure reported incorrect sent frame count: %s", match[1])
	}
	bootstrapStatus.Store(http.StatusNotFound)
	before := upgrades.Load()
	response = httptest.NewRecorder()
	s.testTone(response, request(form), auth.Session{})
	if response.Code != http.StatusBadGateway || upgrades.Load() != before ||
		!strings.Contains(response.Body.String(), "bootstrap request returned HTTP 404") ||
		!strings.Contains(response.Body.String(), "Attempt: 5.") {
		t.Fatal("bootstrap failure did not identify its stage and attempt without dialing")
	}
	for _, want := range []string{"attempt=1", "attempt=5", `phase=preparing`, "auth_mode=session_cookie_404",
		"token_http_status=404", fmt.Sprintf("frames_sent=%d", count), "close_status=1000", "stage=bootstrap", "http_status=404", "elapsed_ms="} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("attempt log missing %s: %s", want, logs.String())
		}
	}
	for _, private := range []string{"private-", "fixture", console.URL, "horn &", "token="} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("attempt log leaked %s", private)
		}
	}
}
