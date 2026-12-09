package protect

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Depth8064/talk2horn/internal/config"
)

type Device struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	ModelKey        string `json:"modelKey"`
	MAC             string `json:"mac"`
	Host            string `json:"host"`
	State           string `json:"state"`
	FirmwareVersion string `json:"firmwareVersion"`
	IsAdopted       *bool  `json:"isAdopted"`
	IsConnected     *bool  `json:"isConnected"`
	HasSpeaker      *bool  `json:"-"`
	FeatureFlags    struct {
		HasSpeaker *bool `json:"hasSpeaker"`
	} `json:"featureFlags"`
	SpeakerState struct {
		Mode string `json:"mode"`
	} `json:"speakerState"`
	Resource string `json:"-"`
}

type Client struct {
	base        *url.URL
	settings    config.Protect
	http        *http.Client
	mu          sync.Mutex
	loggedIn    bool
	mfaRequired bool
	csrf        string
	consoleInfo ConsoleInfo
}

type ConsoleInfo struct {
	Model                   string `json:"model"`
	ProtectVersion          string `json:"protect_version"`
	ReportedFirmwareVersion string `json:"reported_firmware_version"`
}

var ErrMFARequired = errors.New("Protect sign-in requires a current six-digit authenticator code")

func (d Device) ReportedName() string { return strings.TrimSpace(d.Name) }

func (d Device) DisplayName() string {
	if name := d.ReportedName(); name != "" {
		return name
	}
	model := strings.TrimSpace(d.Type)
	if model == "" {
		model = strings.TrimSpace(d.ModelKey)
	}
	if model == "" {
		model = "Device"
	}
	id := []rune(d.ID)
	if len(id) > 6 {
		id = id[len(id)-6:]
	}
	return model + " (" + string(id) + ")"
}

func (c *Client) ConsoleInfo() ConsoleInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.consoleInfo
}

func (d Device) SpeakerStatus() string {
	return reportedBool(d.HasSpeaker)
}

func (d Device) AdoptionStatus() string   { return reportedBool(d.IsAdopted) }
func (d Device) ConnectionStatus() string { return reportedBool(d.IsConnected) }

func reportedBool(value *bool) string {
	if value == nil {
		return "Unknown"
	}
	if *value {
		return "Yes"
	}
	return "No"
}

func Normalize(settings config.Protect) (config.Protect, error) {
	settings.Host = strings.TrimSpace(settings.Host)
	settings.Username = strings.TrimSpace(settings.Username)
	if !strings.Contains(settings.Host, "://") {
		settings.Host = "https://" + settings.Host
	}
	base, err := url.Parse(settings.Host)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		(base.Path != "" && base.Path != "/") || base.RawQuery != "" || base.Fragment != "" {
		return config.Protect{}, errors.New("Protect address must be an HTTPS console address without credentials or a path")
	}
	if settings.Username == "" || len(settings.Username) > 256 || settings.Password == "" || len(settings.Password) > 1024 {
		return config.Protect{}, errors.New("provide a Protect username and password")
	}
	settings.Host = (&url.URL{Scheme: "https", Host: base.Host}).String()
	return settings, nil
}

func NewClient(settings config.Protect) (*Client, error) {
	settings, err := Normalize(settings)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(settings.Host)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: settings.InsecureTLS, // Explicit operator opt-in for self-signed consoles.
	}
	return &Client{
		base: base, settings: settings,
		http: &http.Client{Timeout: 10 * time.Second, Transport: transport, Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) login(ctx context.Context, code string) error {
	body, err := json.Marshal(struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		RememberMe bool   `json:"rememberMe"`
		Token      string `json:"token,omitempty"`
	}{c.settings.Username, c.settings.Password, true, code})
	if err != nil {
		return err
	}
	response, err := c.request(ctx, "POST", "/api/auth/login", body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == 499 {
		c.mfaRequired = true
		if code != "" {
			return fmt.Errorf("%w; the code was not accepted, try a fresh code", ErrMFARequired)
		}
		return ErrMFARequired
	}
	if response.StatusCode != http.StatusOK {
		if code != "" && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden) {
			c.mfaRequired = true
			return fmt.Errorf("%w; login was refused (HTTP %d), check the credentials and code", ErrMFARequired, response.StatusCode)
		}
		return fmt.Errorf("Protect login returned HTTP %d", response.StatusCode)
	}
	for _, cookie := range c.http.Jar.Cookies(c.base) {
		if cookie.Name == "TOKEN" && cookie.Value != "" {
			c.loggedIn = true
			c.mfaRequired = false
			return nil
		}
	}
	return errors.New("Protect login did not provide a session cookie")
}

func (c *Client) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	return c.requestWithQuery(ctx, method, path, nil, body)
}

func (c *Client) requestWithQuery(ctx context.Context, method, path string, query url.Values, body []byte) (*http.Response, error) {
	endpoint := c.base.ResolveReference(&url.URL{Path: path, RawQuery: query.Encode()})
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("unable to create Protect request")
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" {
		request.Header.Set("X-CSRF-Token", c.csrf)
	}
	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, errors.New("Protect request canceled")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("Protect request timed out")
		}
		return nil, errors.New("unable to reach Protect; check its address, network access, and TLS certificate")
	}
	if value := response.Header.Get("X-Updated-Csrf-Token"); value != "" {
		c.csrf = value
	} else if value := response.Header.Get("X-CSRF-Token"); value != "" {
		c.csrf = value
	}
	return response, nil
}

func (c *Client) Discover(ctx context.Context) ([]Device, error) {
	return c.DiscoverWithMFA(ctx, "")
}

func (c *Client) MFARequired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mfaRequired
}

func (c *Client) Authenticated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loggedIn
}

func validateCode(code string) error {
	if code != "" && (len(code) != 6 || strings.ContainsFunc(code, func(r rune) bool { return r < '0' || r > '9' })) {
		return fmt.Errorf("%w; enter exactly six digits", ErrMFARequired)
	}
	return nil
}

func (c *Client) SignIn(ctx context.Context, code string) error {
	if err := validateCode(code); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signIn(ctx, code)
}

func (c *Client) signIn(ctx context.Context, code string) error {
	if c.loggedIn {
		return nil
	}
	if c.mfaRequired && code == "" {
		return ErrMFARequired
	}
	return c.login(ctx, code)
}

func (c *Client) DiscoverWithMFA(ctx context.Context, code string) ([]Device, error) {
	if err := validateCode(code); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn {
		if err := c.signIn(ctx, code); err != nil {
			return nil, err
		}
		code = ""
	}
	devices, status, err := c.discover(ctx)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		c.loggedIn = false
		if err := c.login(ctx, code); err != nil {
			return nil, err
		}
		devices, _, err = c.discover(ctx)
	}
	return devices, err
}

func (c *Client) discover(ctx context.Context) ([]Device, int, error) {
	response, err := c.request(ctx, "GET", "/proxy/protect/api/bootstrap", nil)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, response.StatusCode, fmt.Errorf("Protect discovery returned HTTP %d", response.StatusCode)
	}
	const maxDiscoveryBytes = 4 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDiscoveryBytes+1))
	if err != nil {
		return nil, 0, errors.New("unable to read Protect discovery document")
	}
	if len(body) > maxDiscoveryBytes {
		return nil, 0, errors.New("Protect discovery document exceeds the 4 MiB limit")
	}
	var data map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&data); err != nil || data == nil {
		return nil, 0, errors.New("Protect returned an invalid discovery document")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, 0, errors.New("Protect discovery document contains trailing data")
	}
	var devices []Device
	seen := make(map[string]bool)
	collections := 0
	for _, resource := range []string{"speakers", "cameras", "chimes"} {
		raw, ok := data[resource]
		if !ok {
			continue
		}
		collections++
		var collection []Device
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &collection) != nil {
			return nil, 0, fmt.Errorf("Protect returned an invalid %s collection", resource)
		}
		for _, device := range collection {
			if device.ID == "" {
				return nil, 0, fmt.Errorf("Protect returned a %s device without an ID", resource)
			}
			if seen[device.ID] {
				continue
			}
			seen[device.ID] = true
			device.Resource = resource
			device.HasSpeaker = device.FeatureFlags.HasSpeaker
			devices = append(devices, device)
		}
	}
	if collections == 0 {
		return nil, 0, errors.New("Protect returned no supported device collections; check permissions and firmware compatibility")
	}
	var nvr struct {
		MarketName      string `json:"marketName"`
		Type            string `json:"type"`
		ModelKey        string `json:"modelKey"`
		Version         string `json:"version"`
		FirmwareVersion string `json:"firmwareVersion"`
	}
	if raw, ok := data["nvr"]; ok {
		if err := json.Unmarshal(raw, &nvr); err != nil {
			return nil, 0, errors.New("Protect returned invalid console metadata")
		}
	}
	model := nvr.MarketName
	if model == "" {
		model = nvr.Type
	}
	if model == "" {
		model = nvr.ModelKey
	}
	c.consoleInfo = ConsoleInfo{Model: model, ProtectVersion: nvr.Version, ReportedFirmwareVersion: nvr.FirmwareVersion}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Name == devices[j].Name {
			return devices[i].ID < devices[j].ID
		}
		return devices[i].Name < devices[j].Name
	})
	return devices, 0, nil
}
