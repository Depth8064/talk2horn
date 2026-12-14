package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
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

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
	"github.com/coder/websocket"
	goopus "github.com/tphakala/go-opus/opus"
)

func TestToneMonitorStreamsOnlySentPackets(t *testing.T) {
	s := toneFixture(t)
	s.sessions = auth.NewManager()
	token, session, err := s.sessions.Create()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveToneMonitor(w, r, session)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	header := http.Header{"Cookie": {(&http.Cookie{Name: sessionCookie, Value: token}).String()}}
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	if err := socket.Write(ctx, websocket.MessageText, []byte(`{"device_id":"private-id"}`)); err != nil {
		t.Fatal(err)
	}
	kind, data, err := socket.Read(ctx)
	if err != nil || kind != websocket.MessageText || string(data) != `{"type":"ready"}` {
		t.Fatalf("monitor not ready: %s %v", data, err)
	}
	expected := make(chan [][]byte, 1)
	advance := make(chan struct{})
	s.webRTCTone = func(ctx context.Context, _ *protect.Client, _ string, packets [][]byte, progress func(protect.ToneProgress)) error {
		expected <- packets[:55]
		for i := 1; i <= 55; i++ {
			progress(protect.ToneProgress{Phase: "sending", FramesSent: i, Total: len(packets)})
			select {
			case <-advance:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return errors.New("simulated transport failure")
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.testTone(httptest.NewRecorder(), testToneRequest(toneForm()), auth.Session{})
	}()
	packets := <-expected
	decoder, err := goopus.NewDecoder(audio.SampleRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, audio.OpusFrameSamples)
	var late *websocket.Conn
	var peak int
	for index, packet := range packets {
		if _, err := decoder.Decode(packet, pcm); err != nil {
			t.Fatal(err)
		}
		kind, data, err = socket.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || len(data) != len(pcm)*2 {
			t.Fatalf("missing monitor audio: kind=%v length=%d data=%q error=%v", kind, len(data), data, err)
		}
		for i, sample := range pcm {
			if int16(binary.LittleEndian.Uint16(data[i*2:])) != sample {
				t.Fatal("monitor audio differs from sent packet")
			}
			value := int(sample)
			if value < 0 {
				value = -value
			}
			peak = max(peak, value)
		}
		if late != nil {
			kind, data, err = late.Read(ctx)
			if err != nil || kind != websocket.MessageBinary || len(data) != len(pcm)*2 {
				t.Fatalf("late listener received invalid audio: %v", err)
			}
			for i, sample := range pcm {
				if int16(binary.LittleEndian.Uint16(data[i*2:])) != sample {
					t.Fatal("late listener audio differs from the current sent packet")
				}
			}
		}
		if index == 44 {
			late, _, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: header})
			if err != nil {
				t.Fatal(err)
			}
			defer late.CloseNow()
			if err := late.Write(ctx, websocket.MessageText, []byte(`{"device_id":"private-id"}`)); err != nil {
				t.Fatal(err)
			}
			kind, data, err = late.Read(ctx)
			if err != nil || kind != websocket.MessageText || string(data) != `{"type":"ready"}` {
				t.Fatalf("late listener did not start at current position: %s %v", data, err)
			}
		}
		advance <- struct{}{}
	}
	if peak < 100 {
		t.Fatalf("decoded transmitted beeps were unexpectedly quiet: peak %d", peak)
	}
	kind, data, err = socket.Read(ctx)
	if err != nil || kind != websocket.MessageText || string(data) != `{"type":"end"}` {
		t.Fatalf("monitor sent unsent audio or missed end: %s %v", data, err)
	}
	<-finished
}

func TestToneMonitorSlowListenerDoesNotBlock(t *testing.T) {
	listener := &toneListener{deviceID: "horn", events: make(chan toneMonitorEvent, 1), overflow: make(chan struct{})}
	s := &server{toneListeners: map[*toneListener]struct{}{listener: {}}}
	s.mu.Lock()
	s.publishToneMonitor("horn", toneMonitorEvent{kind: "packet"})
	s.publishToneMonitor("horn", toneMonitorEvent{kind: "packet"})
	s.mu.Unlock()
	select {
	case <-listener.overflow:
	default:
		t.Fatal("slow listener was not disconnected")
	}
}

func toneFixture(t *testing.T) *server {
	t.Helper()
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture", Path: "/"})
	}))
	t.Cleanup(console.Close)
	settings := config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true}
	client, err := protect.NewClient(settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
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
	adopted := true
	return &server{
		store: store, pages: pages, client: client, signedIn: true, discovered: true,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), discoverySlots: make(chan struct{}, 1),
		devices:        []protect.Device{{ID: "private-id", Name: "Test horn", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &adopted}},
		encodeOpusTone: audio.OpusTone,
	}
}

func toneForm() url.Values {
	return url.Values{"connection_generation": {"0"}, "device_id": {"private-id"},
		"confirm_audio": {"yes"}, "confirm_opus": {"yes"}, "tone_level": {"1"}, "tone_duration": {"1"}}
}

func testToneRequest(form url.Values) *http.Request {
	r := httptest.NewRequest("POST", "/protect/test-tone", nil)
	r.PostForm = form
	r.Header.Set("HX-Request", "true")
	return r
}

func TestToneCardShowsOneCleanAdjustableTest(t *testing.T) {
	s := toneFixture(t)
	response := httptest.NewRecorder()
	s.render(response, httptest.NewRequest("GET", "/", nil), s.data(auth.Session{}), http.StatusOK)
	body := response.Body.String()
	if response.Code != http.StatusOK ||
		strings.Contains(strings.ToLower(body), "matrix") ||
		strings.Contains(body, "/protect/matrix-report") ||
		strings.Count(body, `action="/protect/test-tone"`) != 1 ||
		!strings.Contains(body, `name="tone_level" min="0" max="100"`) ||
		!strings.Contains(body, `name="tone_duration" min="1" max="30"`) {
		t.Fatalf("single-tone card did not render the simplified controls: %s", body)
	}
}

func TestSingleToneWebRTCGuardsAndOptions(t *testing.T) {
	s := toneFixture(t)
	notAdopted, adopted := false, true
	s.devices = append(s.devices,
		protect.Device{ID: "unknown", Type: "AI Horn Speaker", Resource: "speakers"},
		protect.Device{ID: "unadopted", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &notAdopted},
		protect.Device{ID: "camera", Type: "AI Horn Speaker", Resource: "cameras", IsAdopted: &adopted},
	)
	var encodes, sends atomic.Int32
	s.encodeOpusTone = func(ctx context.Context, options audio.ToneOptions) ([][]byte, error) {
		encodes.Add(1)
		if options != (audio.ToneOptions{LevelPercent: 23, DurationSeconds: 30}) {
			t.Errorf("incorrect single-tone encoding: %+v", options)
		}
		packets, err := audio.OpusTone(ctx, audio.ToneOptions{LevelPercent: 23, DurationSeconds: 1})
		if err != nil {
			return nil, err
		}
		longTone := make([][]byte, 1560)
		for i := range longTone {
			longTone[i] = packets[i%len(packets)]
		}
		return longTone, nil
	}
	s.webRTCTone = func(ctx context.Context, _ *protect.Client, id string, packets [][]byte, progress func(protect.ToneProgress)) error {
		sends.Add(1)
		if id != "private-id" || len(packets) != 1560 {
			t.Errorf("unexpected single-tone transport input: %q, %d packets", id, len(packets))
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 40*time.Second {
			t.Error("30-second tone does not have enough time to transmit")
		}
		status := httptest.NewRecorder()
		s.toneStatus(status, httptest.NewRequest("GET", "/protect/tone-status", nil), auth.Session{})
		if !strings.Contains(status.Body.String(), `"codec":"opus"`) {
			t.Errorf("active single-tone status lacks Opus codec: %s", status.Body.String())
		}
		progress(protect.ToneProgress{Phase: "connecting", Stage: "webrtc_talkback", HTTPStatus: 500, Total: len(packets)})
		progress(protect.ToneProgress{Phase: "sending", FramesSent: len(packets), Total: len(packets)})
		return nil
	}
	for _, invalid := range []func(url.Values){
		func(f url.Values) { f.Del("confirm_audio") },
		func(f url.Values) { f.Del("confirm_opus") },
		func(f url.Values) { f.Set("connection_generation", "old") },
		func(f url.Values) { f.Set("device_id", "forged") },
		func(f url.Values) { f.Set("device_id", "unknown") },
		func(f url.Values) { f.Set("device_id", "unadopted") },
		func(f url.Values) { f.Set("device_id", "camera") },
		func(f url.Values) { f.Set("tone_duration", "0") },
		func(f url.Values) { f.Set("tone_duration", "31") },
		func(f url.Values) { f.Set("tone_level", "-1") },
		func(f url.Values) { f.Set("tone_level", "101") },
		func(f url.Values) { f.Set("tone_level", "1.5") },
		func(f url.Values) { f.Set("startup_buffer", "yes") },
	} {
		form := toneForm()
		invalid(form)
		response := httptest.NewRecorder()
		s.testTone(response, testToneRequest(form), auth.Session{})
		if response.Code != http.StatusUnprocessableEntity || encodes.Load() != 0 || sends.Load() != 0 {
			t.Fatalf("invalid request reached encoder or transport: %v", form)
		}
	}
	form := toneForm()
	form.Set("tone_level", "23")
	form.Set("tone_duration", "30")
	response := httptest.NewRecorder()
	s.testTone(response, testToneRequest(form), auth.Session{})
	body := response.Body.String()
	if response.Code != http.StatusOK || encodes.Load() != 1 || sends.Load() != 1 ||
		!strings.Contains(body, "WebRTC talkback returned HTTP 500") ||
		!strings.Contains(body, "transmission does not prove audible playback") ||
		!strings.Contains(body, `name="tone_duration" min="1" max="30" step="1" value="30"`) ||
		!strings.Contains(body, `name="tone_level" min="0" max="100" step="1" value="23"`) {
		t.Fatalf("unexpected single-tone result: status %d, body %s", response.Code, body)
	}
}

func TestSingleToneWebRTCCleanupDiagnostics(t *testing.T) {
	s := toneFixture(t)
	var logs bytes.Buffer
	s.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	s.webRTCTone = func(_ context.Context, _ *protect.Client, _ string, packets [][]byte, progress func(protect.ToneProgress)) error {
		progress(protect.ToneProgress{Phase: "connecting", Stage: "webrtc_talkback_track_assigned", Total: len(packets)})
		progress(protect.ToneProgress{Phase: "connecting", Stage: "webrtc_talkback_track_unassigned", Total: len(packets)})
		progress(protect.ToneProgress{Phase: "sending", FramesSent: 7, Total: len(packets)})
		progress(protect.ToneProgress{Phase: "stopping", Stage: "webrtc_cleanup_failed", FramesSent: 7, Total: len(packets)})
		return errors.New("WebRTC audio peer connection is closed")
	}
	response := httptest.NewRecorder()
	s.testTone(response, testToneRequest(toneForm()), auth.Session{})
	if response.Code != http.StatusBadGateway ||
		!strings.Contains(logs.String(), `"msg":"horn WebRTC talkback track assigned"`) ||
		!strings.Contains(logs.String(), `"msg":"horn WebRTC talkback track not assigned before deadline"`) ||
		!strings.Contains(logs.String(), `"msg":"horn WebRTC stream cleanup failed"`) ||
		!strings.Contains(logs.String(), `"packets_sent":7`) ||
		strings.Contains(logs.String(), "private-id") {
		t.Fatalf("unexpected WebRTC diagnostics: status %d, logs %s", response.Code, logs.String())
	}
}

func TestSingleToneStopDuringEncoding(t *testing.T) {
	s := toneFixture(t)
	entered := make(chan struct{})
	s.encodeOpusTone = func(ctx context.Context, _ audio.ToneOptions) ([][]byte, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.webRTCTone = func(context.Context, *protect.Client, string, [][]byte, func(protect.ToneProgress)) error {
		t.Error("transport opened after encoding was stopped")
		return nil
	}
	form := toneForm()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		s.testTone(response, testToneRequest(form), auth.Session{})
		done <- response
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("encoding did not start")
	}
	response := httptest.NewRecorder()
	s.stopTone(response, testToneRequest(form), auth.Session{})
	if response.Code != http.StatusOK {
		t.Fatal("stop failed during encoding")
	}
	select {
	case result := <-done:
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "Audio test stopped") ||
			s.tone != nil || len(s.discoverySlots) != 0 {
			t.Fatal("stopped encoding did not release its reservation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel encoding")
	}
}

func TestSingleToneStopDuringWebRTCSetup(t *testing.T) {
	s := toneFixture(t)
	entered := make(chan struct{})
	s.webRTCTone = func(ctx context.Context, _ *protect.Client, _ string, _ [][]byte, _ func(protect.ToneProgress)) error {
		close(entered)
		<-ctx.Done()
		return errors.New("sanitized setup canceled")
	}
	form := toneForm()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		s.testTone(response, testToneRequest(form), auth.Session{})
		done <- response
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("WebRTC setup did not start")
	}
	response := httptest.NewRecorder()
	s.testTone(response, testToneRequest(form), auth.Session{})
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatal("concurrent test was not rejected")
	}
	response = httptest.NewRecorder()
	s.stopTone(response, testToneRequest(form), auth.Session{})
	if response.Code != http.StatusOK {
		t.Fatal("stop failed")
	}
	select {
	case result := <-done:
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "Audio test stopped") {
			t.Fatal("canceled WebRTC setup was not reported as stopped")
		}
		if s.tone != nil || len(s.discoverySlots) != 0 {
			t.Fatal("stopped test did not release its reservation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel WebRTC setup")
	}
}
