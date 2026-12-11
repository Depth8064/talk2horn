package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Depth8064/talk2horn/internal/audio"
	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
)

//go:embed templates static
var content embed.FS

const sessionCookie = "talk2horn_session"
const toneCompatibilityNotice = "Protect token endpoint returned HTTP 404; using the signed-in session cookie only for this test."

type pageData struct {
	View                 string
	CSRF                 string
	Error                string
	Notice               string
	Protect              config.Protect
	SavedHost            string
	HasPassword          bool
	Devices              []protect.Device
	Discovered           bool
	LastDiscovery        string
	Consoles             []protect.Console
	ConsoleSearch        bool
	MFARequired          bool
	ConnectionGeneration uint64
	SignedIn             bool
	ShowAll              bool
	TotalDevices         int
	HiddenDevices        int
	ConsoleInfo          protect.ConsoleInfo
	AudioTesting         bool
	AudioDeviceID        string
	ToneDeviceID         string
	ToneLevel            int
	ToneDuration         int
	ToneResult           string
	TonePreviewDeviceID  string
	TonePreviewAttempt   uint64
	DescriptorDeviceID   string
	DescriptorHTTPStatus int
	TalkbackDescriptor   *protect.TalkbackDescriptor
}

type diagnosticsReport struct {
	ReportVersion        int                 `json:"report_version"`
	CapturedAt           time.Time           `json:"captured_at"`
	Authenticated        bool                `json:"authenticated"`
	VerificationRequired bool                `json:"verification_required"`
	Console              protect.ConsoleInfo `json:"console"`
	Devices              []diagnosticDevice  `json:"devices"`
}

type diagnosticDevice struct {
	Collection      string `json:"collection"`
	Type            string `json:"type"`
	ModelKey        string `json:"model_key"`
	NameProvided    bool   `json:"name_provided"`
	FirmwareVersion string `json:"firmware_version"`
	SpeakerMode     string `json:"speaker_mode"`
	State           string `json:"state"`
	HasSpeaker      *bool  `json:"has_speaker"`
	IsAdopted       *bool  `json:"is_adopted"`
	IsConnected     *bool  `json:"is_connected"`
}

type server struct {
	pages                *template.Template
	store                *config.Store
	sessions             *auth.Manager
	secureCookies        bool
	logger               *slog.Logger
	authMu               sync.Mutex
	loginSlots           chan struct{}
	mu                   sync.Mutex
	client               *protect.Client
	devices              []protect.Device
	discovered           bool
	discoveredAt         time.Time
	mfaRequired          bool
	findConsoles         func(context.Context) ([]protect.Console, error)
	searchSlots          chan struct{}
	discoverySlots       chan struct{}
	connectionGeneration uint64
	signedIn             bool
	consoleInfo          protect.ConsoleInfo
	tone                 *toneSession
	toneAttempts         uint64
	tonePreview          *tonePreview
	encodeOpusTone       func(context.Context, audio.ToneOptions) ([][]byte, error)
	webRTCTone           func(context.Context, *protect.Client, string, [][]byte, func(protect.ToneProgress)) error
}

type toneSession struct {
	attempt     uint64
	authMode    string
	deviceID    string
	codec       string
	cancel      context.CancelFunc
	stopped     bool
	done        chan struct{}
	phase       string
	framesSent  int
	totalFrames int
	duration    int
	level       int
}

type tonePreview struct {
	attempt  uint64
	deviceID string
	packets  [][]byte
	once     sync.Once
	wav      []byte
	err      error
}

func Handler(cfg config.Config, logger *slog.Logger) (http.Handler, error) {
	store, err := config.OpenStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	admin := store.Snapshot().Admin
	if admin.PasswordHash == "" {
		if cfg.BootstrapPassword == "" {
			return nil, errors.New("first startup requires APP_ADMIN_PASSWORD or APP_ADMIN_PASSWORD_FILE")
		}
		hash, err := auth.HashPassword(cfg.BootstrapPassword)
		if err != nil {
			return nil, err
		}
		if err := store.SaveAdmin(config.Admin{PasswordHash: hash, MustChange: true}); err != nil {
			return nil, err
		}
	} else if err := auth.ValidateHash(admin.PasswordHash); err != nil {
		return nil, err
	}
	pages, err := template.ParseFS(content, "templates/*.html")
	if err != nil {
		return nil, err
	}
	assets, err := fs.Sub(content, "static")
	if err != nil {
		return nil, err
	}
	s := &server{
		pages: pages, store: store, sessions: auth.NewManager(), secureCookies: cfg.SecureCookies,
		logger: logger, loginSlots: make(chan struct{}, 2),
		findConsoles: protect.FindConsoles, searchSlots: make(chan struct{}, 1),
		discoverySlots: make(chan struct{}, 1),
		encodeOpusTone: audio.OpusTone,
		webRTCTone: func(ctx context.Context, client *protect.Client, deviceID string, frames [][]byte, progress func(protect.ToneProgress)) error {
			return client.TestWebRTCTone(ctx, deviceID, frames, progress)
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.Handle("GET /{$}", s.authorize(s.home))
	mux.Handle("GET /password", s.authorize(s.passwordPage))
	mux.Handle("POST /password", s.authorize(s.password))
	mux.Handle("POST /logout", s.authorize(s.logout))
	mux.Handle("POST /settings/protect", s.authorize(s.saveProtect))
	mux.Handle("POST /protect/discover", s.authorize(s.discover))
	mux.Handle("POST /protect/sign-in", s.authorize(s.signIn))
	mux.Handle("POST /protect/find-consoles", s.authorize(s.searchConsoles))
	mux.Handle("GET /protect/diagnostics", s.authorize(s.diagnostics))
	mux.Handle("POST /protect/audio-descriptor", s.authorize(s.audioDescriptor))
	mux.Handle("GET /protect/tone-status", s.authorize(s.toneStatus))
	mux.Handle("GET /protect/tone-preview", s.authorize(s.serveTonePreview))
	mux.Handle("POST /protect/test-tone", s.authorize(s.testTone))
	mux.Handle("POST /protect/stop-tone", s.authorize(s.stopTone))
	static := http.StripPrefix("/static/", http.FileServerFS(assets))
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		static.ServeHTTP(w, r)
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; media-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	}), nil
}

type authenticatedHandler func(http.ResponseWriter, *http.Request, auth.Session)

func (s *server) authorize(next authenticatedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			s.redirect(w, r, "/login")
			return
		}
		session, ok := s.sessions.Lookup(cookie.Value)
		if !ok {
			s.redirect(w, r, "/login")
			return
		}
		if s.store.Snapshot().Admin.MustChange && r.URL.Path != "/password" && r.URL.Path != "/logout" {
			s.redirect(w, r, "/password")
			return
		}
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Invalid or oversized form", http.StatusBadRequest)
				return
			}
			if err := auth.CheckCSRF(session.CSRF, r.PostForm.Get("csrf")); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
		}
		next(w, r, session)
	})
}

func (s *server) redirect(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", path)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func (s *server) render(w http.ResponseWriter, r *http.Request, data pageData, status int) {
	if data.View == "home" {
		data.ShowAll = r.FormValue("devices") == "all"
		data.TotalDevices = len(data.Devices)
		if !data.ShowAll {
			visible := data.Devices[:0]
			for _, device := range data.Devices {
				if (device.HasSpeaker == nil || *device.HasSpeaker) &&
					(device.IsAdopted == nil || *device.IsAdopted) {
					visible = append(visible, device)
				}
			}
			data.Devices = visible
		}
		data.HiddenDevices = data.TotalDevices - len(data.Devices)
	}
	view := "page"
	w.Header().Set("Vary", "HX-Request, HX-History-Restore-Request")
	if data.View == "home" && r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		view = "workspace"
	}
	var result bytes.Buffer
	if err := s.pages.ExecuteTemplate(&result, view, data); err != nil {
		s.logger.Error("rendering page failed", "error", err)
		http.Error(w, "Unable to render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := result.WriteTo(w); err != nil {
		s.logger.Warn("writing page failed", "error", err)
	}
}

func (s *server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, pageData{View: "login"}, http.StatusOK)
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid or oversized login form", http.StatusBadRequest)
		return
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if !s.sessions.AllowLogin(ip) {
		w.Header().Set("Retry-After", "60")
		s.render(w, r, pageData{View: "login", Error: "Too many sign-in attempts. Try again in a minute."}, http.StatusTooManyRequests)
		return
	}
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		w.Header().Set("Retry-After", "5")
		s.render(w, r, pageData{View: "login", Error: "Sign-in is busy. Please try again."}, http.StatusTooManyRequests)
		return
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	admin := s.store.Snapshot().Admin
	valid, err := auth.VerifyPassword(admin.PasswordHash, r.PostForm.Get("password"))
	if err != nil {
		s.logger.Error("administrator password verification failed", "error", err)
		http.Error(w, "Unable to sign in", http.StatusInternalServerError)
		return
	}
	if !valid || r.PostForm.Get("username") != "admin" {
		s.render(w, r, pageData{View: "login", Error: "Incorrect username or password."}, http.StatusUnauthorized)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.Delete(cookie.Value)
	}
	if !s.createSession(w) {
		return
	}
	path := "/"
	if admin.MustChange {
		path = "/password"
	}
	s.redirect(w, r, path)
}

func (s *server) createSession(w http.ResponseWriter) bool {
	value, session, err := s.sessions.Create()
	if err != nil {
		s.logger.Error("creating session failed", "error", err)
		http.Error(w, "Unable to create a session", http.StatusServiceUnavailable)
		return false
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, Secure: s.secureCookies,
		SameSite: http.SameSiteStrictMode, Expires: session.Expires, MaxAge: int(auth.Lifetime.Seconds()),
	})
	return true
}

func (s *server) passwordPage(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.render(w, r, pageData{View: "password", CSRF: session.CSRF}, http.StatusOK)
}

func (s *server) password(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	fail := func(message string) {
		s.render(w, r, pageData{View: "password", CSRF: session.CSRF, Error: message}, http.StatusUnprocessableEntity)
	}
	admin := s.store.Snapshot().Admin
	valid, err := auth.VerifyPassword(admin.PasswordHash, r.PostForm.Get("current_password"))
	if err != nil {
		s.logger.Error("password verification failed", "error", err)
		http.Error(w, "Unable to change password", http.StatusInternalServerError)
		return
	}
	if !valid {
		fail("Current password is incorrect.")
		return
	}
	next := r.PostForm.Get("new_password")
	if next != r.PostForm.Get("confirm_password") {
		fail("New passwords do not match.")
		return
	}
	if next == r.PostForm.Get("current_password") {
		fail("Choose a different password from the current password.")
		return
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		fail(err.Error())
		return
	}
	if err := s.store.SaveAdmin(config.Admin{PasswordHash: hash}); err != nil {
		s.logger.Error("saving administrator password failed", "error", err)
		fail("Unable to save the password. Check server storage and try again.")
		return
	}
	s.sessions.InvalidateAll()
	if s.createSession(w) {
		s.redirect(w, r, "/")
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	cookie, err := r.Cookie(sessionCookie)
	if err == nil {
		s.sessions.Delete(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	s.redirect(w, r, "/login")
}

func (s *server) data(session auth.Session) pageData {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings := s.store.Snapshot().Protect
	hasPassword := settings.Password != ""
	settings.Password = ""
	data := pageData{View: "home", CSRF: session.CSRF, Protect: settings, HasPassword: hasPassword,
		SavedHost: settings.Host, Devices: append([]protect.Device(nil), s.devices...), Discovered: s.discovered,
		MFARequired: s.mfaRequired, ConnectionGeneration: s.connectionGeneration, SignedIn: s.signedIn,
		ConsoleInfo: s.consoleInfo, AudioTesting: s.tone != nil, ToneLevel: 1, ToneDuration: 1}
	if s.tone != nil {
		data.AudioDeviceID = s.tone.deviceID
	}
	if s.tonePreview != nil {
		data.TonePreviewDeviceID = s.tonePreview.deviceID
		data.TonePreviewAttempt = s.tonePreview.attempt
	}
	if !s.discoveredAt.IsZero() {
		data.LastDiscovery = s.discoveredAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	return data
}

func (s *server) home(w http.ResponseWriter, r *http.Request, session auth.Session) {
	data := s.data(session)
	if selected := r.URL.Query().Get("console"); selected != "" {
		address, err := netip.ParseAddr(selected)
		if err != nil || !address.Is4() || !address.IsGlobalUnicast() {
			data.Error = "Select a valid IPv4 console address."
			s.render(w, r, data, http.StatusUnprocessableEntity)
			return
		}
		data.Protect.Host = "https://" + address.String()
		data.HasPassword = data.HasPassword && data.Protect.Host == data.SavedHost
		data.Notice = "Console address selected, not saved or contacted. Enter credentials and save the connection."
	}
	s.render(w, r, data, http.StatusOK)
}

func (s *server) searchConsoles(w http.ResponseWriter, r *http.Request, session auth.Session) {
	data := s.data(session)
	data.ConsoleSearch = true
	status := http.StatusOK
	select {
	case s.searchSlots <- struct{}{}:
		defer func() { <-s.searchSlots }()
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		consoles, err := s.findConsoles(ctx)
		data.Consoles = consoles
		if err != nil {
			s.logger.Warn("local console discovery failed or incomplete", "error", err)
			data.Error = "Local console discovery failed or was incomplete. " + err.Error()
			status = http.StatusBadGateway
		}
	default:
		data.Error = "A console search is already running. Wait a few seconds and try again."
		status = http.StatusUnprocessableEntity
	}
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		if err := s.pages.ExecuteTemplate(w, "console-search", data); err != nil {
			s.logger.Error("rendering console search failed", "error", err)
		}
		return
	}
	s.render(w, r, data, status)
}

func (s *server) saveProtect(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.mu.Lock()
	previous := s.store.Snapshot().Protect
	settings := config.Protect{Host: r.PostForm.Get("host"), Username: r.PostForm.Get("username"),
		Password: r.PostForm.Get("password"), InsecureTLS: r.PostForm.Get("insecure_tls") == "on"}
	if settings.Password == "" {
		settings.Password = previous.Password
	}
	settings, err := protect.Normalize(settings)
	if err == nil && r.PostForm.Get("password") == "" && (settings.Host != previous.Host || settings.Username != previous.Username) {
		err = errors.New("enter the Protect password when changing its console address or username")
	}
	if err == nil && s.tone != nil {
		err = errors.New("stop the audio test before saving connection settings")
	}
	if err == nil {
		err = s.store.SaveProtect(settings)
	}
	if err == nil {
		if s.client != nil {
			s.client.Close()
		}
		s.client = nil
		s.devices = nil
		s.discovered = false
		s.discoveredAt = time.Time{}
		s.mfaRequired = false
		s.signedIn = false
		s.consoleInfo = protect.ConsoleInfo{}
		s.connectionGeneration++
	}
	generation := s.connectionGeneration
	s.mu.Unlock()
	data := s.data(session)
	status := http.StatusOK
	if err != nil {
		s.logger.Warn("saving Protect configuration failed", "error", err)
		data.Error = "Unable to save connection. " + err.Error()
		data.Protect.Host = r.PostForm.Get("host")
		data.Protect.Username = r.PostForm.Get("username")
		data.Protect.InsecureTLS = r.PostForm.Get("insecure_tls") == "on"
		status = http.StatusUnprocessableEntity
	} else {
		data.Notice = "Connection saved. Sign in to Protect before discovering devices."
		if settings.InsecureTLS {
			s.logger.Warn("Protect TLS certificate verification explicitly disabled")
		}
		if r.PostForm.Get("sign_in") == "true" {
			r.PostForm.Set("connection_generation", strconv.FormatUint(generation, 10))
			r.PostForm.Del("mfa_code")
			s.signIn(w, r, session)
			return
		}
	}
	s.render(w, r, data, status)
}

func (s *server) discover(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.protectRequest(w, r, session, false)
}

func (s *server) signIn(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.protectRequest(w, r, session, true)
}

func (s *server) protectRequest(w http.ResponseWriter, r *http.Request, session auth.Session, signIn bool) {
	select {
	case s.discoverySlots <- struct{}{}:
		defer func() { <-s.discoverySlots }()
	default:
		data := s.data(session)
		data.Error = "A Protect operation is already running. Wait a few seconds or stop the audio test."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	code := ""
	if signIn {
		code = strings.TrimSpace(r.PostForm.Get("mfa_code"))
	}
	s.mu.Lock()
	settings := s.store.Snapshot().Protect
	generation := s.connectionGeneration
	stale := r.PostForm.Get("connection_generation") != strconv.FormatUint(generation, 10)
	var err error
	if stale {
		err = errors.New("connection settings changed; sign in again before entering a code")
	} else if s.client == nil {
		s.client, err = protect.NewClient(settings)
	}
	client := s.client
	s.mu.Unlock()
	limited := err == nil && code != "" && !s.sessions.AllowLogin("protect-mfa")
	if limited {
		err = errors.New("too many Protect verification attempts; wait one minute and try a fresh code")
	}
	var devices []protect.Device
	needsSignIn := false
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if signIn {
			err = client.SignIn(ctx, code)
		} else if !client.Authenticated() {
			needsSignIn = true
			err = errors.New("sign in to Protect before discovering devices")
		} else {
			devices, err = client.Discover(ctx)
		}
	}
	mfaRequired := client != nil && client.MFARequired()
	signedIn := client != nil && client.Authenticated()
	var consoleInfo protect.ConsoleInfo
	if client != nil {
		consoleInfo = client.ConsoleInfo()
	}
	s.mu.Lock()
	stale = stale || generation != s.connectionGeneration || client != s.client
	if stale {
		err = errors.New("connection settings changed; sign in again")
	} else {
		s.mfaRequired = mfaRequired
		s.signedIn = signedIn
		if err == nil && !signIn {
			s.devices, s.discovered, s.discoveredAt = devices, true, time.Now()
			s.consoleInfo = consoleInfo
		}
	}
	s.mu.Unlock()
	data := s.data(session)
	status := http.StatusOK
	if err != nil {
		data.Error = err.Error()
		status = http.StatusBadGateway
		if errors.Is(err, protect.ErrMFARequired) {
			s.logger.Info("Protect sign-in requires authenticator verification")
			status = http.StatusUnprocessableEntity
		} else {
			s.logger.Warn("Protect request failed", "error", err)
		}
		if stale || needsSignIn {
			status = http.StatusUnprocessableEntity
		}
		if limited {
			status = http.StatusTooManyRequests
			w.Header().Set("Retry-After", "60")
		}
	} else {
		if signIn {
			data.Notice = "Signed in to Protect. Discover devices to load your inventory."
		} else {
			data.Notice = "Discovery complete. No playback was started."
		}
	}
	s.render(w, r, data, status)
}

func (s *server) diagnostics(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.mu.Lock()
	if !s.discovered {
		s.mu.Unlock()
		http.Error(w, "Discover devices before downloading diagnostics", http.StatusUnprocessableEntity)
		return
	}
	report := diagnosticsReport{
		ReportVersion: 1, CapturedAt: s.discoveredAt.UTC(), Authenticated: s.signedIn,
		VerificationRequired: s.mfaRequired, Console: s.consoleInfo,
		Devices: make([]diagnosticDevice, 0, len(s.devices)),
	}
	for _, device := range s.devices {
		report.Devices = append(report.Devices, diagnosticDevice{
			Collection: device.Resource, Type: device.Type, ModelKey: device.ModelKey,
			NameProvided: device.ReportedName() != "", FirmwareVersion: device.FirmwareVersion,
			SpeakerMode: device.SpeakerState.Mode,
			State:       device.State, HasSpeaker: device.HasSpeaker, IsAdopted: device.IsAdopted, IsConnected: device.IsConnected,
		})
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="talk2horn-diagnostics.json"`)
	if err := json.NewEncoder(w).Encode(report); err != nil {
		s.logger.Warn("writing diagnostics failed", "error", err)
	}
}

func (s *server) audioDescriptor(w http.ResponseWriter, r *http.Request, session auth.Session) {
	select {
	case s.discoverySlots <- struct{}{}:
		defer func() { <-s.discoverySlots }()
	default:
		data := s.data(session)
		data.Error = "A Protect operation is already running. Wait for it to finish or stop the audio test."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	deviceID := r.PostForm.Get("device_id")
	s.mu.Lock()
	client, generation := s.client, s.connectionGeneration
	stale := r.PostForm.Get("connection_generation") != strconv.FormatUint(generation, 10)
	eligible := false
	for _, device := range s.devices {
		if device.ID == deviceID && device.CanTestTone() {
			eligible = true
			break
		}
	}
	var err error
	if stale {
		err = errors.New("connection settings changed; rediscover devices before checking the audio format")
	} else if !eligible || !s.discovered || !s.signedIn || client == nil || s.mfaRequired {
		err = errors.New("sign in and select an adopted AI Horn Speaker from the discovered inventory")
	}
	s.mu.Unlock()
	checked := err == nil
	var descriptor *protect.TalkbackDescriptor
	signedIn, mfaRequired := false, false
	if checked {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		descriptor, err = client.ReadTalkbackDescriptor(ctx, deviceID)
		signedIn, mfaRequired = client.Authenticated(), client.MFARequired()
	}
	s.mu.Lock()
	stale = stale || generation != s.connectionGeneration || client != s.client
	if stale {
		err = errors.New("connection settings changed; reload before checking the audio format")
	} else if checked {
		s.signedIn, s.mfaRequired = signedIn, mfaRequired
	}
	s.mu.Unlock()
	data := s.data(session)
	if data.ConnectionGeneration != generation {
		stale = true
		err = errors.New("connection settings changed; reload before checking the audio format")
	}
	status := http.StatusOK
	if checked && !stale {
		data.DescriptorDeviceID = deviceID
		if err == nil {
			data.DescriptorHTTPStatus = http.StatusOK
			data.TalkbackDescriptor = descriptor
		} else {
			var failure *protect.TalkbackDescriptorError
			if errors.As(err, &failure) {
				data.DescriptorHTTPStatus = failure.HTTPStatus
			}
		}
	}
	if err != nil {
		data.Error = "Audio-format diagnostic failed. " + err.Error()
		status = http.StatusBadGateway
		if !checked || stale {
			status = http.StatusUnprocessableEntity
		}
		s.logger.Warn("horn audio descriptor check failed", "http_status", data.DescriptorHTTPStatus, "error", err)
	} else {
		data.Notice = "Audio-format descriptor read. No audio stream was opened or device settings changed; the single-tone test uses 24 kHz Opus over WebRTC."
		s.logger.Info("horn audio descriptor checked", "http_status", data.DescriptorHTTPStatus)
	}
	s.render(w, r, data, status)
}

func (s *server) toneStatus(w http.ResponseWriter, _ *http.Request, _ auth.Session) {
	status := struct {
		Phase        string `json:"phase"`
		DeviceID     string `json:"device_id,omitempty"`
		Codec        string `json:"codec,omitempty"`
		FramesSent   int    `json:"frames_sent"`
		TotalFrames  int    `json:"total_frames"`
		Duration     int    `json:"duration"`
		Level        int    `json:"level"`
		Attempt      uint64 `json:"attempt,omitempty"`
		Notice       string `json:"notice,omitempty"`
		PreviewReady bool   `json:"preview_ready"`
	}{Phase: "idle"}
	s.mu.Lock()
	if operation := s.tone; operation != nil {
		status.Phase = operation.phase
		status.DeviceID = operation.deviceID
		status.Codec = operation.codec
		status.FramesSent = operation.framesSent
		status.TotalFrames = operation.totalFrames
		status.Duration = operation.duration
		status.Level = operation.level
		status.Attempt = operation.attempt
		status.PreviewReady = s.tonePreview != nil && s.tonePreview.attempt == operation.attempt
		if operation.authMode == protect.TalkbackAuthSession404 {
			status.Notice = toneCompatibilityNotice
		}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(status); err != nil {
		s.logger.Warn("writing tone status failed", "error", err)
	}
}

func (s *server) serveTonePreview(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	attempt, err := strconv.ParseUint(r.URL.Query().Get("attempt"), 10, 64)
	if err != nil || attempt == 0 {
		http.Error(w, "Invalid tone preview attempt.", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	preview := s.tonePreview
	s.mu.Unlock()
	if preview == nil || preview.attempt != attempt {
		http.Error(w, "Tone preview is no longer available.", http.StatusNotFound)
		return
	}
	preview.once.Do(func() {
		preview.wav, preview.err = audio.OpusPreviewWAV(preview.packets)
	})
	if preview.err != nil {
		s.logger.Warn("tone preview decoding failed", "error", preview.err)
		http.Error(w, "Unable to decode the generated tone.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeContent(w, r, "tone.wav", time.Time{}, bytes.NewReader(preview.wav))
}

func (s *server) beginTone(r *http.Request, cancel context.CancelFunc, options audio.ToneOptions) (*protect.Client, *toneSession, error) {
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
	s.tonePreview = nil
	operation := &toneSession{deviceID: deviceID, cancel: cancel, done: make(chan struct{}),
		phase: "preparing", duration: options.DurationSeconds, level: options.LevelPercent,
		attempt: s.toneAttempts, codec: "opus"}
	s.tone = operation
	return s.client, operation, nil
}

func (s *server) testTone(w http.ResponseWriter, r *http.Request, session auth.Session) {
	level, levelErr := strconv.Atoi(r.PostForm.Get("tone_level"))
	duration, durationErr := strconv.Atoi(r.PostForm.Get("tone_duration"))
	options := audio.ToneOptions{LevelPercent: level, DurationSeconds: duration}
	if levelErr != nil || durationErr != nil || options.Validate() != nil {
		data := s.data(session)
		data.Error = "Enter a whole-number tone level from 0 to 100 percent and duration from 1 to 30 seconds."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	if r.PostForm.Get("confirm_opus") != "yes" {
		data := s.data(session)
		data.Error = "Confirm that the Opus test may leave the horn's talkback format set to Opus; no automatic restore is attempted."
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	if r.PostForm.Has("startup_buffer") {
		data := s.data(session)
		data.Error = "The startup buffer experiment is not available for Opus/WebRTC. Reload the page before testing."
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
	client, operation, err := s.beginTone(r, cancel, options)
	deviceID := r.PostForm.Get("device_id")
	if err != nil {
		data := s.data(session)
		data.Error = err.Error()
		s.render(w, r, data, http.StatusUnprocessableEntity)
		return
	}
	encodeCtx, encodeCancel := context.WithTimeout(ctx, 10*time.Second)
	started := time.Now()
	s.logger.Info("horn audio test started", "attempt", operation.attempt, "phase", "preparing", "codec", "opus", "transport", "webrtc")
	frames, err := s.encodeOpusTone(encodeCtx, options)
	encodeCancel()
	talkbackStatus, talkbackBody := 0, ""
	if err == nil {
		s.mu.Lock()
		if !operation.stopped {
			s.tonePreview = &tonePreview{attempt: operation.attempt, deviceID: deviceID, packets: frames}
			operation.phase = "connecting"
			operation.totalFrames = len(frames)
		}
		s.mu.Unlock()
		s.logger.Info("horn audio test progress", "attempt", operation.attempt, "phase", "connecting")
		err = s.webRTCTone(ctx, client, deviceID, frames, func(progress protect.ToneProgress) {
			s.mu.Lock()
			previous := operation.phase
			if progress.Stage == "webrtc_talkback_body" && progress.TalkbackBody != "" {
				talkbackBody = progress.TalkbackBody
				s.logger.Info("horn WebRTC talkback response", "attempt", operation.attempt, "body_category", talkbackBody)
			}
			if progress.Stage == "webrtc_talkback" && progress.HTTPStatus != 0 {
				talkbackStatus = progress.HTTPStatus
			}
			if !operation.stopped {
				operation.phase = progress.Phase
				operation.framesSent = progress.FramesSent
				operation.totalFrames = progress.Total
			}
			phase := operation.phase
			s.mu.Unlock()
			if progress.Stage != "" && progress.HTTPStatus != 0 {
				s.logger.Info("horn WebRTC status", "attempt", operation.attempt, "stage", progress.Stage, "http_status", progress.HTTPStatus)
			}
			if phase != previous {
				s.logger.Info("horn audio test progress", "attempt", operation.attempt, "phase", phase,
					"frames_sent", progress.FramesSent, "total_frames", progress.Total)
			}
		})
	}
	s.mu.Lock()
	stopped := operation.stopped
	framesSent := operation.framesSent
	phase := operation.phase
	s.tone = nil
	s.signedIn = client.Authenticated()
	s.mfaRequired = client.MFARequired()
	close(operation.done)
	s.mu.Unlock()
	data := s.data(session)
	data.ToneDeviceID, data.ToneLevel, data.ToneDuration = deviceID, options.LevelPercent, options.DurationSeconds
	status := http.StatusOK
	logFields := []any{"attempt", operation.attempt, "phase", phase, "codec", "opus",
		"packets_sent", framesSent, "elapsed_ms", time.Since(started).Milliseconds(), "talkback_http_status", talkbackStatus, "talkback_body_category", talkbackBody}
	if stopped && (errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
		s.logger.Info("horn audio test stopped", logFields...)
		data.ToneResult = "stopped"
		data.Notice = "Audio test stopped. Buffered audio may briefly continue at the horn."
	} else if err != nil {
		data.ToneResult = "failed"
		logFields = append(logFields, "error", err)
		var setup *protect.TalkbackSetupError
		if errors.As(err, &setup) {
			logFields = append(logFields, "stage", setup.Stage, "http_status", setup.HTTPStatus)
		}
		data.Error = "Audio test failed. " + err.Error()
		var closed *protect.TalkbackClosedError
		if errors.As(err, &closed) {
			logFields = append(logFields, "close_status", closed.Code)
			data.Error += fmt.Sprintf(" Audio frames sent: %d.", framesSent)
		}
		s.logger.Warn("horn audio test failed", logFields...)
		data.Error += fmt.Sprintf(" Attempt: %d.", operation.attempt)
		status = http.StatusBadGateway
	} else {
		s.logger.Info("horn audio test completed", logFields...)
		data.ToneResult = "completed"
		data.Notice = "Test tone transmitted and audio transport closed. Confirm whether you heard it; transmission does not prove audible playback."
	}
	if talkbackStatus != 0 && (talkbackStatus < 200 || talkbackStatus >= 300) {
		notice := fmt.Sprintf("WebRTC talkback returned HTTP %d", talkbackStatus)
		if talkbackBody != "" {
			notice += " (response: " + strings.ReplaceAll(talkbackBody, "_", " ") + ")"
		}
		data.Notice = strings.TrimSpace(notice + "; the separately negotiated audio track may still transmit. " + data.Notice)
	}
	s.render(w, r, data, status)
}

func (s *server) stopTone(w http.ResponseWriter, r *http.Request, session auth.Session) {
	s.mu.Lock()
	stale := r.PostForm.Get("connection_generation") != strconv.FormatUint(s.connectionGeneration, 10)
	operation := s.tone
	matches := operation != nil && operation.deviceID == r.PostForm.Get("device_id")
	if !stale && matches {
		s.tone.stopped = true
		s.tone.phase = "stopping"
		s.tone.cancel()
	}
	s.mu.Unlock()
	stopTimedOut := false
	if !stale && matches {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		select {
		case <-operation.done:
		case <-ctx.Done():
			stopTimedOut = true
		}
	}
	data := s.data(session)
	status := http.StatusOK
	if stale {
		data.Error = "Connection settings changed; reload before stopping an audio test."
		status = http.StatusUnprocessableEntity
	} else if stopTimedOut {
		s.logger.Warn("audio stop did not finish within its deadline")
		data.Error = "Stop requested, but the audio session has not finished closing. Reload before testing again."
		status = http.StatusBadGateway
	} else if !matches {
		data.Notice = "No audio test is running on this horn."
	} else {
		data.ToneDeviceID = operation.deviceID
		data.ToneLevel, data.ToneDuration = operation.level, operation.duration
		data.ToneResult = "stopped"
		data.Notice = "Audio test stopped. Buffered audio may briefly continue at the horn."
		if operation.authMode == protect.TalkbackAuthSession404 {
			data.Notice = toneCompatibilityNotice + " " + data.Notice
		}
	}
	s.render(w, r, data, status)
}
