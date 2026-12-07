package protect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/coder/websocket"
)

func (d Device) CanTestTone() bool {
	return d.Resource == "speakers" && d.Type == "AI Horn Speaker" &&
		d.IsAdopted != nil && *d.IsAdopted && (d.HasSpeaker == nil || *d.HasSpeaker)
}

type ToneProgress struct {
	Phase      string
	FramesSent int
	Total      int
}

type TalkbackClosedError struct {
	Code int
}

func (e *TalkbackClosedError) Error() string {
	if e.Code < 0 || e.Code == int(websocket.StatusNoStatusRcvd) {
		return "Protect horn audio stream closed unexpectedly without a WebSocket close code"
	}
	if e.Code == 4403 {
		return "Protect horn audio stream closed unexpectedly (WebSocket code 4403); check the account's speaker live/talkback permissions"
	}
	return fmt.Sprintf("Protect horn audio stream closed unexpectedly (WebSocket code %d)", e.Code)
}

func (c *Client) TestTone(ctx context.Context, deviceID string, frames [][]byte, report func(ToneProgress)) error {
	// Encode and validate before opening the WebSocket: opening it arms the horn.
	validated, err := audio.Frames(bytes.Join(frames, nil))
	if err != nil {
		return err
	}
	frames = validated
	c.mu.Lock()
	if !c.loggedIn || c.mfaRequired {
		c.mu.Unlock()
		return errors.New("sign in to Protect before starting an audio test")
	}
	hasSession := false
	for _, cookie := range c.http.Jar.Cookies(c.base) {
		if cookie.Name == "TOKEN" && cookie.Value != "" {
			hasSession = true
			break
		}
	}
	if !hasSession {
		c.loggedIn = false
		c.mu.Unlock()
		return errors.New("Protect session cookie is unavailable; sign in again before testing audio")
	}
	token, err := c.talkbackToken(ctx)
	if err != nil {
		c.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	endpoint := *c.base
	endpoint.Scheme, endpoint.Path = "wss", "/proxy/protect/ws/talkback"
	endpoint.RawQuery = url.Values{"speaker": {deviceID}, "token": {token}}.Encode()
	headers := http.Header{
		"Origin":  {c.base.String()},
		"Cookie":  {(&http.Cookie{Name: "TOKEN", Value: token}).String()},
		"X-Token": {token},
	}
	// Keep TLS and redirect policy without REST cookies, CSRF or whole-request timeout.
	streamClient := *c.http
	streamClient.Timeout = 0
	streamClient.Jar = nil
	c.mu.Unlock()
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, response, err := websocket.Dial(dialCtx, endpoint.String(), &websocket.DialOptions{
		HTTPClient: &streamClient, HTTPHeader: headers, CompressionMode: websocket.CompressionDisabled,
	})
	cancel()
	if err != nil {
		if response != nil && (response.StatusCode == 401 || response.StatusCode == 403) {
			c.mu.Lock()
			c.loggedIn = false
			c.mu.Unlock()
			return errors.New("Protect refused the audio session; sign in again and retry explicitly")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("unable to open the Protect horn audio session; check permissions, firmware and connectivity")
	}
	defer conn.CloseNow()
	update := func(phase string, sent int) {
		if report != nil {
			report(ToneProgress{Phase: phase, FramesSent: sent, Total: len(frames)})
		}
	}
	update("arming", 0)
	stopClosing := context.AfterFunc(ctx, func() { conn.CloseNow() })
	defer stopClosing()
	readCtx, cancelRead := context.WithCancel(ctx)
	defer cancelRead()
	readError := make(chan error, 1)
	readDone := make(chan struct{})
	var closing atomic.Bool
	go func() {
		defer close(readDone)
		_, _, err := conn.Reader(readCtx)
		if err == nil {
			readError <- errors.New("Protect sent an unexpected audio-session message")
			cancelRead()
			return
		}
		if !closing.Load() && readCtx.Err() == nil {
			readError <- &TalkbackClosedError{Code: int(websocket.CloseStatus(err))}
			cancelRead()
		}
	}()
	streamErr := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case err := <-readError:
			return err
		default:
			return err
		}
	}
	if err := waitUntil(readCtx, time.Now().Add(400*time.Millisecond)); err != nil {
		return streamErr(err)
	}
	sent := 0
	end, err := sendFrames(readCtx, frames, func(ctx context.Context, frame []byte) error {
		if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
			return err
		}
		sent++
		update("sending", sent)
		return nil
	})
	if err != nil {
		return streamErr(err)
	}
	update("draining", sent)
	if err := waitUntil(readCtx, end.Add(300*time.Millisecond)); err != nil {
		return streamErr(err)
	}
	closing.Store(true)
	// Terminate the transport without a close handshake: a peer may withhold
	// message payload bytes while the library drains frames during Close.
	closeErr := closeAudioSession(conn)
	<-readDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case err := <-readError:
		return err
	default:
	}
	if closeErr != nil {
		return errors.New("Protect audio session did not close")
	}
	return nil
}

// Caller holds c.mu. Mint per explicit attempt; never replay a failed stream.
func (c *Client) talkbackToken(ctx context.Context) (string, error) {
	for _, step := range []struct {
		method string
		path   string
		limit  int64
	}{
		{http.MethodGet, "/proxy/protect/api/bootstrap", 4 << 20},
		{http.MethodPost, "/proxy/protect/api/auth/token", 16 << 10},
	} {
		response, err := c.request(ctx, step.method, step.path, nil)
		if err != nil {
			return "", fmt.Errorf("Protect audio authorization: %w", err)
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
				c.loggedIn = false
				return "", errors.New("Protect refused audio authorization; sign in again and retry explicitly")
			}
			return "", fmt.Errorf("Protect audio authorization returned HTTP %d; check permissions and firmware compatibility", response.StatusCode)
		}
		limited := io.LimitReader(response.Body, step.limit+1)
		if step.method == http.MethodGet {
			n, err := io.Copy(io.Discard, limited)
			response.Body.Close()
			if err != nil || n > step.limit {
				return "", errors.New("unable to read bounded Protect audio authorization bootstrap")
			}
			continue
		}
		body, err := io.ReadAll(limited)
		response.Body.Close()
		if err != nil || int64(len(body)) > step.limit {
			return "", errors.New("unable to read bounded Protect audio token response")
		}
		var data struct {
			Token string `json:"token"`
		}
		if json.Unmarshal(body, &data) != nil || data.Token == "" || len(data.Token) > 8192 ||
			(&http.Cookie{Name: "TOKEN", Value: data.Token}).Valid() != nil {
			return "", errors.New("Protect returned an invalid audio token")
		}
		return data.Token, nil
	}
	return "", errors.New("Protect audio authorization did not return a token")
}

func closeAudioSession(conn *websocket.Conn) error {
	return conn.CloseNow()
}

func sendFrames(ctx context.Context, frames [][]byte, write func(context.Context, []byte) error) (time.Time, error) {
	start := time.Now()
	var drift time.Duration
	var lastComplete time.Time
	interval := time.Second * audio.FrameSamples / audio.SampleRate
	driftLimit := 250*time.Millisecond + time.Duration(max(0, len(frames)-53))*10*time.Millisecond
	for i, frame := range frames {
		deadline := start.Add(time.Duration(int64(i)*audio.FrameSamples) * time.Second / audio.SampleRate)
		if !lastComplete.IsZero() && deadline.Before(lastComplete.Add(interval)) {
			shift := lastComplete.Add(interval).Sub(deadline)
			start = start.Add(shift)
			deadline = deadline.Add(shift)
			drift += shift
		}
		if err := waitUntil(ctx, deadline); err != nil {
			return time.Time{}, err
		}
		// Shift the remaining deadlines after a hitch instead of bursting catch-up frames.
		if late := time.Since(deadline); late > 20*time.Millisecond {
			if late > 250*time.Millisecond {
				return time.Time{}, fmt.Errorf("audio test stopped because a scheduling hitch reached %s; retry on an idle host", late.Round(time.Millisecond))
			}
			drift += late
			start = start.Add(late)
		}
		if drift > driftLimit {
			return time.Time{}, fmt.Errorf("audio test stopped because scheduling drift reached %s; retry on an idle host", drift.Round(time.Millisecond))
		}
		writeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		err := write(writeCtx, frame)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return time.Time{}, ctx.Err()
			}
			return time.Time{}, errors.New("Protect horn audio stream interrupted")
		}
		lastComplete = time.Now()
	}
	return lastComplete.Add(interval), nil
}

func waitUntil(ctx context.Context, deadline time.Time) error {
	if time.Until(deadline) <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
