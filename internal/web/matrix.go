package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/protect"
)

type matrixCase struct {
	Codec              string                              `json:"codec"`
	Transport          string                              `json:"transport"`
	Number             int                                 `json:"case"`
	Bitrate            int                                 `json:"bitrate,omitempty"`
	StartupBuffer      bool                                `json:"startup_buffer"`
	InitialWaitMS      int                                 `json:"initial_wait_ms"`
	Outcome            string                              `json:"outcome"`
	Reason             string                              `json:"reason,omitempty"`
	StartedAt          *time.Time                          `json:"started_at"`
	ElapsedMS          int64                               `json:"elapsed_ms"`
	OpenedMS           *int64                              `json:"opened_ms"`
	FirstWriteMS       *int64                              `json:"first_write_ms"`
	AfterOpenMS        *int64                              `json:"after_open_ms"`
	FramesSent         int                                 `json:"frames_sent"`
	TotalFrames        int                                 `json:"total_frames"`
	PacketsSent        int                                 `json:"opus_packets_sent,omitempty"`
	TotalPackets       int                                 `json:"total_opus_packets,omitempty"`
	AuthMode           string                              `json:"auth_mode,omitempty"`
	BootstrapStatus    int                                 `json:"bootstrap_http_status"`
	TokenStatus        int                                 `json:"token_http_status"`
	SetupStage         string                              `json:"setup_stage,omitempty"`
	SetupStatus        int                                 `json:"setup_http_status"`
	WebRTCStage        string                              `json:"webrtc_stage,omitempty"`
	WebRTCBootstrap    int                                 `json:"webrtc_bootstrap_http_status,omitempty"`
	WebRTCLivestream   int                                 `json:"webrtc_livestream_http_status,omitempty"`
	WebRTCTalkback     int                                 `json:"webrtc_talkback_http_status,omitempty"`
	WebRTCCleanupError bool                                `json:"webrtc_cleanup_failed,omitempty"`
	WebRTCConnect      *protect.WebRTCBootstrapDiagnostics `json:"webrtc_connect,omitempty"`
	WebRTCOfferFailure string                              `json:"webrtc_offer_failure,omitempty"`
	WebRTCChannels     *protect.WebRTCChannelDiagnostics   `json:"webrtc_channels,omitempty"`
	CloseStatus        *int                                `json:"close_status"`
	LastPhase          string                              `json:"last_phase"`
	MinWriteIntervalMS *int64                              `json:"min_write_interval_ms"`
	MaxWriteIntervalMS *int64                              `json:"max_write_interval_ms"`
}

type matrixDiagnostics struct {
	ReportVersion    int                         `json:"report_version"`
	CapturedAt       time.Time                   `json:"captured_at"`
	FinishedAt       time.Time                   `json:"finished_at"`
	Outcome          string                      `json:"outcome"`
	Reason           string                      `json:"reason,omitempty"`
	Note             string                      `json:"note"`
	Console          protect.ConsoleInfo         `json:"console"`
	Device           diagnosticDevice            `json:"device"`
	InsecureTLS      bool                        `json:"insecure_tls"`
	Level            int                         `json:"level_percent"`
	Duration         int                         `json:"tone_duration_seconds"`
	SampleRate       int                         `json:"sample_rate"`
	Channels         int                         `json:"channels"`
	RTPClockRate     int                         `json:"rtp_clock_rate"`
	OpusPacketMS     int                         `json:"opus_packet_ms"`
	DescriptorStatus int                         `json:"descriptor_http_status"`
	DescriptorReason string                      `json:"descriptor_reason,omitempty"`
	Descriptor       *protect.TalkbackDescriptor `json:"descriptor"`
	EncodingMS       map[string]int64            `json:"encoding_ms"`
	Cases            []matrixCase                `json:"cases"`
}

func (s *server) beginTone(r *http.Request, cancel context.CancelFunc, options audio.ToneOptions, matrix bool) (*protect.Client, *toneSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.PostForm.Get("connection_generation") != strconv.FormatUint(s.connectionGeneration, 10) {
		return nil, nil, errors.New("connection settings changed; rediscover devices before testing audio")
	}
	deviceID := r.PostForm.Get("device_id")
	eligible := false
	deviceHost := ""
	for _, device := range s.devices {
		if device.ID == deviceID && device.CanTestTone() {
			eligible = true
			deviceHost = device.Host
			break
		}
	}
	if !eligible || !s.discovered || !s.signedIn || s.client == nil || s.mfaRequired {
		return nil, nil, errors.New("sign in and select an adopted AI Horn Speaker from the discovered inventory")
	}
	if matrix {
		host, err := netip.ParseAddr(deviceHost)
		if err != nil || host.IsMulticast() || host.IsUnspecified() {
			return nil, nil, errors.New("the selected horn must have a valid discovered IP address for the Opus RTP case")
		}
	}
	if r.PostForm.Get("confirm_audio") != "yes" {
		return nil, nil, errors.New("confirm that this test will emit sound and that the horn's volume and surroundings are safe")
	}
	s.toneAttempts++
	operation := &toneSession{deviceID: deviceID, cancel: cancel, done: make(chan struct{}),
		phase: "preparing", duration: options.DurationSeconds, level: options.LevelPercent,
		matrix: matrix, attempt: s.toneAttempts, deviceHost: deviceHost, codec: "opus"}
	s.tone = operation
	if matrix {
		s.matrixDeviceID, s.matrixJSON = "", ""
	}
	return s.client, operation, nil
}

func newMatrixCases() []matrixCase {
	cases := make([]matrixCase, 0, 6)
	cases = append(cases, matrixCase{Codec: "opus", Transport: "webrtc", Number: 1, Bitrate: 48000,
		Outcome: "skipped", Reason: "not_reached"})
	for _, bitrate := range []int{64000, 48000} {
		cases = append(cases, matrixCase{Codec: "aac", Transport: "websocket", Number: len(cases) + 1, Bitrate: bitrate,
			Outcome: "skipped", Reason: "not_reached"})
	}
	for _, bitrate := range []int{24000, 48000, 64000} {
		cases = append(cases, matrixCase{Codec: "opus", Transport: "rtp_udp", Number: len(cases) + 1,
			Bitrate: bitrate, Outcome: "skipped", Reason: "not_reached"})
	}
	return cases
}

func (s *server) testMatrix(w http.ResponseWriter, r *http.Request, session auth.Session) {
	level, err := strconv.Atoi(r.PostForm.Get("tone_level"))
	options := audio.ToneOptions{LevelPercent: level, DurationSeconds: 1}
	if err != nil || options.Validate() != nil {
		data := s.data(session)
		data.Error = "Enter a whole-number matrix tone level from 0 to 100 percent."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	if r.PostForm.Get("confirm_opus") != "yes" {
		data := s.data(session)
		data.Error = "Confirm that the Opus case may leave the horn's talkback format set to Opus; no automatic restore is attempted."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	select {
	case s.discoverySlots <- struct{}{}:
		defer func() { <-s.discoverySlots }()
	default:
		data := s.data(session)
		data.Error = "A Protect operation is already running. Wait for it to finish or stop the audio test."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	client, operation, err := s.beginTone(r, cancel, options, true)
	if err != nil {
		data := s.data(session)
		data.Error = err.Error()
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	report := matrixDiagnostics{
		ReportVersion: 8, CapturedAt: time.Now().UTC(), Outcome: "completed",
		Note:  "Six distinct configurations, not retries: Opus/WebRTC first, two AAC WebSocket bitrates, then three direct Opus RTP target bitrates using constrained variable bitrate. Direct Opus/RTP is not WebRTC. WebRTC uses only the configured console's resolved addresses and no external STUN service. A non-authentication WebRTC talkback HTTP error is reported but does not stop transmission over an independently negotiated audio track; native playback was observed despite HTTP 500. Opus negotiation may leave the horn's talkback format selected as Opus; no automatic restore is attempted. Successful local frame/datagram writes do not prove remote receipt or audible playback. RTP transport-ready is a local UDP socket result, not a horn acknowledgement. Close status 1005 means an empty WebSocket close frame; -1 means unavailable. Write intervals include host scheduling.",
		Level: level, Duration: 1, SampleRate: audio.SampleRate, Channels: 1,
		RTPClockRate: audio.OpusClockRate,
		OpusPacketMS: int(audio.OpusFrameDuration / time.Millisecond),
		EncodingMS:   make(map[string]int64), Cases: newMatrixCases(),
	}
	s.mu.Lock()
	report.Console = s.consoleInfo
	report.InsecureTLS = s.store.Snapshot().Protect.InsecureTLS
	for _, device := range s.devices {
		if device.ID == operation.deviceID {
			report.Device = diagnosticDevice{Collection: device.Resource, Type: device.Type, ModelKey: device.ModelKey,
				NameProvided: device.ReportedName() != "", FirmwareVersion: device.FirmwareVersion,
				SpeakerMode: device.SpeakerState.Mode, State: device.State,
				HasSpeaker: device.HasSpeaker, IsAdopted: device.IsAdopted, IsConnected: device.IsConnected}
			break
		}
	}
	s.mu.Unlock()
	s.logger.Info("horn diagnostic matrix started", "attempt", operation.attempt, "cases", len(report.Cases))
	s.runMatrix(ctx, client, operation, options, &report)
	report.FinishedAt = time.Now().UTC()
	encoded, encodeErr := json.MarshalIndent(report, "", "  ")
	s.mu.Lock()
	stopped := operation.stopped
	if encodeErr == nil {
		s.matrixDeviceID, s.matrixJSON = operation.deviceID, string(encoded)
	}
	s.tone = nil
	s.signedIn, s.mfaRequired = client.Authenticated(), client.MFARequired()
	close(operation.done)
	s.mu.Unlock()
	data := s.data(session)
	data.ToneDeviceID, data.ToneLevel, data.ToneDuration = operation.deviceID, level, 1
	data.ToneResult, data.ToneMatrixResult = "completed", true
	if report.Outcome != "completed" {
		data.ToneResult = "failed"
	}
	if stopped {
		data.ToneResult = "stopped"
	}
	status := http.StatusOK
	if encodeErr != nil {
		s.logger.Error("encoding matrix diagnostics failed", "error", encodeErr)
		data.Error = "Unable to encode the matrix report."
		status = http.StatusInternalServerError
	} else {
		data.Notice = "Six-case audio diagnostic finished. Review and copy or download its sanitized report. Completed cases indicate local transmission only, not audible playback."
		if report.Outcome != "completed" {
			data.Error = "Matrix ended early: " + report.Reason + ". Remaining cases are marked skipped in the report."
			status = http.StatusBadGateway
		}
	}
	s.logger.Info("horn diagnostic matrix finished", "attempt", operation.attempt, "outcome", report.Outcome, "reason", report.Reason)
	s.render(w, r, data, status)
}

func (s *server) runMatrix(ctx context.Context, client *protect.Client, operation *toneSession, options audio.ToneOptions, report *matrixDiagnostics) {
	endBatch := func(reason string) {
		report.Outcome, report.Reason = "incomplete", reason
		for i := range report.Cases {
			if report.Cases[i].Outcome == "skipped" {
				report.Cases[i].Reason = reason
			}
		}
		s.logger.Warn("horn diagnostic matrix ended early", "attempt", operation.attempt, "reason", reason)
	}
	descriptorCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	descriptor, err := client.ReadTalkbackDescriptor(descriptorCtx, operation.deviceID)
	cancel()
	if err == nil {
		report.Descriptor, report.DescriptorStatus = descriptor, http.StatusOK
	} else {
		report.DescriptorReason = "descriptor_unavailable"
		var failure *protect.TalkbackDescriptorError
		if errors.As(err, &failure) {
			report.DescriptorStatus = failure.HTTPStatus
		}
		s.logger.Warn("matrix descriptor check failed", "attempt", operation.attempt, "http_status", report.DescriptorStatus)
	}
	if ctx.Err() != nil {
		endBatch("canceled_or_deadline")
		return
	}
	if !client.Authenticated() || client.MFARequired() {
		endBatch("sign_in_required")
		return
	}
	audioByBitrate := make(map[int][][]byte, 2)
	for _, bitrate := range []int{64000, 48000} {
		encodeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		start := time.Now()
		frames, err := s.encodeMatrixTone(encodeCtx, options, bitrate)
		cancel()
		report.EncodingMS["aac_"+strconv.Itoa(bitrate)] = time.Since(start).Milliseconds()
		if err != nil {
			if ctx.Err() != nil {
				endBatch("canceled_or_deadline")
			} else {
				endBatch("encoding_failed")
			}
			return
		}
		audioByBitrate[bitrate] = frames
	}
	opusByBitrate := make(map[int][][]byte, 3)
	for _, bitrate := range []int{24000, 48000, 64000} {
		opusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		startEncoding := time.Now()
		frames, err := s.encodeMatrixOpus(opusCtx, options, bitrate)
		cancel()
		report.EncodingMS["opus_"+strconv.Itoa(bitrate)] = time.Since(startEncoding).Milliseconds()
		if err != nil {
			if ctx.Err() != nil {
				endBatch("canceled_or_deadline")
			} else {
				endBatch("encoding_failed")
			}
			return
		}
		opusByBitrate[bitrate] = frames
	}
	for i := range report.Cases {
		if ctx.Err() != nil {
			endBatch("canceled_or_deadline")
			return
		}
		if i != 0 {
			s.mu.Lock()
			if !operation.stopped {
				operation.phase = "between_cases"
			}
			s.mu.Unlock()
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				endBatch("canceled_or_deadline")
				return
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			endBatch("canceled_or_deadline")
			return
		}
		result := &report.Cases[i]
		start := time.Now()
		stamp := start.UTC()
		result.StartedAt = &stamp
		result.Outcome, result.Reason, result.LastPhase = "failed", "", "authorizing"
		isOpus := result.Codec == "opus"
		frames := audioByBitrate[result.Bitrate]
		if isOpus {
			frames = opusByBitrate[result.Bitrate]
			result.TotalPackets = len(frames)
		} else {
			result.TotalFrames = len(frames)
		}
		total := result.TotalFrames
		if isOpus {
			total = result.TotalPackets
		}
		var opened, lastWrite time.Time
		s.mu.Lock()
		if !operation.stopped {
			operation.phase, operation.framesSent, operation.totalFrames = "authorizing", 0, total
			operation.matrixCase = result.Number
			operation.codec = result.Codec
		}
		s.mu.Unlock()
		progressCallback := func(progress protect.ToneProgress) {
			now := time.Now()
			result.LastPhase = progress.Phase
			if result.Transport == "webrtc" && progress.Stage != "" {
				result.WebRTCStage = progress.Stage
			}
			if progress.WebRTCBootstrap != nil {
				result.WebRTCConnect = progress.WebRTCBootstrap
			}
			if progress.Stage == "webrtc_cleanup_failed" {
				result.WebRTCCleanupError = true
			}
			if progress.AuthMode != "" {
				result.AuthMode = progress.AuthMode
			}
			switch progress.Stage {
			case "bootstrap":
				result.BootstrapStatus = progress.HTTPStatus
			case "token":
				result.TokenStatus = progress.HTTPStatus
			case "opus_endpoint":
				result.SetupStage, result.SetupStatus = progress.Stage, progress.HTTPStatus
			case "webrtc_bootstrap":
				result.WebRTCBootstrap = progress.HTTPStatus
			case "webrtc_livestream":
				result.WebRTCLivestream = progress.HTTPStatus
			case "webrtc_talkback":
				result.WebRTCTalkback = progress.HTTPStatus
			}
			if progress.Phase == "arming" || progress.Phase == "transport_ready" {
				opened = now
				ms := now.Sub(start).Milliseconds()
				result.OpenedMS = &ms
			}
			if progress.Phase == "sending" {
				if isOpus {
					result.PacketsSent = progress.FramesSent
				} else {
					result.FramesSent = progress.FramesSent
				}
				if result.FirstWriteMS == nil {
					ms := now.Sub(start).Milliseconds()
					result.FirstWriteMS = &ms
				}
				if !lastWrite.IsZero() {
					ms := now.Sub(lastWrite).Milliseconds()
					if result.MinWriteIntervalMS == nil || ms < *result.MinWriteIntervalMS {
						result.MinWriteIntervalMS = &ms
					}
					if result.MaxWriteIntervalMS == nil || ms > *result.MaxWriteIntervalMS {
						result.MaxWriteIntervalMS = &ms
					}
				}
				lastWrite = now
			}
			s.mu.Lock()
			if !operation.stopped {
				operation.phase = progress.Phase
				if isOpus {
					operation.framesSent, operation.totalFrames = result.PacketsSent, result.TotalPackets
				} else {
					operation.framesSent, operation.totalFrames = result.FramesSent, result.TotalFrames
				}
				operation.authMode = progress.AuthMode
			}
			s.mu.Unlock()
		}
		var testErr error
		if result.Transport == "webrtc" {
			caseCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			testErr = s.webRTCTone(caseCtx, client, operation.deviceID, frames, progressCallback)
			cancel()
		} else if isOpus {
			testErr = client.TestOpusTone(ctx, operation.deviceID, operation.deviceHost, frames, progressCallback)
		} else {
			testErr = client.TestToneWithOptions(ctx, operation.deviceID, frames,
				protect.ToneTransportOptions{StartupBuffer: result.StartupBuffer, InitialDelay: time.Duration(result.InitialWaitMS) * time.Millisecond},
				progressCallback)
		}
		result.ElapsedMS = time.Since(start).Milliseconds()
		if !opened.IsZero() {
			ms := time.Since(opened).Milliseconds()
			result.AfterOpenMS = &ms
		}
		if testErr == nil {
			result.Outcome = "transmitted"
		} else {
			result.Reason = "stream_failed"
			var setup *protect.TalkbackSetupError
			var closed *protect.TalkbackClosedError
			if errors.As(testErr, &setup) {
				result.Reason, result.SetupStage, result.SetupStatus = "setup_failed", setup.Stage, setup.HTTPStatus
				if result.Transport == "webrtc" {
					result.WebRTCStage = setup.Stage
					if setup.Stage == "webrtc_offer" {
						result.WebRTCOfferFailure = setup.ReasonCode
					}
					if setup.Stage == "webrtc_channels" {
						result.WebRTCChannels = setup.WebRTCChannels
					}
				}
				switch setup.Stage {
				case "webrtc_bootstrap":
					result.WebRTCBootstrap = setup.HTTPStatus
				case "webrtc_livestream":
					result.WebRTCLivestream = setup.HTTPStatus
				case "webrtc_talkback":
					result.WebRTCTalkback = setup.HTTPStatus
				}
			}
			if errors.As(testErr, &closed) {
				result.Reason = "peer_closed"
				code := closed.Code
				result.CloseStatus = &code
			}
			if ctx.Err() != nil {
				result.Reason = "canceled_or_deadline"
			}
			s.logger.Warn("horn matrix case failed", "attempt", operation.attempt, "case", result.Number,
				"reason", result.Reason, "frames_sent", result.FramesSent, "opus_packets_sent", result.PacketsSent, "elapsed_ms", result.ElapsedMS)
		}
		if !client.Authenticated() || client.MFARequired() {
			endBatch("sign_in_required")
			return
		}
		if ctx.Err() != nil {
			endBatch("canceled_or_deadline")
			return
		}
	}
}

func (s *server) matrixReport(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	s.mu.Lock()
	report := s.matrixJSON
	s.mu.Unlock()
	if report == "" {
		http.Error(w, "No completed matrix report is available. Run a confirmed matrix first.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="talk2horn-matrix.json"`)
	if _, err := w.Write([]byte(report)); err != nil {
		s.logger.Warn("writing matrix diagnostics failed", "error", err)
	}
}
