package protect

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/config"
)

func TestReadTalkbackDescriptor(t *testing.T) {
	const valid = `{"typeFmt":"aac","typeIn":"serverudp","bindPort":7004,"samplingRate":32000,"channels":1,"bitsPerSample":16,"token":"private-token","host":"private-address"}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"reported format", 200, valid, true},
		{"optional fields absent", 200, `{"typeFmt":"opus","samplingRate":24000,"channels":1}`, true},
		{"partial format", 200, `{"typeFmt":"aac"}`, true},
		{"exact size limit", 200, valid + strings.Repeat(" ", (16<<10)-len(valid)), true},
		{"too large", 200, valid + strings.Repeat(" ", (16<<10)+1-len(valid)), false},
		{"unavailable", 404, "private-response", false},
		{"unauthorized", 401, "private-response", false},
		{"forbidden", 403, "private-response", false},
		{"server failure", 500, "private-response", false},
		{"redirect", 302, "private-response", false},
		{"null", 200, `null`, false},
		{"missing fields", 200, `{}`, false},
		{"malformed", 200, `{`, false},
		{"trailing document", 200, valid + `{}`, false},
		{"invalid rate", 200, `{"typeFmt":"aac","samplingRate":0,"channels":1}`, false},
		{"invalid channels", 200, `{"typeFmt":"aac","samplingRate":24000,"channels":-1}`, false},
		{"invalid port", 200, `{"typeFmt":"aac","samplingRate":24000,"channels":1,"bindPort":65536}`, false},
		{"invalid sample depth", 200, `{"typeFmt":"aac","samplingRate":24000,"channels":1,"bitsPerSample":0}`, false},
		{"untrusted label", 200, `{"typeFmt":"<script>private-response</script>","samplingRate":24000,"channels":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins, reads, redirected atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
			}))
			defer other.Close()
			console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/auth/login":
					logins.Add(1)
					http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture-session", Path: "/"})
					w.Header().Set("X-CSRF-Token", "fixture-csrf")
				case "/proxy/protect/api/talkback/speaker/horn & id":
					reads.Add(1)
					cookie, err := r.Cookie("TOKEN")
					if r.Method != http.MethodGet || r.URL.RawQuery != "" || cookie == nil || err != nil ||
						cookie.Value != "fixture-session" || r.Header.Get("X-CSRF-Token") != "fixture-csrf" {
						t.Error("descriptor did not reuse the signed-in REST request policy")
					}
					if tc.status == 302 {
						w.Header().Set("Location", other.URL)
					}
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.body)
				default:
					t.Error("descriptor opened a stream or used an unexpected endpoint")
					w.WriteHeader(500)
				}
			}))
			defer console.Close()
			client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.SignIn(context.Background(), ""); err != nil {
				t.Fatal(err)
			}
			descriptor, err := client.ReadTalkbackDescriptor(context.Background(), "horn & id")
			if tc.ok {
				if err != nil || descriptor == nil {
					t.Fatalf("reported format was not returned: %+v, %v", descriptor, err)
				}
				if tc.name == "partial format" {
					if descriptor.TypeFmt != "aac" || descriptor.SamplingRate != nil || descriptor.Channels != nil {
						t.Fatal("missing format fields were inferred")
					}
				} else if tc.name == "optional fields absent" {
					if descriptor.TypeFmt != "opus" || descriptor.BindPort != nil || descriptor.TypeIn != "" || descriptor.BitsPerSample != nil {
						t.Fatal("missing fields were inferred")
					}
				} else if descriptor.TypeFmt != "aac" || descriptor.SamplingRate == nil || *descriptor.SamplingRate != 32000 ||
					descriptor.Channels == nil || *descriptor.Channels != 1 ||
					descriptor.BindPort == nil || *descriptor.BindPort != 7004 {
					t.Fatal("reported format was replaced by encoder defaults")
				}
				body, err := json.Marshal(descriptor)
				if err != nil || strings.Contains(string(body), "private-") {
					t.Fatal("descriptor included unapproved response fields")
				}
			} else {
				var failure *TalkbackDescriptorError
				if descriptor != nil || !errors.As(err, &failure) || failure.HTTPStatus != tc.status ||
					strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), console.URL) {
					t.Fatalf("unsafe or incorrect descriptor failure: %v", err)
				}
			}
			refused := tc.status == 401 || tc.status == 403
			if client.Authenticated() == refused || logins.Load() != 1 || reads.Load() != 1 || redirected.Load() != 0 {
				t.Fatal("descriptor retried, followed a redirect or changed sign-in state incorrectly")
			}
			if refused {
				if _, err := client.ReadTalkbackDescriptor(context.Background(), "horn & id"); err == nil || reads.Load() != 1 {
					t.Fatal("refused session was reused without explicit sign-in")
				}
			}
		})
	}
}

func TestReadTalkbackDescriptorGuardsAndCancellation(t *testing.T) {
	started := make(chan struct{})
	var requests atomic.Int32
	console := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/api/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "fixture-session", Path: "/"})
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer console.Close()
	client, err := NewClient(config.Protect{Host: console.URL, Username: "fixture", Password: "fixture", InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.ReadTalkbackDescriptor(context.Background(), "horn"); err == nil || requests.Load() != 0 {
		t.Fatal("descriptor implicitly signed in")
	}
	if err := client.SignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", ".", "..", "../other", `horn\other`, strings.Repeat("x", 257)} {
		if _, err := client.ReadTalkbackDescriptor(context.Background(), id); err == nil || requests.Load() != 1 {
			t.Fatal("invalid selection contacted Protect")
		}
	}
	base := client.http.Transport
	client.http.Transport = talkbackRoundTripper(func(r *http.Request) (*http.Response, error) {
		response, err := base.RoundTrip(r)
		if err == nil {
			response.Body = &talkbackBodySignal{ReadCloser: response.Body, started: started}
		}
		return response, err
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.ReadTalkbackDescriptor(ctx, "horn")
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("descriptor did not begin reading the response")
	}
	var failure *TalkbackDescriptorError
	if err := <-done; !errors.Is(err, context.Canceled) || !errors.As(err, &failure) || failure.HTTPStatus != 200 {
		t.Fatalf("after-header cancellation lost its status or identity: %v", err)
	}
}
