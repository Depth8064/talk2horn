package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func matrixFixture(t *testing.T, failToken int32) (*server, *atomic.Int32, *atomic.Int32, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	tokens, upgrades, opusRequests, packets, encodings := new(atomic.Int32), new(atomic.Int32), new(atomic.Int32), new(atomic.Int32), new(atomic.Int32)
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	go func() {
		buffer := make([]byte, 2048)
		for {
			if _, _, err := udp.ReadFromUDP(buffer); err != nil {
				return
			}
			packets.Add(1)
		}
	}()
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-cookie", Path: "/"})
		case "/api/ws/webrtc/local":
			if encodings.Load() != 5 {
				t.Error("WebRTC opened before all codecs and bitrates were encoded")
			}
			if failToken == -1 {
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				if _, _, err := conn.Read(r.Context()); err != nil {
					t.Error(err)
					return
				}
				if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"event":"icecandidate","candidate":"candidate:private"}`)); err != nil {
					t.Error(err)
					return
				}
				if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"event":"error","message":"private-webrtc-error"}`)); err != nil {
					t.Error(err)
				}
				return
			}
			http.Error(w, "private-webrtc-body", http.StatusBadGateway)
		case "/proxy/protect/api/talkback/speaker/private-id":
			io.WriteString(w, `{"typeFmt":"aac","samplingRate":24000,"channels":1,"extra":"private-body"}`)
		case "/proxy/protect/api/bootstrap":
			w.Header().Set("X-CSRF-Token", "private-csrf")
			io.WriteString(w, `{}`)
		case "/proxy/protect/api/auth/token":
			count := tokens.Add(1)
			if count == failToken {
				http.Error(w, "private-token-body", http.StatusUnauthorized)
			} else {
				http.NotFound(w, r)
			}
		case "/proxy/protect/api/tcp/talkback":
			opusRequests.Add(1)
			if upgrades.Load() != 2 {
				t.Error("Opus negotiation started before both AAC cases")
			}
			if r.Method != http.MethodGet || r.URL.Query().Get("camera") != "private-id" ||
				r.URL.Query().Get("source") != "ucore" {
				t.Errorf("unexpected Opus negotiation request: %s %s", r.Method, r.URL.String())
			}
			fmt.Fprintf(w, `{"audioRemoteTrackUrl":"rtp://127.0.0.1:%d"}`, udp.LocalAddr().(*net.UDPAddr).Port)
		case "/proxy/protect/ws/talkback":
			if encodings.Load() != 5 {
				t.Error("stream opened before all codecs and bitrates were encoded")
			}
			count := upgrades.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.CloseNow()
			// The even cases exercise closure during the initial-wait experiment.
			if count%2 != 0 {
				frames := 1
				if count%4 == 3 {
					frames = 10
				}
				for range frames {
					if _, _, err := conn.Read(r.Context()); err != nil {
						return
					}
				}
			}
			conn.Close(websocket.StatusNormalClosure, "private-close-reason")
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(console.Close)
	settings := config.Protect{Host: console.URL, Username: "private-user", Password: "private-password", InsecureTLS: true}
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
	yes := true
	return &server{store: store, pages: pages, client: client, discovered: true, signedIn: true,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), discoverySlots: make(chan struct{}, 1),
		devices: []protect.Device{{ID: "private-id", Name: "private-name", Host: "127.0.0.1", MAC: "private-mac",
			Resource: "speakers", Type: "AI Horn Speaker", IsAdopted: &yes, FirmwareVersion: "1.3.11"}},
		encodeMatrixTone: func(ctx context.Context, options audio.ToneOptions, bitrate int) ([][]byte, error) {
			if options != (audio.ToneOptions{LevelPercent: 1, DurationSeconds: 1}) || (bitrate != 64000 && bitrate != 48000) {
				t.Errorf("unexpected encoding options: %+v %d", options, bitrate)
			}
			encodings.Add(1)
			return audio.Frames(bytes.Repeat([]byte{0xff, 0xf1, 0x58, 0x40, 0x01, 0x1f, 0xfc, 0}, 53))
		},
		encodeMatrixOpus: func(ctx context.Context, options audio.ToneOptions, bitrate int) ([][]byte, error) {
			encodings.Add(1)
			return audio.OpusToneAtBitrate(ctx, options, bitrate)
		},
		webRTCTone: func(ctx context.Context, client *protect.Client, id string, frames [][]byte, progress func(protect.ToneProgress)) error {
			return client.TestWebRTCTone(ctx, id, frames, progress)
		},
	}, tokens, upgrades, opusRequests, packets
}

func matrixRequest(form url.Values) *http.Request {
	r := httptest.NewRequest("POST", "http://example.test/protect/test-matrix", nil)
	r.PostForm = form
	r.Header.Set("HX-Request", "true")
	return r
}

func matrixForm() url.Values {
	return url.Values{"connection_generation": {"0"}, "device_id": {"private-id"}, "confirm_audio": {"yes"},
		"confirm_opus": {"yes"}, "tone_level": {"1"}}
}

func TestMatrixChannelDiagnosticsReport(t *testing.T) {
	result := matrixCase{WebRTCChannels: &protect.WebRTCChannelDiagnostics{
		Failure: "invalid_frame", Channel: "api", MessageFormat: "raw_json",
		StreamIDReceived: true, OfferReceived: true, AnswerQueued: false, TalkbackRequested: false,
	}}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	want := `{"failure":"invalid_frame","channel":"api","message_format":"raw_json","stream_id_received":true,"offer_received":true,"answer_queued":false,"talkback_requested":false}`
	if string(decoded["webrtc_channels"]) != want {
		t.Fatalf("unexpected channel diagnostics: %s", decoded["webrtc_channels"])
	}
}

func TestMatrixReportAndAuthenticationBoundary(t *testing.T) {
	for _, failToken := range []int32{-1, 0, 2} {
		t.Run(strconv.Itoa(int(failToken)), func(t *testing.T) {
			s, tokens, upgrades, opusRequests, packets := matrixFixture(t, failToken)
			response := httptest.NewRecorder()
			s.testMatrix(response, matrixRequest(matrixForm()), auth.Session{})
			export := httptest.NewRecorder()
			s.matrixReport(export, httptest.NewRequest("GET", "/protect/matrix-report", nil), auth.Session{})
			var report matrixDiagnostics
			if export.Code != http.StatusOK || json.Unmarshal(export.Body.Bytes(), &report) != nil || len(report.Cases) != 6 || report.ReportVersion != 8 {
				t.Fatalf("invalid report: %d %s", export.Code, export.Body.String())
			}
			for _, secret := range []string{"private-", s.store.Snapshot().Protect.Host, "device_id", "token=", "Cookie", "127.0.0.1"} {
				if strings.Contains(export.Body.String(), secret) {
					t.Fatalf("report exposed %q", secret)
				}
			}
			if report.DescriptorStatus != 200 || report.Descriptor == nil || report.Device.FirmwareVersion != "1.3.11" ||
				report.FinishedAt.Before(report.CapturedAt) || s.tone != nil || len(s.discoverySlots) != 0 {
				t.Fatal("missing metadata or unreleased operation")
			}
			for _, key := range []string{"aac_64000", "aac_48000", "opus_24000", "opus_48000", "opus_64000"} {
				if value, ok := report.EncodingMS[key]; !ok || value < 0 {
					t.Fatalf("missing encoding time %s", key)
				}
			}
			for i, bitrate := range []int{64000, 48000} {
				result := report.Cases[i+1]
				if result.Codec != "aac" || result.Transport != "websocket" || result.Bitrate != bitrate ||
					result.StartupBuffer || result.InitialWaitMS != 0 {
					t.Fatalf("unexpected AAC configuration: %+v", result)
				}
			}
			seen := make(map[string]bool)
			for _, result := range report.Cases {
				key := fmt.Sprintf("%s/%s/%d/%t/%d", result.Codec, result.Transport, result.Bitrate, result.StartupBuffer, result.InitialWaitMS)
				if seen[key] {
					t.Fatal("matrix duplicated a configuration")
				}
				seen[key] = true
				if result.Codec == "aac" && result.Outcome != "skipped" && result.TotalFrames != 53 {
					t.Fatal("case lost its audio frame count")
				}
			}
			if failToken <= 0 {
				if response.Code != 200 || tokens.Load() != 2 || upgrades.Load() != 2 || opusRequests.Load() != 3 || report.Outcome != "completed" {
					t.Fatalf("matrix did not execute all distinct cases: %d %d %d", response.Code, tokens.Load(), upgrades.Load())
				}
				webrtcCase := report.Cases[0]
				if webrtcCase.Codec != "opus" || webrtcCase.Transport != "webrtc" ||
					webrtcCase.Bitrate != 48000 || webrtcCase.Outcome != "failed" {
					t.Fatalf("missing WebRTC failure diagnostics: %+v", webrtcCase)
				}
				if failToken == 0 && (webrtcCase.SetupStage != "webrtc_bootstrap" || webrtcCase.SetupStatus != 502) {
					t.Fatalf("missing bootstrap HTTP error: %+v", webrtcCase)
				}
				if failToken == -1 && (webrtcCase.SetupStage != "webrtc_connect" ||
					webrtcCase.WebRTCConnect == nil || webrtcCase.WebRTCConnect.Failure != "remote_error" ||
					webrtcCase.WebRTCConnect.Rejected != 1 || webrtcCase.WebRTCConnect.CandidateError != "incomplete") {
					t.Fatalf("missing sanitized signaling error: %+v", webrtcCase)
				}
				for _, result := range report.Cases[1:3] {
					if result.Outcome != "failed" || result.CloseStatus == nil || *result.CloseStatus != 1000 ||
						result.OpenedMS == nil || result.AfterOpenMS == nil || result.AuthMode != protect.TalkbackAuthSession404 ||
						result.BootstrapStatus != 200 || result.TokenStatus != 404 {
						t.Fatalf("missing safe failure diagnostics: %+v", result)
					}
				}
				totalPackets := 0
				for i, opusCase := range report.Cases[3:] {
					if opusCase.Codec != "opus" || opusCase.Transport != "rtp_udp" || opusCase.Outcome != "transmitted" ||
						opusCase.Bitrate != []int{24000, 48000, 64000}[i] ||
						opusCase.SetupStatus != http.StatusOK || opusCase.PacketsSent != opusCase.TotalPackets ||
						opusCase.TotalPackets == 0 || opusCase.OpenedMS == nil || opusCase.FirstWriteMS == nil {
						t.Fatalf("Opus case report is incomplete: %+v", opusCase)
					}
					totalPackets += opusCase.TotalPackets
				}
				if count := packets.Load(); int(count) != totalPackets {
					t.Fatalf("Opus sent %d packets, received %d", totalPackets, count)
				}
			} else {
				if response.Code != 502 || tokens.Load() != 2 || upgrades.Load() != 1 || opusRequests.Load() != 0 ||
					report.Reason != "sign_in_required" || report.Cases[2].SetupStatus != 401 || s.signedIn {
					t.Fatal("matrix continued after losing authentication")
				}
				for _, result := range report.Cases[3:] {
					if result.Outcome != "skipped" || result.Reason != "sign_in_required" || result.StartedAt != nil {
						t.Fatal("remaining case was not explicitly skipped")
					}
				}
			}
			before := tokens.Load()
			s.matrixReport(httptest.NewRecorder(), httptest.NewRequest("GET", "/protect/matrix-report", nil), auth.Session{})
			if tokens.Load() != before || !strings.Contains(response.Body.String(), "Copy matrix report") {
				t.Fatal("export reran the matrix or result controls are missing")
			}
			settings := s.store.Snapshot().Protect
			saved := httptest.NewRecorder()
			s.saveProtect(saved, matrixRequest(url.Values{"host": {settings.Host}, "username": {settings.Username},
				"password": {settings.Password}, "insecure_tls": {"on"}}), auth.Session{})
			missing := httptest.NewRecorder()
			s.matrixReport(missing, httptest.NewRequest("GET", "/protect/matrix-report", nil), auth.Session{})
			if saved.Code != 200 || missing.Code != 404 || s.matrixJSON != "" {
				t.Fatal("connection save retained an old matrix report")
			}
		})
	}
}

func TestMatrixGuardsAndStop(t *testing.T) {
	s, tokens, upgrades, _, _ := matrixFixture(t, 0)
	for _, field := range []string{"confirm_audio", "confirm_opus", "device_id", "connection_generation", "tone_level"} {
		form := matrixForm()
		form.Set(field, "invalid")
		response := httptest.NewRecorder()
		s.testMatrix(response, matrixRequest(form), auth.Session{})
		if response.Code != 422 || tokens.Load() != 0 || upgrades.Load() != 0 || s.tone != nil {
			t.Fatalf("invalid %s started a matrix", field)
		}

	}
	entered := make(chan struct{})
	s.encodeMatrixTone = func(ctx context.Context, _ audio.ToneOptions, _ int) ([][]byte, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.testMatrix(httptest.NewRecorder(), matrixRequest(matrixForm()), auth.Session{})
	}()
	<-entered
	response := httptest.NewRecorder()
	s.testMatrix(response, matrixRequest(matrixForm()), auth.Session{})
	if response.Code != 422 {
		t.Fatal("overlapping matrix was accepted")
	}
	response = httptest.NewRecorder()
	s.stopTone(response, matrixRequest(matrixForm()), auth.Session{})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not cancel the matrix")
	}
	if response.Code != 200 || tokens.Load() != 0 || upgrades.Load() != 0 || s.tone != nil || len(s.discoverySlots) != 0 {
		t.Fatal("Stop did not release the batch before opening audio")
	}
	var report matrixDiagnostics
	if json.Unmarshal([]byte(s.matrixJSON), &report) != nil || report.Reason != "canceled_or_deadline" {
		t.Fatal("canceled batch report is missing")
	}
	for _, result := range report.Cases {
		if result.Outcome != "skipped" || result.StartedAt != nil {
			t.Fatal("canceled batch started an audio case")
		}
	}

}
