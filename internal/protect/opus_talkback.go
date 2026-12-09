package protect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

const maxOpusEndpointBytes = 16 << 10
const maxOpusSchedulingDrift = 2 * time.Second

func (c *Client) TestOpusTone(ctx context.Context, deviceID, deviceHost string, frames [][]byte, report func(ToneProgress)) error {
	if err := validateOpusFrames(frames); err != nil {
		return err
	}
	if deviceID == "" || len(deviceID) > 256 || deviceHost == "" {
		return errors.New("select a valid discovered horn")
	}
	expectedHost, err := netip.ParseAddr(deviceHost)
	if err != nil || expectedHost.IsMulticast() || expectedHost.IsUnspecified() {
		return errors.New("the selected horn has no valid network address for Opus RTP")
	}
	expectedHost = expectedHost.Unmap()
	state, err := newRTPState()
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn || c.mfaRequired {
		return errors.New("sign in to Protect before starting an audio test")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	query := url.Values{"camera": {deviceID}, "source": {"ucore"}}
	response, err := c.requestWithQuery(ctx, http.MethodGet, "/proxy/protect/api/tcp/talkback", query, nil)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return &TalkbackSetupError{Stage: "opus_endpoint", detail: err}
	}
	if report != nil {
		report(ToneProgress{Phase: "connecting", Total: len(frames), Stage: "opus_endpoint", HTTPStatus: response.StatusCode})
	}
	if response.StatusCode != http.StatusOK {
		status := response.StatusCode
		response.Body.Close()
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			c.loggedIn = false
			return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: status,
				detail: errors.New("sign in again and retry explicitly")}
		}
		return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: status,
			detail: errors.New("check permissions and firmware compatibility")}
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxOpusEndpointBytes+1))
	response.Body.Close()
	if err != nil || len(body) > maxOpusEndpointBytes {
		return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: response.StatusCode,
			detail: errors.New("unable to read the bounded Opus endpoint response")}
	}
	var data struct {
		AudioRemoteTrackURL string `json:"audioRemoteTrackUrl"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&data); err != nil {
		return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: response.StatusCode,
			detail: errors.New("invalid Opus endpoint response")}
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: response.StatusCode,
			detail: errors.New("invalid Opus endpoint response")}
	}
	target, port, err := parseOpusTarget(data.AudioRemoteTrackURL, expectedHost)
	if err != nil {
		return &TalkbackSetupError{Stage: "opus_endpoint", HTTPStatus: response.StatusCode, detail: err}
	}

	remote := &net.UDPAddr{IP: target.AsSlice(), Port: port}
	conn, err := net.DialUDP("udp", nil, remote)
	if err != nil {
		return errors.New("unable to configure the direct Opus audio transport")
	}
	defer conn.Close()
	if report != nil {
		report(ToneProgress{Phase: "transport_ready", Total: len(frames)})
	}

	start := time.Now()
	var drift time.Duration
	var lastWrite time.Time
	sent := 0
	for i, frame := range frames {
		deadline := start.Add(time.Duration(i) * 20 * time.Millisecond)
		if !lastWrite.IsZero() && deadline.Before(lastWrite.Add(20*time.Millisecond)) {
			shift := lastWrite.Add(20 * time.Millisecond).Sub(deadline)
			start = start.Add(shift)
			deadline = deadline.Add(shift)
			drift += shift
		}
		if err := waitUntil(ctx, deadline); err != nil {
			return err
		}
		if late := time.Since(deadline); late > 20*time.Millisecond {
			if late > 250*time.Millisecond {
				return errors.New("Opus audio test stopped after a scheduling hitch")
			}
			drift += late
			start = start.Add(late)
		}
		if drift > maxOpusSchedulingDrift {
			return errors.New("Opus audio test stopped after excessive scheduling drift")
		}

		duration, _ := opusPacketDuration(frame)
		packet := state.packet(frame)
		if err := conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			return errors.New("unable to set the bounded Opus RTP write deadline")
		}
		n, err := conn.Write(packet)
		if err != nil || n != len(packet) {
			return errors.New("Opus RTP transmission interrupted")
		}
		state.sequence++
		state.timestamp += duration
		sent++
		lastWrite = time.Now()
		if report != nil {
			report(ToneProgress{Phase: "sending", FramesSent: sent, Total: len(frames)})
		}
	}

	if report != nil {
		report(ToneProgress{Phase: "draining", FramesSent: sent, Total: len(frames)})
	}
	if err := waitUntil(ctx, lastWrite.Add(300*time.Millisecond)); err != nil {
		return err
	}
	return nil
}

func parseOpusTarget(raw string, expected netip.Addr) (netip.Addr, int, error) {
	invalid := errors.New("Protect did not return a valid RTP destination for the selected horn")
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "rtp" || parsed.User != nil || parsed.Host == "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return netip.Addr{}, 0, invalid
	}
	actual, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		return netip.Addr{}, 0, invalid
	}
	actual = actual.Unmap()
	if actual != expected || actual.IsMulticast() || actual.IsUnspecified() {
		return netip.Addr{}, 0, invalid
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return netip.Addr{}, 0, invalid
	}
	return actual, port, nil
}
