package web

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/coder/websocket"
	goopus "github.com/tphakala/go-opus/opus"
)

type toneMonitorEvent struct {
	kind   string
	packet []byte
}

type toneListener struct {
	deviceID string
	events   chan toneMonitorEvent
	overflow chan struct{}
}

// publishToneMonitor is called with s.mu held; a slow listener cannot block audio.
func (s *server) publishToneMonitor(deviceID string, event toneMonitorEvent) {
	for listener := range s.toneListeners {
		if listener.deviceID != deviceID {
			continue
		}
		select {
		case <-listener.overflow:
		case listener.events <- event:
		default:
			close(listener.overflow)
		}
	}
}

func (s *server) serveToneMonitor(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		http.Error(w, "Sign in required.", http.StatusUnauthorized)
		return
	}
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer socket.CloseNow()
	socket.SetReadLimit(1024)
	setup, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	kind, data, err := socket.Read(setup)
	cancel()
	if err != nil {
		return
	}
	var selection struct {
		DeviceID string `json:"device_id"`
	}
	if kind != websocket.MessageText || json.Unmarshal(data, &selection) != nil ||
		selection.DeviceID == "" || len(selection.DeviceID) > 256 {
		socket.Close(websocket.StatusPolicyViolation, "Invalid monitor selection")
		return
	}
	listener := &toneListener{deviceID: selection.DeviceID, events: make(chan toneMonitorEvent, 50), overflow: make(chan struct{})}
	s.mu.Lock()
	eligible := false
	for _, device := range s.devices {
		if device.ID == selection.DeviceID && device.CanTestTone() {
			eligible = true
			break
		}
	}
	if !eligible || !s.discovered || !s.signedIn || len(s.toneListeners) >= 4 {
		s.mu.Unlock()
		socket.Close(websocket.StatusPolicyViolation, "Monitor unavailable")
		return
	}
	if s.toneListeners == nil {
		s.toneListeners = make(map[*toneListener]struct{})
	}
	s.toneListeners[listener] = struct{}{}
	var previous [][]byte
	if operation := s.tone; operation != nil && operation.deviceID == selection.DeviceID && operation.packets != nil {
		previous = append(previous, operation.packets[:min(operation.framesSent, len(operation.packets))]...)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.toneListeners, listener)
		s.mu.Unlock()
	}()

	decoder, err := goopus.NewDecoder(audio.SampleRate, 1)
	if err != nil {
		s.logger.Warn("tone monitor decoder initialization failed", "error", err)
		socket.Close(websocket.StatusInternalError, "Monitor decoder unavailable")
		return
	}
	pcm := make([]int16, audio.OpusFrameSamples)
	decode := func(packet []byte) error {
		n, err := decoder.Decode(packet, pcm)
		if err != nil || n != len(pcm) {
			return errors.New("invalid monitor audio packet")
		}
		return nil
	}
	for _, packet := range previous {
		if err := decode(packet); err != nil {
			s.logger.Warn("tone monitor decoder failed", "error", err)
			socket.Close(websocket.StatusInternalError, "Monitor decoding failed")
			return
		}
	}
	ctx := socket.CloseRead(r.Context())
	write := func(kind websocket.MessageType, payload []byte) error {
		writeCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		return socket.Write(writeCtx, kind, payload)
	}
	if err := write(websocket.MessageText, []byte(`{"type":"ready"}`)); err != nil {
		return
	}
	authCheck := time.NewTicker(time.Second)
	defer authCheck.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-authCheck.C:
			if _, valid := s.sessions.Lookup(cookie.Value); !valid {
				socket.Close(websocket.StatusPolicyViolation, "Session expired")
				return
			}
		case <-listener.overflow:
			socket.Close(websocket.StatusPolicyViolation, "Monitor could not keep up")
			return
		case event := <-listener.events:
			switch event.kind {
			case "start":
				decoder, err = goopus.NewDecoder(audio.SampleRate, 1)
				if err != nil {
					s.logger.Warn("tone monitor decoder initialization failed", "error", err)
					socket.Close(websocket.StatusInternalError, "Monitor decoder unavailable")
					return
				}
			case "end":
				if err := write(websocket.MessageText, []byte(`{"type":"end"}`)); err != nil {
					return
				}
			case "packet":
				if _, valid := s.sessions.Lookup(cookie.Value); !valid {
					socket.Close(websocket.StatusPolicyViolation, "Session expired")
					return
				}
				if err := decode(event.packet); err != nil {
					s.logger.Warn("tone monitor decoder failed", "error", err)
					socket.Close(websocket.StatusInternalError, "Monitor decoding failed")
					return
				}
				payload := make([]byte, len(pcm)*2)
				for i, sample := range pcm {
					binary.LittleEndian.PutUint16(payload[i*2:], uint16(sample))
				}
				if err := write(websocket.MessageBinary, payload); err != nil {
					return
				}
			}
		}
	}
}
