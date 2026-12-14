package protect

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/coder/websocket"
	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const webRTCToneTimeout = 50 * time.Second
const webRTCPeerReconnectGrace = 3 * time.Second

type webRTCEvent struct {
	channel string
	data    []byte
	err     error
	reason  string
}

type WebRTCChannelDiagnostics struct {
	Failure           string `json:"failure"`
	Channel           string `json:"channel"`
	MessageFormat     string `json:"message_format,omitempty"`
	StreamIDReceived  bool   `json:"stream_id_received"`
	OfferReceived     bool   `json:"offer_received"`
	AnswerQueued      bool   `json:"answer_queued"`
	TalkbackRequested bool   `json:"talkback_requested"`
}

type WebRTCBootstrapDiagnostics struct {
	Messages        int    `json:"messages"`
	AnswerReceived  bool   `json:"answer_received"`
	AnswerApplied   bool   `json:"answer_applied"`
	Candidates      int    `json:"candidates_received"`
	Rejected        int    `json:"candidates_rejected"`
	CandidateError  string `json:"candidate_error,omitempty"`
	CandidateFormat string `json:"candidate_format,omitempty"`
	EndOfCandidates bool   `json:"end_of_candidates"`
	PlaceholderOpen bool   `json:"placeholder_open"`
	Failure         string `json:"failure,omitempty"`
	CloseStatus     *int   `json:"close_status"`
}

func webRTCCandidateError(err error) string {
	for _, category := range []struct{ prefix, code string }{
		{"failed to parse foundation", "foundation"},
		{"failed to parse component", "component"},
		{"failed to parse priority", "priority"},
		{"failed to parse port", "port"},
		{"failed to parse extension", "extension"},
		{"attribute not long enough to be ICE candidate", "incomplete"},
	} {
		if strings.HasPrefix(err.Error(), category.prefix) {
			return category.code
		}
	}
	return "other"
}

func webRTCCandidateFormat(candidate string) string {
	switch {
	case strings.HasPrefix(candidate, "candidate:"):
		return "candidate"
	case strings.HasPrefix(candidate, "a=candidate:"):
		return "sdp_attribute"
	case strings.HasPrefix(candidate, "{"):
		return "json"
	default:
		return "other"
	}
}

// webRTCTalkbackBodyCategory reduces a talkback response body to a fixed
// category so remote text, identifiers and addresses are never reported.
func webRTCTalkbackBodyCategory(payload []byte) string {
	if len(strings.TrimSpace(string(payload))) == 0 {
		return "empty"
	}
	if strings.Contains(strings.ToLower(string(payload)), "filteraddr") {
		return "filter_addr_required"
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(payload, &fields) != nil {
		return "other"
	}
	if _, ok := fields["msid"]; ok {
		return "stream_id"
	}
	if _, ok := fields["error"]; ok {
		return "error"
	}
	return "json"
}

func webRTCID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func webRTCFailure(stage string, status int, detail string) error {
	return &TalkbackSetupError{Stage: stage, HTTPStatus: status, detail: errors.New(detail)}
}

func (c *Client) TestWebRTCTone(ctx context.Context, deviceID string, frames [][]byte, report func(ToneProgress)) error {
	if err := validateOpusFrames(frames); err != nil {
		return err
	}
	if deviceID == "" || len(deviceID) > 256 {
		return errors.New("select a valid discovered horn")
	}
	ctx, cancel := context.WithTimeout(ctx, webRTCToneTimeout)
	defer cancel()
	progress := func(phase, stage string, status, sent int) {
		if report != nil {
			report(ToneProgress{Phase: phase, Stage: stage, HTTPStatus: status, FramesSent: sent, Total: len(frames)})
		}
	}

	c.mu.Lock()
	if !c.loggedIn || c.mfaRequired {
		c.mu.Unlock()
		return webRTCFailure("webrtc_bootstrap", 0, "sign in to Protect before starting an audio test")
	}
	var token string
	for _, cookie := range c.http.Jar.Cookies(c.base) {
		if cookie.Name == "TOKEN" && cookie.Value != "" {
			token = cookie.Value
			break
		}
	}
	if token == "" {
		c.loggedIn = false
		c.mu.Unlock()
		return webRTCFailure("webrtc_bootstrap", 0, "Protect session cookie is unavailable")
	}
	endpoint := *c.base
	endpoint.Scheme, endpoint.Path = "wss", "/api/ws/webrtc/local"
	headers := http.Header{"Origin": {c.base.String()}, "Cookie": {(&http.Cookie{Name: "TOKEN", Value: token}).String()}}
	if c.csrf != "" {
		headers.Set("X-CSRF-Token", c.csrf)
	}
	client := *c.http
	client.Timeout, client.Jar = 0, nil
	host := c.base.Hostname()
	c.mu.Unlock()

	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return webRTCFailure("webrtc_bootstrap", 0, "unable to resolve the configured console")
	}
	allowed := make(map[netip.Addr]bool, len(ips))
	for _, ip := range ips {
		if !ip.IsUnspecified() && !ip.IsMulticast() {
			allowed[ip.Unmap()] = true
		}
	}
	if len(allowed) == 0 {
		return webRTCFailure("webrtc_bootstrap", 0, "the configured console has no valid network address")
	}
	settings := webrtc.SettingEngine{}
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetRemoteIPFilter(func(ip net.IP) bool {
		addr, ok := netip.AddrFromSlice(ip)
		return ok && allowed[addr.Unmap()]
	})
	for ip := range allowed {
		if ip.IsLoopback() {
			settings.SetIncludeLoopbackCandidate(true)
			break
		}
	}
	settings.LoggerFactory = &logging.DefaultLoggerFactory{DefaultLogLevel: logging.LogLevelDisabled}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(settings))
	peer, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return webRTCFailure("webrtc_peer", 0, "unable to create a WebRTC peer")
	}
	defer peer.Close()

	events := make(chan webRTCEvent, 32)
	enqueue := func(event webRTCEvent) {
		select {
		case events <- event:
		case <-ctx.Done():
		default:
			cancel()
		}
	}
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			enqueue(webRTCEvent{err: errors.New("WebRTC peer disconnected"), reason: "peer_disconnected"})
		}
	})
	placeholder, err := peer.CreateDataChannel("placeholder", nil)
	if err != nil {
		return webRTCFailure("webrtc_peer", 0, "unable to open the bootstrap channel")
	}
	placeholder.OnOpen(func() { enqueue(webRTCEvent{channel: "placeholder_open"}) })
	offer, err := peer.CreateOffer(nil)
	if err != nil {
		return webRTCFailure("webrtc_offer", 0, "unable to create the WebRTC offer")
	}
	gathered := webrtc.GatheringCompletePromise(peer)
	if err := peer.SetLocalDescription(offer); err != nil {
		return webRTCFailure("webrtc_offer", 0, "unable to prepare the WebRTC offer")
	}
	select {
	case <-ctx.Done():
		return webRTCFailure("webrtc_offer", 0, "WebRTC candidate gathering timed out or was canceled")
	case <-gathered:
	}
	connectionID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_offer", 0, "unable to create a session identifier")
	}
	progress("connecting", "webrtc_bootstrap", 0, 0)
	socket, response, err := websocket.Dial(ctx, endpoint.String(), &websocket.DialOptions{HTTPClient: &client, HTTPHeader: headers})
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				c.mu.Lock()
				c.loggedIn = false
				c.mu.Unlock()
			}
		}
		return webRTCFailure("webrtc_bootstrap", status, "unable to open the authenticated signaling connection")
	}
	defer socket.CloseNow()
	socket.SetReadLimit(webRTCFrameLimit)
	progress("connecting", "webrtc_bootstrap", http.StatusSwitchingProtocols, 0)
	initial := struct {
		ConnectionID string `json:"connectionId"`
		Event        string `json:"event"`
		Seq          int    `json:"seq"`
		ICEServers   []any  `json:"iceServers"`
		Offer        string `json:"offer"`
	}{connectionID, "offer", 0, []any{}, peer.LocalDescription().SDP}
	if err := writeWebRTCJSON(ctx, socket, initial); err != nil {
		return webRTCFailure("webrtc_bootstrap", 0, "unable to send the WebRTC offer")
	}
	go func() {
		for {
			kind, data, err := socket.Read(ctx)
			if err != nil {
				enqueue(webRTCEvent{channel: "bootstrap", err: err})
				return
			}
			if kind != websocket.MessageText {
				enqueue(webRTCEvent{channel: "bootstrap_message_type", err: errors.New("invalid signaling message")})
				return
			}
			enqueue(webRTCEvent{channel: "bootstrap", data: data})
		}
	}()
	bootstrap, err := waitWebRTCBootstrap(ctx, peer, events)
	if report != nil {
		report(ToneProgress{Phase: "connecting", Stage: "webrtc_connect", Total: len(frames), WebRTCBootstrap: &bootstrap})
	}
	if err != nil {
		return err
	}
	if err := writeWebRTCJSON(ctx, socket, struct {
		Event string `json:"event"`
		Seq   int    `json:"seq"`
	}{"icecomplete", 1}); err != nil {
		return webRTCFailure("webrtc_bootstrap", 0, "unable to complete WebRTC signaling")
	}
	socket.CloseNow()
	progress("connecting", "webrtc_channels", 0, 0)
	return c.runWebRTCAudio(ctx, api, peer, deviceID, frames, events, enqueue, progress, func(category string) {
		if report != nil {
			report(ToneProgress{Phase: "connecting", Stage: "webrtc_talkback_body", Total: len(frames), TalkbackBody: category})
		}
	})
}

func writeWebRTCJSON(ctx context.Context, socket *websocket.Conn, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return socket.Write(ctx, websocket.MessageText, payload)
}

func waitWebRTCBootstrap(ctx context.Context, peer *webrtc.PeerConnection, events <-chan webRTCEvent) (WebRTCBootstrapDiagnostics, error) {
	var diagnostic WebRTCBootstrapDiagnostics
	fail := func(code, detail string) (WebRTCBootstrapDiagnostics, error) {
		diagnostic.Failure = code
		return diagnostic, webRTCFailure("webrtc_connect", 0, detail)
	}
	var pending []webrtc.ICECandidateInit
	for !diagnostic.AnswerApplied || !diagnostic.PlaceholderOpen {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return fail("canceled", "WebRTC connection was canceled")
			}
			return fail("deadline", "WebRTC connection timed out")
		case event := <-events:
			if event.err != nil {
				switch event.channel {
				case "bootstrap":
					if code := websocket.CloseStatus(event.err); code != -1 {
						status := int(code)
						diagnostic.CloseStatus = &status
					}
					return fail("signaling_closed", "WebRTC signaling closed before connecting")
				case "bootstrap_message_type":
					return fail("invalid_message_type", "invalid WebRTC signaling message type")
				default:
					return fail("peer_disconnected", "WebRTC peer disconnected before connecting")
				}
			}
			if event.channel == "placeholder_open" {
				diagnostic.PlaceholderOpen = true
				continue
			}
			if event.channel != "bootstrap" {
				continue
			}
			diagnostic.Messages++
			var message struct {
				Event      string  `json:"event"`
				Answer     string  `json:"answer"`
				Candidate  *string `json:"candidate"`
				Mid        *string `json:"mid"`
				MLineIndex *uint16 `json:"mline_index"`
			}
			if err := json.Unmarshal(event.data, &message); err != nil {
				return fail("invalid_message", "invalid WebRTC signaling response")
			}
			switch message.Event {
			case "answer":
				if diagnostic.AnswerReceived {
					return fail("duplicate_answer", "duplicate WebRTC answer")
				}
				diagnostic.AnswerReceived = true
				if message.Answer == "" {
					return fail("missing_answer", "missing WebRTC answer")
				}
				if peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: message.Answer}) != nil {
					return fail("answer_rejected", "invalid WebRTC answer")
				}
				diagnostic.AnswerApplied = true
				for _, candidate := range pending {
					if err := peer.AddICECandidate(candidate); err != nil {
						diagnostic.Rejected++
						diagnostic.CandidateError = "apply_failed"
						return fail("candidate_rejected", "invalid WebRTC candidate")
					}
				}
				pending = nil
			case "icecandidate":
				diagnostic.Candidates++
				if message.Candidate == nil || diagnostic.Candidates > 128 {
					return fail("invalid_candidate", "invalid WebRTC candidate")
				}
				candidateValue := *message.Candidate
				if strings.HasPrefix(candidateValue, "a=candidate:") {
					candidateValue = strings.TrimPrefix(candidateValue, "a=")
				}
				if candidateValue == "" {
					diagnostic.EndOfCandidates = true
				} else if _, err := ice.UnmarshalCandidate(candidateValue); err != nil {
					diagnostic.Rejected++
					diagnostic.CandidateError = webRTCCandidateError(err)
					diagnostic.CandidateFormat = webRTCCandidateFormat(*message.Candidate)
					continue
				}
				candidate := webrtc.ICECandidateInit{Candidate: candidateValue, SDPMid: message.Mid, SDPMLineIndex: message.MLineIndex}
				if diagnostic.AnswerApplied {
					if err := peer.AddICECandidate(candidate); err != nil {
						diagnostic.Rejected++
						diagnostic.CandidateError = "apply_failed"
						return fail("candidate_rejected", "invalid WebRTC candidate")
					}
				} else {
					pending = append(pending, candidate)
				}
			case "error":
				return fail("remote_error", "Protect rejected WebRTC signaling")
			}
		}
	}
	return diagnostic, nil
}

func webRTCRequestPath(path string, values url.Values) string {
	return path + "?" + values.Encode()
}

func webRTCTrackMatches(msid, value string) bool {
	fields := strings.Fields(value)
	return len(fields) > 0 && (fields[0] == msid || fields[0] == "audio-stream."+msid)
}

type webRTCTrack struct {
	*webrtc.TrackLocalStaticSample
	bound chan struct{}
	once  sync.Once
}

func (t *webRTCTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	codec, err := t.TrackLocalStaticSample.Bind(ctx)
	if err == nil {
		t.once.Do(func() { close(t.bound) })
	}
	return codec, err
}

func (c *Client) runWebRTCAudio(ctx context.Context, api *webrtc.API, peer *webrtc.PeerConnection,
	deviceID string, frames [][]byte, events <-chan webRTCEvent, enqueue func(webRTCEvent),
	progress func(string, string, int, int), bodyReport func(string),
) (result error) {
	sentFrames := 0
	report := progress
	progress = func(phase, stage string, status, sent int) {
		sentFrames = max(sentFrames, sent)
		report(phase, stage, status, sent)
	}
	openChannel := func(label string) (*webrtc.DataChannel, error) {
		channel, err := peer.CreateDataChannel(label, nil)
		if err != nil {
			return nil, err
		}
		channel.OnOpen(func() { enqueue(webRTCEvent{channel: label + "_open"}) })
		channel.OnMessage(func(message webrtc.DataChannelMessage) {
			if message.IsString {
				enqueue(webRTCEvent{channel: label, err: errors.New("invalid data channel message"), reason: "string_message"})
				return
			}
			if len(message.Data) > webRTCFrameLimit {
				enqueue(webRTCEvent{channel: label, err: errors.New("invalid data channel message"), reason: "message_too_large"})
				return
			}
			enqueue(webRTCEvent{channel: label, data: append([]byte(nil), message.Data...)})
		})
		return channel, nil
	}
	signaling, err := openChannel("ws:/api/ws/webrtc/signaling")
	if err != nil {
		return webRTCFailure("webrtc_channels", 0, "unable to create the signaling channel")
	}
	apiChannel, err := openChannel("api:1")
	if err != nil {
		return webRTCFailure("webrtc_channels", 0, "unable to create the API channel")
	}
	audioTrack, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeOpus, ClockRate: audio.OpusClockRate, Channels: 2,
	}, "tone", "talk2horn")
	if err != nil {
		return webRTCFailure("webrtc_audio", 0, "unable to create the WebRTC audio track")
	}
	track := &webRTCTrack{TrackLocalStaticSample: audioTrack, bound: make(chan struct{})}
	requestID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_livestream", 0, "unable to create a request identifier")
	}
	sessionID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_livestream", 0, "unable to create a session identifier")
	}
	talkbackID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_talkback", 0, "unable to create a request identifier")
	}
	secondID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_livestream", 0, "unable to create a request identifier")
	}
	secondSessionID, err := webRTCID()
	if err != nil {
		return webRTCFailure("webrtc_livestream", 0, "unable to create a session identifier")
	}
	livePath := webRTCRequestPath("/proxy/protect/api/tcp/livestream", url.Values{
		"camera": {deviceID}, "channel": {"1"}, "lens": {"0"}, "requestId": {requestID},
		"sessionId": {sessionID}, "source": {"ucore"}, "type": {"fmp4"},
	})
	// The doorbell reference opens a second stream on channel 2 and uses its
	// stream ID for talkback; fall back to the first stream if it is unavailable.
	secondPath := webRTCRequestPath("/proxy/protect/api/tcp/livestream", url.Values{
		"camera": {deviceID}, "channel": {"2"}, "lens": {"0"}, "requestId": {secondID},
		"sessionId": {secondSessionID}, "source": {"ucore"}, "type": {"fmp4"},
	})
	apiOpen, signalingOpen, requested, answered, talkbackRequested, talkbackResponded, talkbackBodySeen := false, false, false, false, false, false, false
	secondRequested, secondDone, followupAnswered, followupExpired := false, false, false, false
	stage := "webrtc_channels"
	streamID, pendingOffer, headerID := "", "", ""
	secondStreamID, talkbackStream := "", ""
	var followups []string
	decoders := map[string]*webRTCFrameDecoder{
		"api:1":                       {},
		"ws:/api/ws/webrtc/signaling": {},
	}
	channelFailure := func(failure, channel, format string) error {
		return &TalkbackSetupError{Stage: "webrtc_channels", detail: errors.New("WebRTC channel failed"),
			WebRTCChannels: &WebRTCChannelDiagnostics{
				Failure: failure, Channel: channel, MessageFormat: format,
				StreamIDReceived: streamID != "", OfferReceived: pendingOffer != "",
				AnswerQueued: answered, TalkbackRequested: talkbackRequested,
			}}
	}
	defer func() {
		var ids []string
		for _, id := range []string{streamID, secondStreamID, talkbackStream} {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return
		}
		var err error
		if signaling.ReadyState() != webrtc.DataChannelStateOpen {
			err = errors.New("signaling channel is closed")
		} else {
			for _, id := range ids {
				if err = sendWebRTCSignal(signaling, struct {
					Type string `json:"type"`
					MSID string `json:"msid"`
				}{"remove", id}); err != nil {
					break
				}
			}
			if err == nil {
				err = waitWebRTCFlush(signaling)
			}
		}
		if err != nil {
			progress("stopping", "webrtc_cleanup_failed", 0, sentFrames)
			if result == nil {
				result = webRTCFailure("webrtc_cleanup", 0, "unable to end the WebRTC stream cleanly")
			}
		}
	}()
	var trackSender *webrtc.RTPSender
	var bodyWait, secondWait, followupWait <-chan time.Time
	bodyExpired := false
	for !talkbackResponded || !answered || (!talkbackBodySeen && !bodyExpired) ||
		len(followups) > 0 || (talkbackStream != "" && !followupAnswered && !followupExpired) {
		if talkbackResponded && answered && bodyWait == nil {
			bodyWait = time.After(750 * time.Millisecond)
		}
		if talkbackStream != "" && followupWait == nil {
			followupWait = time.After(2 * time.Second)
		}
		select {
		case <-bodyWait:
			bodyExpired = true
		case <-secondWait:
			secondDone = true
		case <-followupWait:
			followupExpired = true
		case <-ctx.Done():
			return webRTCFailure(stage, 0, "WebRTC negotiation timed out or was canceled")
		case event := <-events:
			if event.channel == "bootstrap" {
				continue
			}
			if event.err != nil {
				channel := webRTCChannelName(event.channel)
				switch event.reason {
				case "string_message", "message_too_large", "peer_disconnected":
					return channelFailure(event.reason, channel, "")
				default:
					return channelFailure("channel_error", channel, "")
				}
			}
			switch event.channel {
			case "api:1_open":
				apiOpen = true
			case "ws:/api/ws/webrtc/signaling_open":
				signalingOpen = true
			case "api:1", "ws:/api/ws/webrtc/signaling":
				err := decoders[event.channel].feed(event.data, func(frame webRTCFrame) error {
					if frame.kind == webRTCFrameBody && event.channel == "api:1" && headerID == talkbackID && !talkbackBodySeen {
						talkbackBodySeen = true
						bodyReport(webRTCTalkbackBodyCategory(frame.payload))
						var body struct {
							MSID string `json:"msid"`
						}
						if json.Unmarshal(frame.payload, &body) == nil && body.MSID != "" && len(body.MSID) <= 256 {
							talkbackStream = body.MSID
						}
					}
					if frame.format == webRTCFormatBytes {
						return nil
					}
					var message struct {
						ID         string `json:"id"`
						StatusCode int    `json:"statusCode"`
						Type       string `json:"type"`
						MSID       string `json:"msid"`
						Offer      string `json:"offer"`
					}
					if err := json.Unmarshal(frame.payload, &message); err != nil {
						failure := "invalid_json"
						if json.Valid(frame.payload) {
							failure = "invalid_message_fields"
						}
						return channelFailure(failure, webRTCChannelName(event.channel), "framed")
					}
					if frame.kind == webRTCFrameHeader && event.channel == "api:1" {
						headerID = message.ID
						if headerID == requestID {
							progress("connecting", "webrtc_livestream", message.StatusCode, 0)
							if message.StatusCode != http.StatusOK {
								c.invalidateWebRTCAuth(message.StatusCode)
								return webRTCFailure("webrtc_livestream", message.StatusCode, "Protect rejected the WebRTC livestream")
							}
						}
						if headerID == secondID {
							progress("connecting", "webrtc_second_livestream", message.StatusCode, 0)
							if message.StatusCode == http.StatusUnauthorized || message.StatusCode == http.StatusForbidden {
								c.invalidateWebRTCAuth(message.StatusCode)
								return webRTCFailure("webrtc_livestream", message.StatusCode, "Protect sign-in is required")
							}
							if message.StatusCode != http.StatusOK {
								secondDone = true
							}
						}
						if headerID == talkbackID {
							progress("connecting", "webrtc_talkback", message.StatusCode, 0)
							if message.StatusCode < 100 || message.StatusCode > 599 {
								return webRTCFailure("webrtc_talkback", 0, "invalid WebRTC talkback response")
							}
							if message.StatusCode == http.StatusUnauthorized || message.StatusCode == http.StatusForbidden {
								c.invalidateWebRTCAuth(message.StatusCode)
								return webRTCFailure("webrtc_talkback", message.StatusCode, "Protect sign-in is required")
							}
							talkbackResponded = true
						}
					}
					if frame.kind == webRTCFrameBody && event.channel == "api:1" && headerID == requestID && message.MSID != "" {
						if len(message.MSID) > 256 {
							return webRTCFailure("webrtc_livestream", 0, "invalid WebRTC stream identifier")
						}
						streamID = message.MSID
					}
					if frame.kind == webRTCFrameBody && event.channel == "api:1" && headerID == secondID && message.MSID != "" {
						if len(message.MSID) > 256 {
							return webRTCFailure("webrtc_livestream", 0, "invalid WebRTC stream identifier")
						}
						secondStreamID, secondDone = message.MSID, true
					}
					if frame.kind == webRTCFrameBody && event.channel == "ws:/api/ws/webrtc/signaling" && message.Type == "offer" {
						if message.Offer == "" || pendingOffer != "" && !answered || len(followups) >= 4 {
							return &TalkbackSetupError{Stage: "webrtc_offer", ReasonCode: "unexpected_offer", detail: errors.New("unexpected WebRTC media offer")}
						}
						if answered {
							followups = append(followups, message.Offer)
						} else {
							pendingOffer = message.Offer
						}
					}
					return nil
				})
				if err != nil {
					var setup *TalkbackSetupError
					if errors.As(err, &setup) {
						return err
					}
					return channelFailure("invalid_frame", webRTCChannelName(event.channel), webRTCMessageFormat(event.data))
				}
			}
			if apiOpen && signalingOpen && !requested {
				if err := sendWebRTCRequest(apiChannel, requestID, livePath); err != nil {
					return webRTCFailure("webrtc_livestream", 0, "unable to request the WebRTC stream")
				}
				requested = true
				stage = "webrtc_livestream"
				progress("connecting", "webrtc_livestream", 0, 0)
			}
			if streamID != "" && pendingOffer != "" && !answered {
				var failure string
				trackSender, failure = answerWebRTCOffer(api, peer, signaling, track, streamID, pendingOffer, false)
				if failure != "" {
					return &TalkbackSetupError{Stage: "webrtc_offer", ReasonCode: failure, detail: errors.New("unable to negotiate the selected WebRTC audio track")}
				}
				answered = true
				stage = "webrtc_offer"
				progress("connecting", "webrtc_offer", 0, 0)
			}
			if answered && !secondRequested {
				if err := sendWebRTCRequest(apiChannel, secondID, secondPath); err != nil {
					return webRTCFailure("webrtc_livestream", 0, "unable to request the second WebRTC stream")
				}
				secondRequested = true
				secondWait = time.After(3 * time.Second)
			}
			if len(followups) > 0 && (talkbackStream != "" || talkbackBodySeen || bodyExpired) {
				for _, offer := range followups {
					sender, failure := answerWebRTCOffer(api, peer, signaling, track, talkbackStream, offer, true)
					if failure != "" {
						progress("connecting", "webrtc_followup_failed", 0, 0)
						continue
					}
					if sender != nil {
						go drainWebRTCRTCP(sender)
						followupAnswered = true
						progress("connecting", "webrtc_talkback_track_assigned", 0, 0)
					}
				}
				followups = nil
			}
			if answered && secondDone && !talkbackRequested {
				msID := streamID
				if secondStreamID != "" {
					msID = secondStreamID
				}
				path := webRTCRequestPath("/proxy/protect/api/tcp/talkback", url.Values{
					"camera": {deviceID}, "msId": {msID}, "source": {"ucore"},
				})
				if err := sendWebRTCRequest(apiChannel, talkbackID, path); err != nil {
					return webRTCFailure("webrtc_talkback", 0, "unable to request WebRTC talkback")
				}
				talkbackRequested = true
				stage = "webrtc_talkback"
				progress("connecting", "webrtc_talkback", 0, 0)
			}
		}
	}
	if talkbackStream != "" && !followupAnswered {
		progress("connecting", "webrtc_talkback_track_unassigned", 0, 0)
	}
	select {
	case <-ctx.Done():
		return webRTCFailure("webrtc_audio", 0, "WebRTC audio binding timed out or was canceled")
	case <-track.bound:
	}
	go drainWebRTCRTCP(trackSender)
	progress("transport_ready", "webrtc_audio", 0, 0)
	return sendWebRTCPackets(ctx, peer, track, frames, progress)
}

func drainWebRTCRTCP(sender *webrtc.RTPSender) {
	buffer := make([]byte, 1500)
	for {
		if _, _, err := sender.Read(buffer); err != nil {
			return
		}
	}
}

func webRTCChannelName(channel string) string {
	switch channel {
	case "api:1":
		return "api"
	case "ws:/api/ws/webrtc/signaling":
		return "signaling"
	default:
		return "peer"
	}
}

func webRTCMessageFormat(data []byte) string {
	if json.Valid(data) {
		return "raw_json"
	}
	if len(data) > 0 && (data[0] == webRTCFrameHeader || data[0] == webRTCFrameBody) {
		return "framed"
	}
	return "other"
}

func waitWebRTCFlush(channel *webrtc.DataChannel) error {
	deadline := time.NewTimer(500 * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for channel.BufferedAmount() != 0 {
		select {
		case <-deadline.C:
			return errors.New("WebRTC signaling cleanup timed out")
		case <-ticker.C:
		}
	}
	return nil
}

func (c *Client) invalidateWebRTCAuth(status int) {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		c.mu.Lock()
		c.loggedIn = false
		c.mu.Unlock()
	}
}

func sendWebRTCRequest(channel *webrtc.DataChannel, id, path string) error {
	request := struct {
		ID      string         `json:"id"`
		Type    string         `json:"type"`
		Path    string         `json:"path"`
		Method  string         `json:"method"`
		Headers map[string]int `json:"headers"`
	}{id, "httpRequest", path, "GET", map[string]int{"content-length": 0}}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err := sendWebRTCFrame(channel, webRTCFrameHeader, webRTCFormatJSON, data); err != nil {
		return err
	}
	return sendWebRTCFrame(channel, webRTCFrameBody, webRTCFormatBytes, nil)
}

func sendWebRTCFrame(channel *webrtc.DataChannel, kind, format byte, data []byte) error {
	frame, err := encodeWebRTCFrame(kind, format, data)
	if err != nil {
		return err
	}
	return channel.Send(frame)
}

func sendWebRTCSignal(channel *webrtc.DataChannel, body any) error {
	if err := sendWebRTCFrame(channel, webRTCFrameHeader, webRTCFormatJSON, []byte(`{"type":"message"}`)); err != nil {
		return err
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return sendWebRTCFrame(channel, webRTCFrameBody, webRTCFormatText, data)
}

func answerWebRTCOffer(api *webrtc.API, peer *webrtc.PeerConnection, signaling *webrtc.DataChannel,
	track *webRTCTrack, streamID, offer string, optional bool,
) (*webrtc.RTPSender, string) {
	var description sdp.SessionDescription
	if err := description.Unmarshal([]byte(offer)); err != nil {
		return nil, "invalid_sdp"
	}
	mid := ""
	for _, section := range description.MediaDescriptions {
		if section.MediaName.Media != "audio" {
			continue
		}
		var sectionMID string
		matches := false
		for _, attribute := range section.Attributes {
			if attribute.Key == "mid" {
				sectionMID = attribute.Value
			}
			if attribute.Key == "msid" && webRTCTrackMatches(streamID, attribute.Value) {
				matches = true
			}
		}
		if matches {
			if mid != "" || sectionMID == "" {
				return nil, "ambiguous_track"
			}
			mid = sectionMID
		}
	}
	if mid == "" && !optional {
		return nil, "track_not_found"
	}
	if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return nil, "remote_description"
	}
	var sender *webrtc.RTPSender
	if mid != "" {
		var selected *webrtc.RTPTransceiver
		for _, transceiver := range peer.GetTransceivers() {
			if transceiver.Mid() == mid && transceiver.Kind() == webrtc.RTPCodecTypeAudio {
				selected = transceiver
				break
			}
		}
		if selected == nil || selected.Sender() != nil {
			return nil, "sender_unavailable"
		}
		var err error
		sender, err = api.NewRTPSender(track, peer.SCTP().Transport())
		if err != nil {
			return nil, "sender_creation"
		}
		if err := selected.SetSender(sender, track); err != nil {
			sender.Stop()
			return nil, "sender_assignment"
		}
	}
	answer, err := peer.CreateAnswer(nil)
	if err != nil {
		return nil, "answer_creation"
	}
	if err := peer.SetLocalDescription(answer); err != nil {
		return nil, "local_description"
	}
	if err := sendWebRTCSignal(signaling, answer); err != nil {
		return nil, "answer_send"
	}
	return sender, ""
}

func sendWebRTCPackets(ctx context.Context, peer *webrtc.PeerConnection, track *webRTCTrack, frames [][]byte,
	progress func(string, string, int, int),
) error {
	start := time.Now()
	var drift time.Duration
	var lastWrite time.Time
	driftLimit := maxOpusSchedulingDrift + time.Duration(max(0, len(frames)-110))*10*time.Millisecond
	for i, frame := range frames {
		deadline := start.Add(time.Duration(i) * audio.OpusFrameDuration)
		if !lastWrite.IsZero() && deadline.Before(lastWrite.Add(audio.OpusFrameDuration)) {
			shift := lastWrite.Add(audio.OpusFrameDuration).Sub(deadline)
			start, deadline, drift = start.Add(shift), deadline.Add(shift), drift+shift
		}
		if err := waitUntil(ctx, deadline); err != nil {
			return err
		}
		if state := peer.ConnectionState(); state == webrtc.PeerConnectionStateDisconnected ||
			state == webrtc.PeerConnectionStateConnecting {
			progress("connecting", "webrtc_reconnecting", 0, i)
			grace := min(webRTCPeerReconnectGrace, driftLimit-drift)
			disconnectedAt, err := waitWebRTCPeerReconnect(ctx, peer.ConnectionState, grace)
			if err != nil {
				return err
			}
			pause := time.Since(disconnectedAt)
			start, deadline, drift = start.Add(pause), deadline.Add(pause), drift+pause
		}
		if late := time.Since(deadline); late > audio.OpusFrameDuration {
			if late > 250*time.Millisecond {
				return errors.New("WebRTC audio test stopped after a scheduling hitch")
			}
			start, drift = start.Add(late), drift+late
		}
		if drift > driftLimit {
			return errors.New("WebRTC audio test stopped after excessive scheduling drift")
		}
		if state := peer.ConnectionState(); state != webrtc.PeerConnectionStateConnected {
			return fmt.Errorf("WebRTC audio peer connection is %s", state)
		}

		if err := track.WriteSample(media.Sample{Data: frame, Duration: audio.OpusFrameDuration}); err != nil {
			return errors.New("WebRTC audio transmission interrupted")
		}
		lastWrite = time.Now()
		progress("sending", "", 0, i+1)
	}
	progress("draining", "", 0, len(frames))
	return waitUntil(ctx, lastWrite.Add(300*time.Millisecond))
}

func waitWebRTCPeerReconnect(ctx context.Context, state func() webrtc.PeerConnectionState, grace time.Duration) (time.Time, error) {
	disconnectedAt := time.Now()
	deadline := disconnectedAt.Add(grace)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		switch current := state(); current {
		case webrtc.PeerConnectionStateConnected:
			return disconnectedAt, nil
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			return time.Time{}, fmt.Errorf("WebRTC audio peer connection is %s", current)
		}
		if !time.Now().Before(deadline) {
			return time.Time{}, fmt.Errorf("WebRTC audio peer connection did not recover from %s within %s",
				state(), grace)
		}
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
