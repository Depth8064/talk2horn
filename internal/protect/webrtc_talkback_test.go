package protect

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/coder/websocket"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

func TestWebRTCToneNegotiatesAndSends(t *testing.T) {
	if testing.Short() {
		t.Skip("WebRTC integration requires local UDP and real-time pacing")
	}
	for _, mode := range []string{"matching_track", "native_same_stream", "doorbell", "doorbell_unrelated_followup", "doorbell_missing_followup", "peer_closes", "unauthorized_split", "forbidden_split", "unrelated_track", "raw_json", "invalid_json", "invalid_fields", "string_message"} {
		t.Run(mode, func(t *testing.T) {
			testWebRTCToneNegotiation(t, mode)
		})
	}
}

func TestWebRTCToneThirtySeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("WebRTC integration requires local UDP and real-time pacing")
	}
	testWebRTCToneNegotiation(t, "long_tone")
}

func TestWebRTCPeerReconnectWait(t *testing.T) {
	var state atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, initial := range []webrtc.PeerConnectionState{
		webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateConnecting,
	} {
		t.Run(initial.String(), func(t *testing.T) {
			state.Store(int32(initial))
			go func() {
				time.Sleep(40 * time.Millisecond)
				state.Store(int32(webrtc.PeerConnectionStateConnected))
			}()
			start := time.Now()
			disconnectedAt, err := waitWebRTCPeerReconnect(ctx, func() webrtc.PeerConnectionState {
				return webrtc.PeerConnectionState(state.Load())
			}, 250*time.Millisecond)
			if err != nil || disconnectedAt.IsZero() || time.Since(start) < 30*time.Millisecond {
				t.Fatalf("temporary disconnect did not recover: %v", err)
			}
		})
	}

	for _, terminal := range []webrtc.PeerConnectionState{
		webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed,
	} {
		state.Store(int32(terminal))
		if _, err := waitWebRTCPeerReconnect(ctx, func() webrtc.PeerConnectionState {
			return webrtc.PeerConnectionState(state.Load())
		}, time.Second); err == nil || !strings.Contains(err.Error(), terminal.String()) {
			t.Errorf("terminal peer state %s was not reported: %v", terminal, err)
		}
	}

	state.Store(int32(webrtc.PeerConnectionStateDisconnected))
	if _, err := waitWebRTCPeerReconnect(ctx, func() webrtc.PeerConnectionState {
		return webrtc.PeerConnectionState(state.Load())
	}, 40*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not recover") {
		t.Fatalf("expired reconnect grace was not reported: %v", err)
	}

	state.Store(int32(webrtc.PeerConnectionStateDisconnected))
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := waitWebRTCPeerReconnect(canceled, func() webrtc.PeerConnectionState {
		return webrtc.PeerConnectionState(state.Load())
	}, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled reconnect wait returned %v", err)
	}
}

func testWebRTCToneNegotiation(t *testing.T, mode string) {
	t.Helper()
	isDoorbell := strings.HasPrefix(mode, "doorbell")
	timeout := 15 * time.Second
	if mode == "long_tone" {
		timeout = 50 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	packets := make(chan struct{}, 10)
	var received atomic.Int32
	removed := make(chan struct{}, 8)
	var removedIDs, receivingStreams sync.Map
	var livestreamRequests atomic.Int32
	talkbackPaths := make(chan string, 4)
	serverErrors := make(chan error, 10)
	fail := func(err error) {
		select {
		case serverErrors <- err:
		default:
		}
	}
	settings := webrtc.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	peer, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	var closePeer sync.Once
	peer.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		go func() {
			for {
				if _, _, err := track.ReadRTP(); err != nil {
					return
				}
				received.Add(1)
				if mode == "peer_closes" {
					closePeer.Do(func() { go peer.Close() })
				}
				receivingStreams.Store(track.SSRC(), true)
				select {
				case packets <- struct{}{}:
				default:
				}
			}
		}()
	})
	var mu sync.Mutex
	var signaling *webrtc.DataChannel
	followupAnswered := make(chan struct{}, 1)
	var awaitingFollowupAnswer atomic.Bool
	peer.OnDataChannel(func(channel *webrtc.DataChannel) {
		switch channel.Label() {
		case "ws:/api/ws/webrtc/signaling":
			mu.Lock()
			signaling = channel
			mu.Unlock()
			channel.OnMessage(func(msg webrtc.DataChannelMessage) {
				framed, err := decodeWebRTCFrames(msg.Data)
				if err != nil {
					fail(err)
					return
				}
				for _, frame := range framed {
					if frame.kind != webRTCFrameBody {
						continue
					}
					var message struct {
						Type string `json:"type"`
						MSID string `json:"msid"`
					}
					if json.Unmarshal(frame.payload, &message) == nil && message.Type == "remove" {
						removedIDs.Store(message.MSID, true)
						removed <- struct{}{}
						continue
					}
					var answer webrtc.SessionDescription
					if json.Unmarshal(frame.payload, &answer) == nil && answer.Type == webrtc.SDPTypeAnswer {
						if err := peer.SetRemoteDescription(answer); err != nil {
							fail(err)
						}
						if awaitingFollowupAnswer.Swap(false) {
							followupAnswered <- struct{}{}
						}
					}
				}
			})
		case "api:1":
			channel.OnMessage(func(msg webrtc.DataChannelMessage) {
				framed, err := decodeWebRTCFrames(msg.Data)
				if err != nil {
					fail(err)
					return
				}
				for _, frame := range framed {
					if frame.kind != webRTCFrameHeader || frame.format != webRTCFormatJSON {
						continue
					}
					var request struct {
						ID   string `json:"id"`
						Path string `json:"path"`
					}
					if json.Unmarshal(frame.payload, &request) != nil {
						fail(errors.New("invalid request"))
						return
					}
					status := 200
					msid := "stream-id"
					isTalkback := strings.HasPrefix(request.Path, "/proxy/protect/api/tcp/talkback?")
					if strings.HasPrefix(request.Path, "/proxy/protect/api/tcp/livestream?") {
						if livestreamRequests.Add(1) != 1 || !strings.Contains(request.Path, "channel=1") {
							fail(errors.New("unexpected livestream request"))
							return
						}
					}
					if isTalkback {
						talkbackPaths <- request.Path
						status = 500
						if isDoorbell {
							status, msid = 200, "talk-id"
						} else if mode == "native_same_stream" {
							status = 200
						} else if mode == "unauthorized_split" {
							status = 401
						} else if mode == "forbidden_split" {
							status = 403
						}
					}
					header, _ := json.Marshal(struct {
						ID     string `json:"id"`
						Status int    `json:"statusCode"`
					}{request.ID, status})
					headerFrame, _ := encodeWebRTCFrame(webRTCFrameHeader, webRTCFormatJSON, header)
					if status != 200 {
						body := []byte(`{"error":"private-error"}`)
						bodyHeader := make([]byte, 8)
						bodyHeader[0], bodyHeader[1] = webRTCFrameBody, webRTCFormatBytes
						binary.BigEndian.PutUint32(bodyHeader[4:], uint32(len(body)))
						if err := channel.Send(append(headerFrame, bodyHeader...)); err != nil {
							fail(err)
							return
						}
						if err := channel.Send(body); err != nil {
							fail(err)
						}
						continue
					}
					bodyFrame, _ := encodeWebRTCFrame(webRTCFrameBody, webRTCFormatJSON, []byte(`{"msid":"`+msid+`"}`))
					if err := channel.Send(append(headerFrame, bodyFrame...)); err != nil {
						fail(err)
						return
					}
					switch mode {
					case "raw_json":
						err = channel.Send([]byte(`{"error":"private-error"}`))
					case "invalid_json", "invalid_fields":
						payload := []byte(`private-invalid-json`)
						if mode == "invalid_fields" {
							payload = []byte(`{"id":123,"message":"private-error"}`)
						}
						var frame []byte
						frame, err = encodeWebRTCFrame(webRTCFrameBody, webRTCFormatJSON, payload)
						if err == nil {
							err = channel.Send(frame)
						}
					case "string_message":
						err = channel.SendText("private-error")
					}
					if err != nil {
						fail(err)
						return
					}
					if isTalkback && mode == "native_same_stream" {
						return
					}
					if mode != "matching_track" && mode != "native_same_stream" && !isDoorbell && mode != "peer_closes" && mode != "long_tone" && mode != "unauthorized_split" && mode != "forbidden_split" && mode != "unrelated_track" {
						return
					}
					streamID := "audio-stream." + msid
					if mode == "unrelated_track" {
						streamID = "audio-stream.private-other"
					}
					if (mode == "doorbell_unrelated_followup" || mode == "doorbell_missing_followup") && isTalkback {
						streamID = "audio-stream.unrelated-id"
						awaitingFollowupAnswer.Store(mode == "doorbell_unrelated_followup")
					}
					remoteTrack, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
						MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
					}, "server-track", streamID)
					if err != nil {
						fail(err)
						return
					}
					if _, err := peer.AddTrack(remoteTrack); err != nil {
						fail(err)
						return
					}
					offer, err := peer.CreateOffer(nil)
					if err != nil {
						fail(err)
						return
					}
					if err := peer.SetLocalDescription(offer); err != nil {
						fail(err)
						return
					}
					mu.Lock()
					dc := signaling
					mu.Unlock()
					if dc == nil {
						fail(errors.New("missing signaling channel"))
						return
					}
					payload, _ := json.Marshal(struct {
						Type  string `json:"type"`
						Offer string `json:"offer"`
					}{"offer", offer.SDP})
					first, _ := encodeWebRTCFrame(webRTCFrameHeader, webRTCFormatJSON, []byte(`{"type":"message"}`))
					second, _ := encodeWebRTCFrame(webRTCFrameBody, webRTCFormatText, payload)
					if err := dc.Send(append(first, second...)); err != nil {
						fail(err)
					}
					if mode == "doorbell_unrelated_followup" && isTalkback {
						go func() {
							select {
							case <-followupAnswered:
							case <-ctx.Done():
								return
							}
							time.Sleep(250 * time.Millisecond)
							talkTrack, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
								MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
							}, "talk-track", "audio-stream.talk-id")
							if err == nil {
								_, err = peer.AddTrack(talkTrack)
							}
							if err == nil {
								var next webrtc.SessionDescription
								next, err = peer.CreateOffer(nil)
								if err == nil {
									err = peer.SetLocalDescription(next)
								}
								if err == nil {
									payload, _ := json.Marshal(struct {
										Type  string `json:"type"`
										Offer string `json:"offer"`
									}{"offer", next.SDP})
									err = sendWebRTCFrame(dc, webRTCFrameHeader, webRTCFormatJSON, []byte(`{"type":"message"}`))
									if err == nil {
										err = sendWebRTCFrame(dc, webRTCFrameBody, webRTCFormatText, payload)
									}
								}
							}
							if err != nil {
								fail(err)
							}
						}()
					}
				}
			})
		}
	})
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "test-cookie", Path: "/"})
		case "/api/ws/webrtc/local":
			socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				fail(err)
				return
			}
			defer socket.CloseNow()
			_, raw, err := socket.Read(ctx)
			if err != nil {
				fail(err)
				return
			}
			var offer struct {
				Offer string `json:"offer"`
			}
			if json.Unmarshal(raw, &offer) != nil {
				fail(errors.New("invalid bootstrap"))
				return
			}
			if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.Offer}); err != nil {
				fail(err)
				return
			}
			answer, err := peer.CreateAnswer(nil)
			if err != nil {
				fail(err)
				return
			}
			gathered := webrtc.GatheringCompletePromise(peer)
			if err := peer.SetLocalDescription(answer); err != nil {
				fail(err)
				return
			}
			<-gathered
			if err := writeWebRTCJSON(ctx, socket, struct {
				Event     string `json:"event"`
				Candidate string `json:"candidate"`
			}{"icecandidate", "candidate:private"}); err != nil {
				fail(err)
				return
			}
			var answerLines []string
			candidates := 0
			for _, line := range strings.Split(peer.LocalDescription().SDP, "\r\n") {
				if strings.HasPrefix(line, "a=candidate:") {
					candidates++
					if err := writeWebRTCJSON(ctx, socket, struct {
						Event     string `json:"event"`
						Candidate string `json:"candidate"`
					}{"icecandidate", line}); err != nil {
						fail(err)
						return
					}
					continue
				}
				if line != "a=end-of-candidates" {
					answerLines = append(answerLines, line)
				}
			}
			if candidates == 0 {
				fail(errors.New("test peer did not gather ICE candidates"))
				return
			}
			if err := writeWebRTCJSON(ctx, socket, struct {
				Event  string `json:"event"`
				Answer string `json:"answer"`
			}{"answer", strings.Join(answerLines, "\r\n")}); err != nil {
				fail(err)
				return
			}
			_, _, _ = socket.Read(ctx)
		default:
			http.NotFound(w, r)
		}
	}))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "user", Password: "password", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SignIn(ctx, ""); err != nil {
		t.Fatal(err)
	}
	duration := 1
	if mode == "long_tone" {
		duration = 30
	}
	frames, err := audio.OpusTone(ctx, audio.ToneOptions{LevelPercent: 1, DurationSeconds: duration})
	if err != nil {
		t.Fatal(err)
	}
	var status int
	var sent int
	var bootstrap *WebRTCBootstrapDiagnostics
	var bodyCategory string
	var cleanupSent int
	var assigned, unassigned, sentBeforeAssignment bool
	var responseAt, firstSendAt time.Time
	if isDoorbell {
		frames = frames[:10]
	} else if mode != "long_tone" && mode != "peer_closes" {
		frames = frames[:3]
	}
	err = client.TestWebRTCTone(ctx, "device", frames, func(progress ToneProgress) {
		if progress.Phase == "sending" {
			sent = progress.FramesSent
			if firstSendAt.IsZero() {
				firstSendAt = time.Now()
			}
			sentBeforeAssignment = sentBeforeAssignment || !assigned
		}
		if progress.Stage == "webrtc_cleanup_failed" {
			cleanupSent = progress.FramesSent
		}
		if progress.Stage == "webrtc_talkback_track_assigned" {
			assigned = true
		}
		if progress.Stage == "webrtc_talkback_track_unassigned" {
			unassigned = true
		}
		if progress.Stage == "webrtc_talkback" && progress.HTTPStatus != 0 {
			status = progress.HTTPStatus
			responseAt = time.Now()
		}
		if progress.TalkbackBody != "" {
			bodyCategory = progress.TalkbackBody
		}
		if progress.WebRTCBootstrap != nil {
			bootstrap = progress.WebRTCBootstrap
		}
	})
	select {
	case serverErr := <-serverErrors:
		t.Fatal(serverErr)
	default:
	}
	if mode == "peer_closes" {
		if err == nil || sent == 0 || cleanupSent != sent {
			t.Fatalf("peer closure lost transmission progress: sent=%d cleanup=%d err=%v", sent, cleanupSent, err)
		}
		return
	}
	if mode == "unauthorized_split" || mode == "forbidden_split" {
		wantStatus := 401
		if mode == "forbidden_split" {
			wantStatus = 403
		}
		var setup *TalkbackSetupError
		if !errors.As(err, &setup) || setup.Stage != "webrtc_talkback" || setup.HTTPStatus != wantStatus ||
			client.Authenticated() || status != wantStatus {
			t.Fatalf("split authentication error was not preserved: %v", err)
		}
		select {
		case <-packets:
			t.Fatal("sent audio after authentication failed")
		default:
		}
		return
	}
	if mode == "unrelated_track" {
		var setup *TalkbackSetupError
		if !errors.As(err, &setup) || setup.Stage != "webrtc_offer" || setup.ReasonCode != "track_not_found" ||
			strings.Contains(err.Error(), "private-other") {
			t.Fatalf("unexpected or unsanitized offer failure: %v", err)
		}
		select {
		case <-removed:
		case <-ctx.Done():
			t.Fatal("WebRTC stream was not removed after offer failure")
		}
		return
	}
	if mode != "matching_track" && mode != "native_same_stream" && mode != "long_tone" && !isDoorbell {
		var setup *TalkbackSetupError
		if !errors.As(err, &setup) || setup.Stage != "webrtc_channels" || setup.WebRTCChannels == nil {
			t.Fatalf("missing channel diagnostics: %v", err)
		}
		want := map[string]WebRTCChannelDiagnostics{
			"raw_json":       {Failure: "invalid_frame", Channel: "api", MessageFormat: "raw_json", StreamIDReceived: true},
			"invalid_json":   {Failure: "invalid_json", Channel: "api", MessageFormat: "framed", StreamIDReceived: true},
			"invalid_fields": {Failure: "invalid_message_fields", Channel: "api", MessageFormat: "framed", StreamIDReceived: true},
			"string_message": {Failure: "string_message", Channel: "api", StreamIDReceived: true},
		}[mode]
		if *setup.WebRTCChannels != want || status != 0 {
			t.Fatalf("unexpected channel diagnostics: %+v", setup.WebRTCChannels)
		}
		encoded, err := json.Marshal(setup.WebRTCChannels)
		if err != nil || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "stream-id") {
			t.Fatalf("channel diagnostics exposed remote data: %s", encoded)
		}
		select {
		case <-removed:
		case <-ctx.Done():
			t.Fatal("WebRTC stream was not removed after channel failure")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	select {
	case path := <-talkbackPaths:
		if !strings.Contains(path, "msId=stream-id") || livestreamRequests.Load() != 1 {
			t.Fatal("talkback did not use the sole livestream")
		}
	default:
		t.Fatal("talkback was not requested")
	}
	if mode == "native_same_stream" {
		if status != 200 || bodyCategory != "stream_id" || assigned || unassigned || firstSendAt.IsZero() ||
			responseAt.IsZero() || firstSendAt.Sub(responseAt) > time.Second {
			t.Fatalf("same-stream response delayed or misreported transmission: status=%d body=%q assigned=%v unassigned=%v delay=%s",
				status, bodyCategory, assigned, unassigned, firstSendAt.Sub(responseAt))
		}
		select {
		case <-packets:
		case <-ctx.Done():
			t.Fatal("no WebRTC RTP packets reached the test peer")
		}
		select {
		case <-removed:
		case <-ctx.Done():
			t.Fatal("WebRTC stream was not removed")
		}
		if _, ok := removedIDs.Load("stream-id"); !ok {
			t.Fatal("the sole livestream was not removed")
		}
		return
	}
	if mode == "long_tone" && (sent != 1560 || received.Load() < 1500) {
		t.Fatalf("long tone sent %d packets and peer received %d", sent, received.Load())
	}
	if mode == "doorbell_missing_followup" {
		if assigned || !unassigned || sent == 0 {
			t.Fatalf("missing talkback track not reported with fallback: assigned=%v unassigned=%v sent=%d", assigned, unassigned, sent)
		}
		return
	}
	if isDoorbell {
		if !assigned || sentBeforeAssignment {
			t.Fatal("sent audio before the matching talkback track was assigned")
		}
		if status != 200 || bodyCategory != "stream_id" {
			t.Fatalf("talkback response not reported: %d %q", status, bodyCategory)
		}
		deadline := time.Now().Add(5 * time.Second)
		lastState := ""
		for time.Now().Before(deadline) {
			talk := false
			streams := 0
			receivingStreams.Range(func(_, _ any) bool { streams++; return true })
			talk = streams >= 2
			_, talkRemoved := removedIDs.Load("talk-id")
			_, first := removedIDs.Load("stream-id")
			lastState = fmt.Sprintf("streams=%d talkRemoved=%v first=%v", streams, talkRemoved, first)
			if talk && talkRemoved && first {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("talkback stream did not receive audio or streams were not all removed: " + lastState)
	}
	if status != 500 || bodyCategory != "error" {
		t.Fatalf("talkback response not reported: %d %q", status, bodyCategory)
	}
	if bootstrap == nil || !bootstrap.AnswerReceived || !bootstrap.AnswerApplied ||
		!bootstrap.PlaceholderOpen || bootstrap.Failure != "" || bootstrap.Rejected != 1 ||
		bootstrap.Candidates < 2 ||
		bootstrap.CandidateFormat != "candidate" || bootstrap.CandidateError != "incomplete" {
		t.Fatalf("missing bootstrap progress: %+v", bootstrap)
	}
	select {
	case <-packets:
	case <-ctx.Done():
		t.Fatal("no WebRTC RTP packets reached the test peer")
	}
	select {
	case <-removed:
	case <-ctx.Done():
		t.Fatal("WebRTC stream was not removed")
	}
}

func TestWebRTCTalkbackBodyCategory(t *testing.T) {
	for body, want := range map[string]string{
		"":                                "empty",
		" \n":                             "empty",
		`{"error":"filterAddr required"}`: "filter_addr_required",
		"FilterAddr is required":          "filter_addr_required",
		`{"msid":"private"}`:              "stream_id",
		`{"error":"private-error"}`:       "error",
		`{"other":1}`:                     "json",
		"private plain text":              "other",
	} {
		if got := webRTCTalkbackBodyCategory([]byte(body)); got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

func TestWebRTCTrackMatches(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  bool
	}{
		{"stream-id track", true},
		{"audio-stream.stream-id track", true},
		{"video-stream.stream-id track", false},
		{"other.audio-stream.stream-id track", false},
		{"audio-stream.stream-id-extra track", false},
		{"", false},
	} {
		if got := webRTCTrackMatches("stream-id", tt.value); got != tt.want {
			t.Errorf("webRTCTrackMatches(%q) = %t, want %t", tt.value, got, tt.want)
		}
	}
}

func TestWebRTCOfferFailureIsSanitized(t *testing.T) {
	_, failure := answerWebRTCOffer(nil, nil, nil, nil, "private-stream", "private-invalid-sdp", false)
	if failure != "invalid_sdp" {
		t.Fatalf("unexpected offer failure category: %q", failure)
	}
}

func TestWebRTCBootstrapDiagnostics(t *testing.T) {
	tests := []struct {
		name        string
		event       webRTCEvent
		failure     string
		answer      bool
		closeStatus *int
	}{
		{"remote error", webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"error","message":"private"}`)}, "remote_error", false, nil},
		{"invalid JSON", webRTCEvent{channel: "bootstrap", data: []byte(`private`)}, "invalid_message", false, nil},
		{"invalid type", webRTCEvent{channel: "bootstrap_message_type", err: errors.New("private")}, "invalid_message_type", false, nil},
		{"invalid answer", webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"answer","answer":"private"}`)}, "answer_rejected", true, nil},
		{"peer disconnected", webRTCEvent{err: errors.New("private")}, "peer_disconnected", false, nil},
		{"signaling close", webRTCEvent{channel: "bootstrap", err: websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "private"}}, "signaling_closed", false, func() *int { code := 1008; return &code }()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			events := make(chan webRTCEvent, 1)
			events <- tt.event
			diagnostic, err := waitWebRTCBootstrap(context.Background(), peer, events)
			if err == nil || diagnostic.Failure != tt.failure || diagnostic.AnswerReceived != tt.answer || diagnostic.AnswerApplied {
				t.Fatalf("unexpected diagnostics: %+v, %v", diagnostic, err)
			}
			if (diagnostic.CloseStatus == nil) != (tt.closeStatus == nil) ||
				(diagnostic.CloseStatus != nil && *diagnostic.CloseStatus != *tt.closeStatus) {
				t.Fatalf("unexpected close status: %+v", diagnostic)
			}
			data, err := json.Marshal(diagnostic)
			if err != nil || strings.Contains(string(data), "private") {
				t.Fatalf("diagnostic exposed remote data: %s", data)
			}
		})
	}
}

func TestWebRTCBootstrapSkipsMalformedCandidate(t *testing.T) {
	for _, beforeAnswer := range []bool{true, false} {
		t.Run(map[bool]string{true: "before_answer", false: "after_answer"}[beforeAnswer], func(t *testing.T) {
			peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			remote, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Close()
			if _, err := peer.CreateDataChannel("placeholder", nil); err != nil {
				t.Fatal(err)
			}
			offer, err := peer.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := peer.SetLocalDescription(offer); err != nil {
				t.Fatal(err)
			}
			if err := remote.SetRemoteDescription(offer); err != nil {
				t.Fatal(err)
			}
			answer, err := remote.CreateAnswer(nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := remote.SetLocalDescription(answer); err != nil {
				t.Fatal(err)
			}
			answerJSON, err := json.Marshal(struct {
				Event  string `json:"event"`
				Answer string `json:"answer"`
			}{"answer", answer.SDP})
			if err != nil {
				t.Fatal(err)
			}
			events := make(chan webRTCEvent, 5)
			invalid := webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"icecandidate","candidate":"a=candidate:private"}`)}
			valid := webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"icecandidate","candidate":"a=candidate:1 1 udp 2130706431 127.0.0.1 54321 typ host"}`)}
			answerEvent := webRTCEvent{channel: "bootstrap", data: answerJSON}
			if beforeAnswer {
				events <- invalid
				events <- valid
				events <- answerEvent
			} else {
				events <- answerEvent
				events <- invalid
				events <- valid
			}
			events <- webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"icecandidate","candidate":""}`)}
			events <- webRTCEvent{channel: "placeholder_open"}
			diagnostic, err := waitWebRTCBootstrap(context.Background(), peer, events)
			if err != nil || !diagnostic.AnswerApplied || !diagnostic.PlaceholderOpen ||
				diagnostic.Rejected != 1 || diagnostic.CandidateFormat != "sdp_attribute" ||
				!diagnostic.EndOfCandidates || diagnostic.Candidates != 3 {
				t.Fatalf("unexpected diagnostics: %+v, %v", diagnostic, err)
			}
			encoded, err := json.Marshal(diagnostic)
			if err != nil || strings.Contains(string(encoded), "private") {
				t.Fatalf("candidate data exposed: %s", encoded)
			}
		})
	}
}

func TestWebRTCBootstrapBoundsCandidates(t *testing.T) {
	peer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	events := make(chan webRTCEvent, 129)
	for range 129 {
		events <- webRTCEvent{channel: "bootstrap", data: []byte(`{"event":"icecandidate","candidate":"invalid"}`)}
	}
	diagnostic, err := waitWebRTCBootstrap(context.Background(), peer, events)
	if err == nil || diagnostic.Failure != "invalid_candidate" || diagnostic.Rejected != 128 || diagnostic.Candidates != 129 {
		t.Fatalf("candidate limit not enforced: %+v, %v", diagnostic, err)
	}
}

func TestWebRTCBootstrapAuthAndCancellation(t *testing.T) {
	for _, unauthorized := range []bool{true, false} {
		t.Run(map[bool]string{true: "unauthorized", false: "canceled"}[unauthorized], func(t *testing.T) {
			opened := make(chan struct{})
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "test-cookie", Path: "/"})
					return
				}
				if r.URL.Path != "/api/ws/webrtc/local" {
					http.NotFound(w, r)
					return
				}
				if unauthorized {
					http.Error(w, "private response", http.StatusUnauthorized)
					return
				}
				socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer socket.CloseNow()
				close(opened)
				for {
					if _, _, err := socket.Read(r.Context()); err != nil {
						return
					}
				}
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "user", Password: "password", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SignIn(context.Background(), ""); err != nil {
				t.Fatal(err)
			}
			frames, err := audio.OpusTone(context.Background(), audio.ToneOptions{LevelPercent: 1, DurationSeconds: 1})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- client.TestWebRTCTone(ctx, "device", frames[:1], nil) }()
			if !unauthorized {
				select {
				case <-opened:
					cancel()
				case <-ctx.Done():
					t.Fatal("bootstrap did not open")
				}
			}
			select {
			case err := <-result:
				var setup *TalkbackSetupError
				if !errors.As(err, &setup) {
					t.Fatalf("expected setup failure, got %v", err)
				}
				if unauthorized && (setup.Stage != "webrtc_bootstrap" || setup.HTTPStatus != 401 || client.Authenticated()) {
					t.Fatalf("authentication loss not preserved: %+v", setup)
				}
				if !unauthorized && (ctx.Err() != context.Canceled || !client.Authenticated()) {
					t.Fatalf("cancellation invalidated authentication: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("WebRTC did not stop")
			}
		})
	}
}
