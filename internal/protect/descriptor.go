package protect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type TalkbackDescriptor struct {
	TypeFmt       string `json:"typeFmt"`
	TypeIn        string `json:"typeIn"`
	BindPort      *int   `json:"bindPort"`
	SamplingRate  *int   `json:"samplingRate"`
	Channels      *int   `json:"channels"`
	BitsPerSample *int   `json:"bitsPerSample"`
}

type TalkbackDescriptorError struct {
	HTTPStatus int
	detail     error
}

func (e *TalkbackDescriptorError) Error() string {
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("Protect talkback descriptor returned HTTP %d: %s", e.HTTPStatus, e.detail)
	}
	return fmt.Sprintf("Protect talkback descriptor request failed: %s", e.detail)
}

func (e *TalkbackDescriptorError) Unwrap() error { return e.detail }

func (c *Client) ReadTalkbackDescriptor(ctx context.Context, deviceID string) (*TalkbackDescriptor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := 0
	fail := func(detail error) (*TalkbackDescriptor, error) {
		if ctx.Err() != nil {
			detail = ctx.Err()
		}
		return nil, &TalkbackDescriptorError{HTTPStatus: status, detail: detail}
	}
	if deviceID == "" || len(deviceID) > 256 || strings.ContainsAny(deviceID, `/\`) || deviceID == "." || deviceID == ".." {
		return fail(errors.New("select a valid discovered horn"))
	}
	if !c.loggedIn {
		return fail(errors.New("sign in to Protect before checking the audio format"))
	}
	response, err := c.request(ctx, http.MethodGet, "/proxy/protect/api/talkback/speaker/"+deviceID, nil)
	if err != nil {
		return fail(err)
	}
	defer response.Body.Close()
	status = response.StatusCode
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		c.loggedIn = false
		return fail(errors.New("sign in again and check the account's speaker permissions"))
	}
	if status == http.StatusNotFound {
		return fail(errors.New("endpoint or device unavailable; firmware support is not established"))
	}
	if status != http.StatusOK {
		return fail(errors.New("unable to read the audio format; check permissions and firmware compatibility"))
	}
	const maxDescriptorBytes = 16 << 10
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDescriptorBytes+1))
	if err != nil {
		return fail(errors.New("unable to read the audio-format response"))
	}
	if len(body) > maxDescriptorBytes {
		return fail(errors.New("audio-format response exceeds the 16 KiB limit"))
	}
	var descriptor *TalkbackDescriptor
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&descriptor); err != nil || descriptor == nil {
		return fail(errors.New("invalid audio-format document"))
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return fail(errors.New("audio-format document contains trailing data"))
	}
	if (descriptor.TypeFmt == "" && descriptor.TypeIn == "" && descriptor.SamplingRate == nil &&
		descriptor.Channels == nil && descriptor.BindPort == nil && descriptor.BitsPerSample == nil) ||
		!descriptorLabel(descriptor.TypeFmt) || !descriptorLabel(descriptor.TypeIn) ||
		(descriptor.SamplingRate != nil && *descriptor.SamplingRate <= 0) ||
		(descriptor.Channels != nil && *descriptor.Channels <= 0) ||
		(descriptor.BindPort != nil && (*descriptor.BindPort < 1 || *descriptor.BindPort > 65535)) ||
		(descriptor.BitsPerSample != nil && (*descriptor.BitsPerSample < 1 || *descriptor.BitsPerSample > 64)) {
		return fail(errors.New("audio-format document has missing or invalid fields"))
	}
	return descriptor, nil
}

func descriptorLabel(value string) bool {
	return len(value) <= 32 && !strings.ContainsFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	})
}
