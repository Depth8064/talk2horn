package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/protect"
)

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

func TestSingleToneWebRTCGuardsAndOptions(t *testing.T) {
	s, _, _, _, _ := matrixFixture(t, 0)
	notAdopted, adopted := false, true
	s.devices = append(s.devices,
		protect.Device{ID: "unknown", Type: "AI Horn Speaker", Resource: "speakers"},
		protect.Device{ID: "unadopted", Type: "AI Horn Speaker", Resource: "speakers", IsAdopted: &notAdopted},
		protect.Device{ID: "camera", Type: "AI Horn Speaker", Resource: "cameras", IsAdopted: &adopted},
	)
	var encodes, sends atomic.Int32
	s.encodeMatrixOpus = func(ctx context.Context, options audio.ToneOptions, bitrate int) ([][]byte, error) {
		encodes.Add(1)
		if options != (audio.ToneOptions{LevelPercent: 23, DurationSeconds: 30}) || bitrate != 48000 {
			t.Errorf("incorrect single-tone encoding: %+v, %d", options, bitrate)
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

func TestSingleToneStopDuringEncoding(t *testing.T) {
	s, _, _, _, _ := matrixFixture(t, 0)
	entered := make(chan struct{})
	s.encodeMatrixOpus = func(ctx context.Context, _ audio.ToneOptions, _ int) ([][]byte, error) {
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
	s, _, _, _, _ := matrixFixture(t, 0)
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
