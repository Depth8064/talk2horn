package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	for _, tt := range []struct {
		name, addr, level string
		wantAddr          string
		wantLevel         slog.Level
		wantErr           bool
	}{
		{name: "defaults", wantAddr: "127.0.0.1:8080", wantLevel: slog.LevelInfo},
		{name: "overrides", addr: "127.0.0.1:9000", level: "debug", wantAddr: "127.0.0.1:9000", wantLevel: slog.LevelDebug},
		{name: "IPv6", addr: "[::1]:8080", wantAddr: "[::1]:8080", wantLevel: slog.LevelInfo},
		{name: "missing port", addr: "localhost", wantErr: true},
		{name: "invalid port", addr: ":http", wantErr: true},
		{name: "zero port", addr: ":0", wantErr: true},
		{name: "large port", addr: ":65536", wantErr: true},
		{name: "negative port", addr: ":-1", wantErr: true},
		{name: "invalid level", level: "verbose", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APP_ADDR", tt.addr)
			t.Setenv("APP_LOG_LEVEL", tt.level)
			t.Setenv("APP_ADMIN_PASSWORD_FILE", "")
			t.Setenv("APP_ADMIN_PASSWORD", "")
			t.Setenv("APP_COOKIE_SECURE", "true")
			got, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && (got.Addr != tt.wantAddr || got.LogLevel != tt.wantLevel) {
				t.Fatalf("Load() returned unexpected address or log level")
			}
		})
	}
}

func TestDeploymentSecretsAndCookiePolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bootstrap")
	if err := os.WriteFile(path, []byte("a-secret-file-password\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_ADDR", "127.0.0.1:8080")
	t.Setenv("APP_LOG_LEVEL", "")
	t.Setenv("APP_ADMIN_PASSWORD", "")
	t.Setenv("APP_ADMIN_PASSWORD_FILE", path)
	t.Setenv("APP_COOKIE_SECURE", "false")
	cfg, err := Load()
	if err != nil || cfg.BootstrapPassword != "a-secret-file-password" || cfg.SecureCookies {
		t.Fatal("secret file or local HTTP cookie policy not loaded", err)
	}
	t.Setenv("APP_ADMIN_PASSWORD", "conflicting-environment-password")
	if _, err := Load(); err == nil {
		t.Fatal("ambiguous password sources accepted")
	}
	t.Setenv("APP_ADMIN_PASSWORD", "")
	t.Setenv("APP_COOKIE_SECURE", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("invalid cookie policy accepted")
	}
}
