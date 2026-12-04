package protect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/coder/websocket"
)

func (d Device) CanTestTone() bool {
	return d.Resource == "speakers" && d.Type == "AI Horn Speaker" &&
		d.IsAdopted != nil && *d.IsAdopted && (d.HasSpeaker == nil || *d.HasSpeaker)
}

func (c *Client) TestTone(ctx context.Context, deviceID string, frames [][]byte) error {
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
	endpoint := *c.base
	endpoint.Scheme, endpoint.Path = "wss", "/proxy/protect/ws/talkback"
	endpoint.RawQuery = url.Values{"speaker": {deviceID}}.Encode()
	headers := http.Header{"Origin": {c.base.String()}}
	if c.csrf != "" {
		headers.Set("X-CSRF-Token", c.csrf)
	}
	c.mu.Unlock()
	dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	conn, response, err := websocket.Dial(dialCtx, endpoint.String(), &websocket.DialOptions{
		HTTPClient: c.http, HTTPHeader: headers, CompressionMode: websocket.CompressionDisabled,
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
	stopClosing := context.AfterFunc(ctx, func() { conn.CloseNow() })
	defer stopClosing()
	readCtx := conn.CloseRead(ctx)
	if err := waitUntil(readCtx, time.Now().Add(400*time.Millisecond)); err != nil {
		return err
	}
	start := time.Now()
	var drift time.Duration
	for i, frame := range frames {
		deadline := start.Add(time.Duration(int64(i)*audio.FrameSamples) * time.Second / audio.SampleRate)
		if err := waitUntil(readCtx, deadline); err != nil {
			return err
		}
		// Shift the remaining deadlines after a hitch instead of bursting catch-up frames.
		if late := time.Since(deadline); late > 20*time.Millisecond {
			drift += late
			if drift > 250*time.Millisecond {
				return fmt.Errorf("audio test stopped because scheduling drift reached %s; retry on an idle host", drift.Round(time.Millisecond))
			}
			start = start.Add(late)
		}
		writeCtx, cancel := context.WithTimeout(readCtx, 100*time.Millisecond)
		err := conn.Write(writeCtx, websocket.MessageBinary, frame)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("Protect horn audio stream interrupted")
		}
	}
	end := start.Add(time.Duration(int64(len(frames))*audio.FrameSamples)*time.Second/audio.SampleRate + 300*time.Millisecond)
	if err := waitUntil(readCtx, end); err != nil {
		return err
	}
	closeErr := conn.Close(websocket.StatusNormalClosure, "test complete")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if closeErr != nil {
		return errors.New("Protect audio session did not close cleanly")
	}
	return nil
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
