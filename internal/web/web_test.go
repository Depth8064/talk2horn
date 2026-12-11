package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
	"github.com/Depth8064/talk2horn/internal/protect"
)

const initialPassword = "bootstrap-test-password"
const changedPassword = "a-new-administrator-password"

type browser struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
	cfg     config.Config
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	b := &browser{t: t, cfg: config.Config{DataDir: t.TempDir(), BootstrapPassword: initialPassword}}
	b.restart()
	return b
}

func (b *browser) restart() {
	b.t.Helper()
	handler, err := Handler(b.cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		b.t.Fatal(err)
	}
	b.handler, b.cookie = handler, nil
}

func (b *browser) request(method, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	b.t.Helper()
	request := httptest.NewRequest(method, "http://example.test"+path, strings.NewReader(form.Encode()))
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if b.cookie != nil {
		request.AddCookie(b.cookie)
	}
	response := httptest.NewRecorder()
	b.handler.ServeHTTP(response, request)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == sessionCookie {
			b.cookie = cookie
		}
	}
	return response
}

func (b *browser) login(password string) *httptest.ResponseRecorder {
	return b.request("POST", "/login", url.Values{"username": {"admin"}, "password": {password}}, nil)
}

func csrf(t *testing.T, response *httptest.ResponseRecorder) string {
	return hiddenValue(t, response, "csrf")
}

func hiddenValue(t *testing.T, response *httptest.ResponseRecorder, name string) string {
	t.Helper()
	match := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]+)"`).FindStringSubmatch(response.Body.String())
	if len(match) != 2 {
		t.Fatalf("no %s in response %d: %s", name, response.Code, response.Body.String())
	}
	return match[1]
}

func (b *browser) unlock() {
	b.t.Helper()
	if response := b.login(initialPassword); response.Header().Get("Location") != "/password" {
		b.t.Fatal("bootstrap login failed", response)
	}
	token := csrf(b.t, b.request("GET", "/password", nil, nil))
	response := b.request("POST", "/password", url.Values{
		"csrf": {token}, "current_password": {initialPassword}, "new_password": {changedPassword}, "confirm_password": {changedPassword},
	}, nil)
	if response.Header().Get("Location") != "/" {
		b.t.Fatal("password replacement failed", response.Body.String())
	}
}

func TestBootstrapAndRestart(t *testing.T) {
	b := newBrowser(t)
	if got := b.request("GET", "/", nil, nil); got.Code != 303 || got.Header().Get("Location") != "/login" {
		t.Fatal("unprotected home")
	}
	if got := b.request("GET", "/protect/tone-status", nil, nil); got.Code != 303 || got.Header().Get("Location") != "/login" {
		t.Fatal("unprotected tone status")
	}
	if got := b.request("GET", "/protect/tone-preview?attempt=1", nil, nil); got.Code != 303 || got.Header().Get("Location") != "/login" {
		t.Fatal("unprotected tone preview")
	}
	if got := b.login(initialPassword); got.Header().Get("Location") != "/password" {
		t.Fatal("missing forced replacement")
	}
	token := csrf(t, b.request("GET", "/password", nil, nil))
	if got := b.request("POST", "/password", url.Values{
		"csrf": {token}, "current_password": {initialPassword},
		"new_password": {initialPassword}, "confirm_password": {initialPassword},
	}, nil); got.Code != 422 {
		t.Fatal("bootstrap password reused as replacement")
	}
	for _, path := range []string{"/", "/protect/tone-status", "/settings/protect", "/protect/sign-in", "/protect/discover", "/protect/find-consoles", "/protect/audio-descriptor"} {
		method := "GET"
		if path != "/" && path != "/protect/tone-status" {
			method = "POST"
		}
		if got := b.request(method, path, nil, nil); got.Header().Get("Location") != "/password" {
			t.Fatalf("bootstrap can access %s", path)
		}
	}
	b.unlock()
	if got := b.request("GET", "/", nil, nil); got.Code != 200 || !strings.Contains(got.Body.String(), "Connect your space.") {
		t.Fatal("home unavailable")
	}
	b.restart()
	if got := b.login(initialPassword); got.Code != 401 {
		t.Fatal("environment reset changed password")
	}
	if got := b.login(changedPassword); got.Header().Get("Location") != "/" {
		t.Fatal("changed password not persisted")
	}
	b.cfg.BootstrapPassword = ""
	b.restart()
	if got := b.login(changedPassword); got.Code != 303 {
		t.Fatal("restart requires bootstrap value")
	}
}

func TestMutationAndSessionBoundaries(t *testing.T) {
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	for _, headers := range []map[string]string{nil, {"Origin": "https://attacker.invalid"}, {"Sec-Fetch-Site": "cross-site"}} {
		form := url.Values{}
		if headers != nil {
			form.Set("csrf", token)
		}
		for _, path := range []string{"/logout", "/protect/test-tone", "/protect/stop-tone"} {
			if got := b.request("POST", path, form, headers); got.Code != 403 {
				t.Fatalf("unsafe mutation accepted on %s: %d", path, got.Code)
			}
		}
	}
	old := b.cookie
	if got := b.request("POST", "/password", url.Values{
		"csrf": {token}, "current_password": {changedPassword}, "new_password": {"another-new-password"}, "confirm_password": {"another-new-password"},
	}, nil); got.Code != 303 {
		t.Fatal("rotation failed")
	}
	b.cookie = old
	if got := b.request("GET", "/", nil, map[string]string{"HX-Request": "true"}); got.Header().Get("HX-Redirect") != "/login" {
		t.Fatal("old session survived password replacement")
	}
	b.login("another-new-password")
	token = csrf(t, b.request("GET", "/", nil, nil))
	old = b.cookie
	b.request("POST", "/logout", url.Values{"csrf": {token}}, nil)
	b.cookie = old
	if got := b.request("GET", "/", nil, nil); got.Header().Get("Location") != "/login" {
		t.Fatal("logout token reusable")
	}
}

func TestRetiredMatrixRoutesAreNotRegistered(t *testing.T) {
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	if got := b.request("POST", "/protect/test-matrix", url.Values{"csrf": {token}}, nil); got.Code != http.StatusNotFound {
		t.Fatalf("retired matrix endpoint returned %d", got.Code)
	}
	if got := b.request("GET", "/protect/matrix-report", nil, nil); got.Code != http.StatusNotFound {
		t.Fatalf("retired matrix report returned %d", got.Code)
	}
}

func TestProtectPersistenceAndSecretBoundary(t *testing.T) {
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	form := url.Values{"csrf": {token}, "host": {"console.test"}, "username": {"pager"}, "password": {"protect-secret-never-render"}}
	got := b.request("POST", "/settings/protect", form, nil)
	if got.Code != 200 || strings.Contains(got.Body.String(), "protect-secret-never-render") {
		t.Fatal("save failed or disclosed password")
	}
	form.Set("password", "")
	form.Set("host", "other-console.test")
	if got := b.request("POST", "/settings/protect", form, nil); got.Code != 422 {
		t.Fatal("secret forwarded to changed host")
	}
	b.restart()
	b.login(changedPassword)
	got = b.request("GET", "/", nil, nil)
	if !strings.Contains(got.Body.String(), "https://console.test") || strings.Contains(got.Body.String(), "other-console.test") || strings.Contains(got.Body.String(), "protect-secret-never-render") {
		t.Fatal("incorrect persisted settings or leaked secret")
	}
	token = csrf(t, got)
	form.Set("csrf", token)
	form.Set("host", "console.test")
	form.Set("username", `<script>alert(1)</script>`)
	form.Set("password", "replacement-secret")
	for _, restore := range []bool{false, true} {
		headers := map[string]string{"HX-Request": "true"}
		if restore {
			headers["HX-History-Restore-Request"] = "true"
		}
		got = b.request("POST", "/settings/protect", form, headers)
		if got.Code != 200 || strings.Contains(got.Body.String(), "<script>alert(1)</script>") || !strings.Contains(got.Body.String(), "&lt;script&gt;") {
			t.Fatal("unescaped settings")
		}
		if strings.Contains(got.Body.String(), "<!doctype html>") != restore {
			t.Fatal("wrong partial/history representation")
		}
	}
}

func TestDiscoveryUI(t *testing.T) {
	var logins, inventories atomic.Int32
	var inventoryMode atomic.Int32
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-session", Path: "/"})
			w.WriteHeader(200)
		case "/proxy/protect/api/bootstrap":
			inventories.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if inventoryMode.Load() == 2 {
				io.WriteString(w, `{"speakers":[]}`)
				return
			}
			if inventoryMode.Load() == 1 {
				io.WriteString(w, `{"speakers":[{"id":"explicit-no-horn","type":"AI Horn Speaker","featureFlags":{"hasSpeaker":false}}]}`)
				return
			}
			if inventoryMode.Load() == 3 {
				io.WriteString(w, `{"speakers":[{"id":"unadopted-unknown","isAdopted":false},{"id":"unadopted-speaker","isAdopted":false,"featureFlags":{"hasSpeaker":true}},{"id":"adopted-offline","isAdopted":true,"state":"DISCONNECTED","isConnected":false},{"id":"unknown-adoption","featureFlags":{"hasSpeaker":true}}]}`)
				return
			}
			io.WriteString(w, `{"nvr":{"marketName":"UNVR-Pro","version":"7.4.114","firmwareVersion":"4.4.0","name":"private-console-name","host":"private-console-address","accessKey":"private-console-key"},"speakers":[{"id":"horn-id","name":"<img src=x onerror=alert(1)>","type":"AI Horn Speaker","modelKey":"speaker","firmwareVersion":"1.2.3","isAdopted":true,"isConnected":true,"speakerState":{"mode":"listen","privateKey":"private-mode-secret"},"accessKey":"private-diagnostic-secret"}],"cameras":[{"id":"camera-no","name":"private-camera-name","mac":"private-camera-mac","host":"private-camera-address","featureFlags":{"hasSpeaker":false}},{"id":"camera-yes","featureFlags":{"hasSpeaker":true}}],"chimes":[{"id":"unknown-chime"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer console.Close()
	b := newBrowser(t)
	if got := b.request("GET", "/protect/diagnostics", nil, nil); got.Header().Get("Location") != "/login" {
		t.Fatal("diagnostics accessible without application sign-in")
	}
	b.unlock()
	if got := b.request("GET", "/protect/diagnostics", nil, nil); got.Code != http.StatusUnprocessableEntity {
		t.Fatal("diagnostics claimed an inventory before discovery")
	}
	token := csrf(t, b.request("GET", "/", nil, nil))
	saved := b.request("POST", "/settings/protect", url.Values{"csrf": {token}, "host": {console.URL}, "username": {"pager"}, "password": {"test-protect-secret"}, "insecure_tls": {"on"}}, nil)
	form := url.Values{"csrf": {token}, "connection_generation": {hiddenValue(t, saved, "connection_generation")}}
	if got := b.request("POST", "/protect/discover", form, nil); got.Code != 422 || logins.Load() != 0 || inventories.Load() != 0 {
		t.Fatal("discovery performed initial sign-in")
	}
	if got := b.request("POST", "/protect/sign-in", nil, nil); got.Code != http.StatusForbidden {
		t.Fatal("Protect sign-in accepted without CSRF")
	}
	if got := b.request("POST", "/protect/sign-in", form, nil); got.Code != 200 || logins.Load() != 1 || inventories.Load() != 0 {
		t.Fatal("sign-in failed or fetched inventory")
	}
	got := b.request("POST", "/protect/discover", form, nil)
	if got.Code != 200 || !strings.Contains(got.Body.String(), "horn-id") || !strings.Contains(got.Body.String(), "&lt;img") ||
		strings.Contains(got.Body.String(), "<img src=x") || !strings.Contains(got.Body.String(), "Showing 3 of 4") ||
		strings.Contains(got.Body.String(), "camera-no") || !strings.Contains(got.Body.String(), "camera-yes") ||
		!strings.Contains(got.Body.String(), "unknown-chime") || !strings.Contains(got.Body.String(), "1.2.3") ||
		!strings.Contains(got.Body.String(), "<dd>speaker</dd>") || !strings.Contains(got.Body.String(), "<dt>Adopted</dt><dd>Yes</dd>") ||
		!strings.Contains(got.Body.String(), "<dt>Connected flag</dt><dd>Yes</dd>") ||
		!strings.Contains(got.Body.String(), "<dt>Reported speaker mode</dt><dd>listen</dd>") ||
		!strings.Contains(got.Body.String(), "<dt>Reported speaker mode</dt><dd>Unknown</dd>") ||
		strings.Contains(got.Body.String(), "private-session") || strings.Contains(got.Body.String(), "private-diagnostic-secret") {
		t.Fatalf("bad inventory: %d %s", got.Code, got.Body.String())
	}
	if !strings.Contains(got.Body.String(), "Device (ra-yes)") || !strings.Contains(got.Body.String(), "generated label") ||
		!strings.Contains(got.Body.String(), "7.4.114") || !strings.Contains(got.Body.String(), "UNVR-Pro") {
		t.Fatal("fallback labels or console diagnostics are missing")
	}
	beforeDiagnostics := inventories.Load()
	diagnostics := b.request("GET", "/protect/diagnostics", nil, nil)
	if diagnostics.Code != http.StatusOK || diagnostics.Header().Get("Content-Type") != "application/json" ||
		diagnostics.Header().Get("Cache-Control") != "no-store" || !strings.Contains(diagnostics.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("diagnostics download headers or response are incorrect")
	}
	var report struct {
		CapturedAt time.Time           `json:"captured_at"`
		Console    protect.ConsoleInfo `json:"console"`
		Devices    []map[string]any    `json:"devices"`
	}
	if err := json.Unmarshal(diagnostics.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Devices) != 4 || report.CapturedAt.IsZero() || report.Console.ProtectVersion != "7.4.114" ||
		report.Console.ReportedFirmwareVersion != "4.4.0" || inventories.Load() != beforeDiagnostics {
		t.Fatal("diagnostics omitted filtered devices or fetched new inventory")
	}
	flags := map[any]int{}
	modes := map[any]int{}
	for _, device := range report.Devices {
		flags[device["has_speaker"]]++
		modes[device["speaker_mode"]]++
		for _, key := range []string{"id", "name", "mac", "host", "accessKey", "featureFlags"} {
			if _, ok := device[key]; ok {
				t.Fatalf("diagnostics included unapproved field %s", key)
			}
		}
	}
	if flags[nil] != 2 || flags[false] != 1 || flags[true] != 1 {
		t.Fatal("diagnostics lost unknown/false/true speaker distinctions")
	}
	if modes["listen"] != 1 || modes[""] != 3 {
		t.Fatal("diagnostics did not preserve reported and unavailable speaker modes")
	}
	for _, private := range []string{"horn-id", "camera-no", "camera-yes", "unknown-chime", "private-", "test-protect-secret", "pager", "<img"} {
		if strings.Contains(diagnostics.Body.String(), private) {
			t.Fatalf("diagnostics leaked private data: %s", private)
		}
	}
	all := b.request("GET", "/?devices=all", nil, nil)
	if !strings.Contains(all.Body.String(), "camera-no") || !strings.Contains(all.Body.String(), "Showing 4 of 4") {
		t.Fatal("Show all lost hidden devices")
	}
	if got := b.request("GET", "/", nil, nil); strings.Contains(got.Body.String(), "camera-no") || !strings.Contains(got.Body.String(), "horn-id") {
		t.Fatal("filter changed the cached inventory or hid unknown speakers")
	}
	form.Set("devices", "all")
	if got := b.request("POST", "/protect/discover", form, nil); !strings.Contains(got.Body.String(), "camera-no") {
		t.Fatal("inventory refresh lost the selected filter")
	}
	inventoryMode.Store(3)
	form.Del("devices")
	got = b.request("POST", "/protect/discover", form, nil)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Showing 2 of 4") ||
		strings.Contains(got.Body.String(), "unadopted-") || !strings.Contains(got.Body.String(), "adopted-offline") ||
		!strings.Contains(got.Body.String(), "unknown-adoption") {
		t.Fatal("adoption filtering lost unknown/offline devices or retained explicitly unadopted devices")
	}
	beforeAll := inventories.Load()
	all = b.request("GET", "/?devices=all", nil, nil)
	if !strings.Contains(all.Body.String(), "unadopted-unknown") || !strings.Contains(all.Body.String(), "unadopted-speaker") ||
		!strings.Contains(all.Body.String(), "Showing 4 of 4") || inventories.Load() != beforeAll {
		t.Fatal("Show all did not restore cached unadopted devices")
	}
	diagnostics = b.request("GET", "/protect/diagnostics", nil, nil)
	if err := json.Unmarshal(diagnostics.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	unadopted := 0
	for _, device := range report.Devices {
		if device["is_adopted"] == false {
			unadopted++
		}
	}
	if diagnostics.Code != http.StatusOK || len(report.Devices) != 4 || unadopted != 2 {
		t.Fatal("diagnostics omitted or changed filtered unadopted devices")
	}
	if got := b.request("GET", "/", nil, nil); strings.Contains(got.Body.String(), "unadopted-") ||
		!strings.Contains(got.Body.String(), "Showing 2 of 4") {
		t.Fatal("adoption filter mutated the cached inventory")
	}
	inventoryMode.Store(1)
	form.Del("devices")
	if got := b.request("POST", "/protect/discover", form, nil); !strings.Contains(got.Body.String(), "All reported devices are hidden") ||
		!strings.Contains(got.Body.String(), "Showing 0 of 1") || strings.Contains(got.Body.String(), "explicit-no-horn") {
		t.Fatal("an explicit No was overridden by model or presented as empty inventory")
	}
	inventoryMode.Store(2)
	if got := b.request("POST", "/protect/discover", form, nil); got.Code != http.StatusOK {
		t.Fatal("empty inventory discovery failed")
	}
	if got := b.request("GET", "/protect/diagnostics", nil, nil); !strings.Contains(got.Body.String(), `"devices":[]`) {
		t.Fatal("empty diagnostic inventory is not an array")
	}
	b.request("POST", "/settings/protect", url.Values{
		"csrf": {token}, "host": {console.URL}, "username": {"pager"}, "password": {"test-protect-secret"}, "insecure_tls": {"on"},
	}, nil)
	if got := b.request("GET", "/protect/diagnostics", nil, nil); got.Code != http.StatusUnprocessableEntity {
		t.Fatal("connection save retained superseded diagnostics")
	}
}

func TestAuthenticatorVerificationUI(t *testing.T) {
	expire := false
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			var body struct {
				Token string `json:"token"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Token == "" {
				w.WriteHeader(499)
			} else if body.Token == "654321" {
				http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-mfa-session", Path: "/"})
			} else {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, "private-rejection-body")
			}
			return
		}
		if expire {
			expire = false
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"speakers":[{"id":"horn-after-mfa"}]}`)
	}))
	defer console.Close()
	var logs bytes.Buffer
	b := &browser{t: t, cfg: config.Config{DataDir: t.TempDir(), BootstrapPassword: initialPassword}}
	handler, err := Handler(b.cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	b.handler = handler
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	saved := b.request("POST", "/settings/protect", url.Values{
		"csrf": {token}, "host": {console.URL}, "username": {"account@example.test"},
		"password": {"private-account-password"}, "insecure_tls": {"on"},
		"sign_in": {"true"}, "mfa_code": {"654321"},
	}, nil)
	before, err := os.ReadFile(filepath.Join(b.cfg.DataDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"HX-Request": "true"}
	verify := func(code string) *httptest.ResponseRecorder {
		return b.request("POST", "/protect/sign-in", url.Values{
			"csrf": {token}, "mfa_code": {code}, "connection_generation": {hiddenValue(t, saved, "connection_generation")},
		}, headers)
	}
	challenge := saved
	if challenge.Code != http.StatusUnprocessableEntity || !strings.Contains(challenge.Body.String(), `name="mfa_code"`) {
		t.Fatal("MFA challenge not presented", challenge.Code, challenge.Body.String())
	}
	if got := b.request("GET", "/", nil, nil); !strings.Contains(got.Body.String(), `name="mfa_code"`) {
		t.Fatal("refresh lost pending verification")
	}
	if got := verify("111111"); got.Code != http.StatusUnprocessableEntity || strings.Contains(got.Body.String(), "111111") {
		t.Fatal("incorrect code was accepted or echoed")
	}
	if got := verify("654321"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Signed in to Protect") ||
		strings.Contains(got.Body.String(), "horn-after-mfa") ||
		strings.Contains(got.Body.String(), `name="mfa_code"`) {
		t.Fatal("MFA sign-in failed or fetched inventory")
	}
	discover := func() *httptest.ResponseRecorder {
		return b.request("POST", "/protect/discover", url.Values{
			"csrf": {token}, "connection_generation": {hiddenValue(t, saved, "connection_generation")},
		}, headers)
	}
	if got := discover(); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "horn-after-mfa") {
		t.Fatal("signed-in discovery failed")
	}
	expire = true
	if got := discover(); got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), `name="mfa_code"`) {
		t.Fatal("expired session did not request verification")
	}
	for range 3 {
		if got := verify("111111"); got.Code != http.StatusUnprocessableEntity {
			t.Fatal("unexpected verification response", got.Code)
		}
	}
	if got := verify("111111"); got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") != "60" {
		t.Fatal("verification attempts were not bounded")
	}
	after, err := os.ReadFile(filepath.Join(b.cfg.DataDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("verification changed persisted settings")
	}
	for _, secret := range []string{"111111", "654321", "private-account-password", "private-mfa-session", "private-rejection-body"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("verification logs exposed private data")
		}
	}
}

func TestAuthenticatorInventoryFailureDoesNotRequireAnotherCode(t *testing.T) {
	var logins, inventories atomic.Int32
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			if logins.Add(1) == 1 {
				w.WriteHeader(499)
			} else {
				http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-session", Path: "/"})
			}
			return
		}
		switch n := inventories.Add(1); {
		case n == 2:
			io.WriteString(w, `{"invalid`)
		case n < 7:
			w.WriteHeader(http.StatusInternalServerError)
		default:
			io.WriteString(w, `{"speakers":[{"id":"horn-after-retry"}]}`)
		}
	}))
	defer console.Close()
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	saved := b.request("POST", "/settings/protect", url.Values{
		"csrf": {token}, "host": {console.URL}, "username": {"pager"}, "password": {"private-password"}, "insecure_tls": {"on"},
	}, nil)
	form := url.Values{"csrf": {token}, "connection_generation": {hiddenValue(t, saved, "connection_generation")}}
	if got := b.request("POST", "/protect/sign-in", form, nil); !strings.Contains(got.Body.String(), `name="mfa_code"`) {
		t.Fatal("initial login did not request verification")
	}
	form.Set("mfa_code", "654321")
	got := b.request("POST", "/protect/sign-in", form, nil)
	if got.Code != http.StatusOK || inventories.Load() != 0 {
		t.Fatal("verification failed or loaded inventory")
	}
	form.Del("mfa_code")
	got = b.request("POST", "/protect/discover", form, nil)
	if got.Code != http.StatusBadGateway || strings.Contains(got.Body.String(), `name="mfa_code"`) ||
		!strings.Contains(got.Body.String(), "HTTP 500") {
		t.Fatal("post-login inventory failure retained MFA or hid the inventory error")
	}
	for i := range 6 {
		got = b.request("POST", "/protect/discover", form, nil)
		want := http.StatusBadGateway
		if i == 5 {
			want = http.StatusOK
		}
		if got.Code != want || strings.Contains(got.Body.String(), `name="mfa_code"`) {
			t.Fatal("inventory retry required verification or hit its limit", got.Code)
		}
	}
	if logins.Load() != 2 || inventories.Load() != 7 || !strings.Contains(got.Body.String(), "horn-after-retry") {
		t.Fatal("inventory retries did not reuse the authenticated console session")
	}
}

func TestAuthenticatorRejectsStaleConnectionForms(t *testing.T) {
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(499)
	}))
	defer first.Close()
	var secondRequests atomic.Int32
	second := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondRequests.Add(1)
		w.WriteHeader(499)
	}))
	defer second.Close()
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	settings := url.Values{
		"csrf": {token}, "host": {first.URL}, "username": {"pager"}, "password": {"private-password"}, "insecure_tls": {"on"},
	}
	saved := b.request("POST", "/settings/protect", settings, nil)
	oldGeneration := hiddenValue(t, saved, "connection_generation")
	challenge := b.request("POST", "/protect/sign-in", url.Values{
		"csrf": {token}, "connection_generation": {oldGeneration},
	}, nil)
	if challenge.Code != http.StatusUnprocessableEntity || !strings.Contains(challenge.Body.String(), `name="mfa_code"`) {
		t.Fatal("first console did not request MFA")
	}
	settings.Set("host", second.URL)
	saved = b.request("POST", "/settings/protect", settings, nil)
	for _, generation := range []string{oldGeneration, "", "invalid"} {
		got := b.request("POST", "/protect/sign-in", url.Values{
			"csrf": {token}, "connection_generation": {generation}, "mfa_code": {"654321"},
		}, nil)
		if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "settings changed") ||
			strings.Contains(got.Body.String(), "654321") || secondRequests.Load() != 0 {
			t.Fatal("stale or unbound code reached the replacement console", got.Code)
		}
	}
	got := b.request("POST", "/protect/sign-in", url.Values{
		"csrf": {token}, "connection_generation": {hiddenValue(t, saved, "connection_generation")},
	}, nil)
	if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), `name="mfa_code"`) || secondRequests.Load() != 1 {
		t.Fatal("fresh form could not discover the replacement console")
	}
}

func TestDiscoveryRejectsOverlapAndReplacedClientOutcomes(t *testing.T) {
	for _, challenge := range []bool{false, true} {
		name := "inventory after identical save"
		if challenge {
			name = "MFA after settings change away and back"
		}
		t.Run(name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var logins, inventories atomic.Int32
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					if logins.Add(1) == 1 && challenge {
						close(started)
						select {
						case <-release:
						case <-r.Context().Done():
							return
						}
					}
					if challenge {
						w.WriteHeader(499)
					} else {
						http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-session", Path: "/"})
					}
					return
				}
				if inventories.Add(1) == 1 && !challenge {
					close(started)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				io.WriteString(w, `{"speakers":[{"id":"superseded-horn"}]}`)
			}))
			defer console.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			b := newBrowser(t)
			b.unlock()
			token := csrf(t, b.request("GET", "/", nil, nil))
			settings := url.Values{
				"csrf": {token}, "host": {console.URL}, "username": {"pager"}, "password": {"private-password"}, "insecure_tls": {"on"},
			}
			saved := b.request("POST", "/settings/protect", settings, nil)
			form := url.Values{"csrf": {token}, "connection_generation": {hiddenValue(t, saved, "connection_generation")}}
			path := "/protect/sign-in"
			if !challenge {
				if got := b.request("POST", path, form, nil); got.Code != http.StatusOK {
					t.Fatal("initial sign-in failed")
				}
				path = "/protect/discover"
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- b.request("POST", path, form, nil) }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("discovery did not reach the simulated console")
			}
			overlap := b.request("POST", path, form, nil)
			if overlap.Code != http.StatusUnprocessableEntity || !strings.Contains(overlap.Body.String(), "already running") || logins.Load() != 1 {
				t.Fatal("overlapping discovery was not rejected before login")
			}
			if challenge {
				settings.Set("host", "https://other-console.test")
				if got := b.request("POST", "/settings/protect", settings, nil); got.Code != http.StatusOK {
					t.Fatal("intermediate connection save failed")
				}
				settings.Set("host", console.URL)
			}
			saved = b.request("POST", "/settings/protect", settings, nil)
			if saved.Code != http.StatusOK {
				t.Fatal("replacement connection save failed")
			}
			close(release)
			select {
			case got := <-done:
				if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "settings changed") ||
					strings.Contains(got.Body.String(), "superseded-horn") || strings.Contains(got.Body.String(), `name="mfa_code"`) {
					t.Fatal("superseded client restored inventory or MFA state")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("superseded discovery did not finish")
			}
			form.Set("connection_generation", hiddenValue(t, saved, "connection_generation"))
			got := b.request("POST", "/protect/sign-in", form, nil)
			if !challenge {
				if got.Code != http.StatusOK {
					t.Fatal("replacement sign-in failed")
				}
				got = b.request("POST", path, form, nil)
			}
			if logins.Load() != 2 || (challenge && got.Code != http.StatusUnprocessableEntity) ||
				(!challenge && got.Code != http.StatusOK) {
				t.Fatal("fresh discovery did not use a replacement client")
			}
		})
	}
}

func TestConsoleSearchAndSelection(t *testing.T) {
	b := newBrowser(t)
	if got := b.request("POST", "/protect/find-consoles", nil, nil); got.Header().Get("Location") != "/login" {
		t.Fatal("console discovery available without authentication")
	}
	b.unlock()
	if got := b.request("POST", "/protect/find-consoles", nil, nil); got.Code != http.StatusForbidden {
		t.Fatal("console discovery accepted without CSRF")
	}
	got := b.request("GET", "/?console=192.168.10.5", nil, nil)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `value="https://192.168.10.5"`) ||
		!strings.Contains(got.Body.String(), "not saved or contacted") {
		t.Fatal("selection did not populate connection form")
	}
	if got := b.request("GET", "/", nil, nil); strings.Contains(got.Body.String(), "https://192.168.10.5") {
		t.Fatal("selection persisted connection without confirmation")
	}
	for _, address := range []string{"127.0.0.1", "224.0.0.1", "https://attacker.invalid", "not-an-address"} {
		if got := b.request("GET", "/?console="+url.QueryEscape(address), nil, nil); got.Code != http.StatusUnprocessableEntity {
			t.Fatalf("accepted invalid selected address %q", address)
		}
	}
	store, err := config.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pages, err := template.ParseFS(content, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{
		store: store, pages: pages, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		searchSlots: make(chan struct{}, 1),
		findConsoles: func(context.Context) ([]protect.Console, error) {
			return []protect.Console{{Address: "192.168.10.5", Name: "<script>console</script>", Model: "UNVR-Pro"}}, nil
		},
	}
	request := httptest.NewRequest("POST", "http://example.test/protect/find-consoles", nil)
	request.Header.Set("HX-Request", "true")
	response := httptest.NewRecorder()
	s.searchConsoles(response, request, auth.Session{})
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/?console=192.168.10.5") ||
		strings.Contains(response.Body.String(), "<script>") || !strings.Contains(response.Body.String(), "&lt;script&gt;") ||
		strings.Contains(response.Body.String(), `id="workspace"`) {
		t.Fatal("unsafe or incorrect console search fragment", response.Body.String())
	}
	s.findConsoles = func(context.Context) ([]protect.Console, error) {
		return nil, errors.New("test socket failure")
	}
	response = httptest.NewRecorder()
	s.searchConsoles(response, request, auth.Session{})
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "test socket failure") {
		t.Fatal("discovery error hidden")
	}
	s.searchSlots <- struct{}{}
	response = httptest.NewRecorder()
	s.searchConsoles(response, request, auth.Session{})
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "already running") {
		t.Fatal("concurrent discovery was not rejected")
	}
}

func TestPublicRoutesAndCookiePolicy(t *testing.T) {
	b := newBrowser(t)
	for _, test := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/healthz", 200}, {"HEAD", "/healthz", 200}, {"POST", "/healthz", 405},
		{"GET", "/login", 200}, {"GET", "/missing", 404}, {"GET", "/static/app.js", 200}, {"GET", "/static/htmx.min.js", 200},
	} {
		got := b.request(test.method, test.path, nil, nil)
		if got.Code != test.status {
			t.Fatalf("%s %s: %d", test.method, test.path, got.Code)
		}
		if got.Header().Get("Content-Security-Policy") == "" || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing security headers")
		}
	}
	b.cfg.SecureCookies = true
	b.restart()
	b.login(initialPassword)
	if !b.cookie.Secure || !b.cookie.HttpOnly || b.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("insecure session cookie")
	}
	for range 5 {
		b.login("incorrect")
	}
	if got := b.login("incorrect"); got.Code != 429 {
		t.Fatal("login attempts unbounded")
	}
}

func TestFreshInstallationRequiresSecret(t *testing.T) {
	_, err := Handler(config.Config{DataDir: t.TempDir()}, slog.Default())
	if err == nil {
		t.Fatal("started without bootstrap password")
	}
}
