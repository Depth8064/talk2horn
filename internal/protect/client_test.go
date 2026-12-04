package protect

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Depth8064/talk2horn/internal/config"
)

func TestDiscoveryAndBoundedReauthentication(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		t.Run(map[bool]string{false: "expired cookie", true: "permission denied"}[persistent], func(t *testing.T) {
			logins, reads := 0, 0
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					logins++
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "secret-token", Path: "/"})
					w.Header().Set("X-Updated-Csrf-Token", "csrf-value")
					return
				}
				if r.Method != "GET" || r.URL.Path != "/proxy/protect/api/bootstrap" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if cookie, err := r.Cookie("TOKEN"); err != nil || cookie.Value != "secret-token" || r.Header.Get("X-CSRF-Token") != "csrf-value" {
					t.Error("missing session headers")
				}
				reads++
				if persistent || reads == 1 {
					w.WriteHeader(403)
					io.WriteString(w, "private-upstream-body")
					return
				}
				io.WriteString(w, `{"speakers":[{"id":"s","name":"Horn","featureFlags":{"hasSpeaker":true}}],"cameras":[{"id":"c","name":"Camera","featureFlags":{"hasSpeaker":false}}],"chimes":[{"id":"h","name":"Chime"}]}`)
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "pager", Password: "secret", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			devices, err := client.Discover(context.Background())
			if logins != 2 || reads != 2 {
				t.Fatalf("retry counts %d %d", logins, reads)
			}
			if persistent {
				if err == nil || strings.Contains(err.Error(), "private-upstream-body") {
					t.Fatal("failure hidden or body leaked", err)
				}
			} else if err != nil || len(devices) != 3 || devices[0].SpeakerStatus() != "No" || devices[1].SpeakerStatus() != "Unknown" || devices[2].SpeakerStatus() != "Yes" {
				t.Fatal("incorrect devices", devices, err)
			}
		})
	}
}

func TestLoginFailureGuidance(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		want   string
	}{
		{"MFA challenge", 499, "multi-factor authentication may be required; use a dedicated local-only console account"},
		{"unauthorized", http.StatusUnauthorized, "Protect login returned HTTP 401"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Method != http.MethodPost || r.URL.Path != "/api/auth/login" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(test.status)
				io.WriteString(w, "private-upstream-body")
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "private-user", Password: "private-password", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.Discover(context.Background())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("login error = %v, want %q", err, test.want)
			}
			for _, secret := range []string{"private-upstream-body", "private-user", "private-password"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("login error exposed private data")
				}
			}
			if requests != 1 || client.loggedIn {
				t.Fatalf("failed login retried or accepted: requests=%d, loggedIn=%v", requests, client.loggedIn)
			}
		})
	}
}

func TestTLSRedirectAndDocumentFailures(t *testing.T) {
	for _, body := range []string{`{"speakers":[]}`, `{"speakers":null}`, `{"speakers":[{}]}`, `{}`, `{"speakers":[]} {}`} {
		t.Run(body, func(t *testing.T) {
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "token", Path: "/"})
					return
				}
				io.WriteString(w, body)
			}))
			defer console.Close()
			settings := config.Protect{Host: console.URL, Username: "pager", Password: "secret"}
			verified, err := NewClient(settings)
			if err != nil {
				t.Fatal(err)
			}
			defer verified.Close()
			if _, err := verified.Discover(context.Background()); err == nil {
				t.Fatal("trusted self-signed certificate without opt-in")
			}
			settings.InsecureTLS = true
			client, err := NewClient(settings)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.Discover(context.Background())
			if (err == nil) != (body == `{"speakers":[]}`) {
				t.Fatalf("document error %v", err)
			}
		})
	}
	redirects := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects++ }))
	defer target.Close()
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "pager", Password: "secret", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Discover(context.Background()); err == nil || redirects != 0 {
		t.Fatal("followed console redirect", err)
	}
}

func TestScopedIPv6ConsoleRoundTrip(t *testing.T) {
	for _, host := range []string{"https://[fe80::1%25eth0]:443", "[fe80::1%25eth0]:443"} {
		settings, err := Normalize(config.Protect{Host: host, Username: "pager", Password: "secret"})
		if err != nil {
			t.Fatal(err)
		}
		client, err := NewClient(settings)
		if err != nil {
			t.Fatal("normalized scoped IPv6 address cannot be reloaded", err)
		}
		client.Close()
		if client.base.String() != "https://[fe80::1%25eth0]:443" {
			t.Fatalf("IPv6 zone escaping lost: %s", client.base)
		}
	}
}

func TestDiscoveryBodySizeBoundary(t *testing.T) {
	const limit = 4 << 20
	const document = `{"speakers":[]}`
	atLimit := document + strings.Repeat(" ", limit-len(document))
	for _, test := range []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"at limit", atLimit, false},
		{"one byte over", atLimit + " ", true},
		{"trailing document past limit", atLimit + "{}", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/auth/login" {
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "token", Path: "/"})
					return
				}
				io.WriteString(w, test.body)
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "pager", Password: "secret", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.Discover(context.Background())
			if (err != nil) != test.wantErr {
				t.Fatalf("discovery error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}
