package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/protect"
)

type matrixCase struct {
	Number             int        `json:"case"`
	Bitrate            int        `json:"bitrate"`
	StartupBuffer      bool       `json:"startup_buffer"`
	InitialWaitMS      int        `json:"initial_wait_ms"`
	Outcome            string     `json:"outcome"`
	Reason             string     `json:"reason,omitempty"`
	StartedAt          *time.Time `json:"started_at"`
	ElapsedMS          int64      `json:"elapsed_ms"`
	OpenedMS           *int64     `json:"opened_ms"`
	FirstWriteMS       *int64     `json:"first_write_ms"`
	AfterOpenMS        *int64     `json:"after_open_ms"`
	FramesSent         int        `json:"frames_sent"`
	TotalFrames        int        `json:"total_frames"`
	AuthMode           string     `json:"auth_mode,omitempty"`
	BootstrapStatus    int        `json:"bootstrap_http_status"`
	TokenStatus        int        `json:"token_http_status"`
	SetupStage         string     `json:"setup_stage,omitempty"`
	SetupStatus        int        `json:"setup_http_status"`
	CloseStatus        *int       `json:"close_status"`
	LastPhase          string     `json:"last_phase"`
	MinWriteIntervalMS *int64     `json:"min_write_interval_ms"`
	MaxWriteIntervalMS *int64     `json:"max_write_interval_ms"`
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
	DescriptorStatus int                         `json:"descriptor_http_status"`
	DescriptorReason string                      `json:"descriptor_reason,omitempty"`
	Descriptor       *protect.TalkbackDescriptor `json:"descriptor"`
	EncodingMS       map[string]int64            `json:"encoding_ms"`
	Cases            []matrixCase                `json:"cases"`
}

func (s *server) beginTone(r *http.Request, cancel context.CancelFunc, options audio.ToneOptions, startupBuffer, matrix bool) (*protect.Client, *toneSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.PostForm.Get("connection_generation") != strconv.FormatUint(s.connectionGeneration, 10) {
		return nil, nil, errors.New("connection settings changed; rediscover devices before testing audio")
	}
	deviceID := r.PostForm.Get("device_id")
	eligible := false
	for _, device := range s.devices {
		if device.ID == deviceID && device.CanTestTone() {
			eligible = true
			break
		}
	}
	if !eligible || !s.discovered || !s.signedIn || s.client == nil || s.mfaRequired {
		return nil, nil, errors.New("sign in and select an adopted AI Horn Speaker from the discovered inventory")
	}
	if r.PostForm.Get("confirm_audio") != "yes" {
		return nil, nil, errors.New("confirm that this test will emit sound and that the horn's volume and surroundings are safe")
	}
	s.toneAttempts++
	operation := &toneSession{deviceID: deviceID, cancel: cancel, done: make(chan struct{}),
		phase: "preparing", duration: options.DurationSeconds, level: options.LevelPercent,
		startupBuffer: startupBuffer, matrix: matrix, attempt: s.toneAttempts}
	s.tone = operation
	if matrix {
		s.matrixDeviceID, s.matrixJSON = "", ""
	}
	return s.client, operation, nil
}

func newMatrixCases() []matrixCase {
	cases := make([]matrixCase, 0, 8)
	for _, bitrate := range []int{64000, 48000} {
		for _, buffer := range []bool{false, true} {
			for _, delay := range []int{0, 400} {
				cases = append(cases, matrixCase{Number: len(cases) + 1, Bitrate: bitrate,
					StartupBuffer: buffer, InitialWaitMS: delay, Outcome: "skipped", Reason: "not_reached"})
			}
		}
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
	client, operation, err := s.beginTone(r, cancel, options, false, true)
	if err != nil {
		data := s.data(session)
		data.Error = err.Error()
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	report := matrixDiagnostics{
		ReportVersion: 1, CapturedAt: time.Now().UTC(), Outcome: "completed",
		Note:  "Eight distinct AAC configurations, not retries. Frame writes/session completion do not prove audible playback. Close status 1005 means an empty close frame; -1 means unavailable. Write intervals include startup preload and host scheduling.",
		Level: level, Duration: 1, SampleRate: audio.SampleRate, Channels: 1,
		EncodingMS: make(map[string]int64), Cases: newMatrixCases(),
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
		data.Notice = "Diagnostic matrix finished. Review and copy or download its sanitized report. Completed cases indicate transmission only, not audible playback."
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
		report.EncodingMS[strconv.Itoa(bitrate)] = time.Since(start).Milliseconds()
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
		result.TotalFrames = len(audioByBitrate[result.Bitrate])
		var opened, lastWrite time.Time
		s.mu.Lock()
		if !operation.stopped {
			operation.phase, operation.framesSent, operation.totalFrames = "authorizing", 0, result.TotalFrames
			operation.matrixCase = result.Number
		}
		s.mu.Unlock()
		err := client.TestToneWithOptions(ctx, operation.deviceID, audioByBitrate[result.Bitrate],
			protect.ToneTransportOptions{StartupBuffer: result.StartupBuffer, InitialDelay: time.Duration(result.InitialWaitMS) * time.Millisecond},
			func(progress protect.ToneProgress) {
				now := time.Now()
				result.LastPhase = progress.Phase
				if progress.AuthMode != "" {
					result.AuthMode = progress.AuthMode
				}
				switch progress.Stage {
				case "bootstrap":
					result.BootstrapStatus = progress.HTTPStatus
				case "token":
					result.TokenStatus = progress.HTTPStatus
				}
				if progress.Phase == "arming" {
					opened = now
					ms := now.Sub(start).Milliseconds()
					result.OpenedMS = &ms
				}
				if progress.Phase == "sending" {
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
					result.FramesSent = progress.FramesSent
				}
				s.mu.Lock()
				if !operation.stopped {
					operation.phase, operation.framesSent = progress.Phase, result.FramesSent
					operation.totalFrames, operation.authMode = result.TotalFrames, result.AuthMode
				}
				s.mu.Unlock()
			})
		result.ElapsedMS = time.Since(start).Milliseconds()
		if !opened.IsZero() {
			ms := time.Since(opened).Milliseconds()
			result.AfterOpenMS = &ms
		}
		if err == nil {
			result.Outcome = "transmitted"
		} else {
			result.Reason = "stream_failed"
			var setup *protect.TalkbackSetupError
			var closed *protect.TalkbackClosedError
			if errors.As(err, &setup) {
				result.Reason, result.SetupStage, result.SetupStatus = "setup_failed", setup.Stage, setup.HTTPStatus
			}
			if errors.As(err, &closed) {
				result.Reason = "peer_closed"
				code := closed.Code
				result.CloseStatus = &code
			}
			if ctx.Err() != nil {
				result.Reason = "canceled_or_deadline"
			}
			s.logger.Warn("horn matrix case failed", "attempt", operation.attempt, "case", result.Number,
				"reason", result.Reason, "frames_sent", result.FramesSent, "elapsed_ms", result.ElapsedMS)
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
