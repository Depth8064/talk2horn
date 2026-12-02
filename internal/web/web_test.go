package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Depth8064/talk2horn/internal/config"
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
	t.Helper()
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(response.Body.String())
	if len(match) != 2 {
		t.Fatalf("no csrf token in response %d: %s", response.Code, response.Body.String())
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
	for _, path := range []string{"/", "/settings/protect", "/protect/discover"} {
		method := "GET"
		if path != "/" {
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
		if got := b.request("POST", "/logout", form, headers); got.Code != 403 {
			t.Fatalf("unsafe mutation accepted: %d", got.Code)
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
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "private-session", Path: "/"})
			w.WriteHeader(200)
		case "/proxy/protect/api/bootstrap":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"speakers":[{"id":"horn-id","name":"<img src=x onerror=alert(1)>","type":"UP-Horn","featureFlags":{"hasSpeaker":false}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer console.Close()
	b := newBrowser(t)
	b.unlock()
	token := csrf(t, b.request("GET", "/", nil, nil))
	b.request("POST", "/settings/protect", url.Values{"csrf": {token}, "host": {console.URL}, "username": {"pager"}, "password": {"test-protect-secret"}, "insecure_tls": {"on"}}, nil)
	got := b.request("POST", "/protect/discover", url.Values{"csrf": {token}}, nil)
	if got.Code != 200 || !strings.Contains(got.Body.String(), "horn-id") || !strings.Contains(got.Body.String(), "&lt;img") ||
		strings.Contains(got.Body.String(), "<img src=x") || !strings.Contains(got.Body.String(), "<dd>No</dd>") ||
		strings.Contains(got.Body.String(), "private-session") {
		t.Fatalf("bad inventory: %d %s", got.Code, got.Body.String())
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
