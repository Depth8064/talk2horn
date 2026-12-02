package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Depth8064/talk2horn/internal/auth"
	"github.com/Depth8064/talk2horn/internal/config"
)

func TestCheckHealth(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				t.Errorf("unexpected health path: %s", r.URL.Path)
			}
			w.WriteHeader(status)
		}))
		err := checkHealth(server.Listener.Addr().String())
		server.Close()
		if (err == nil) != (status == http.StatusOK) {
			t.Errorf("status %d: error = %v", status, err)
		}
	}
	if err := checkHealth("invalid"); err == nil {
		t.Error("expected invalid address error")
	}
}

func TestRunShutdown(t *testing.T) {
	cfg := lifecycleConfig(t, "127.0.0.1:0")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

func TestRunListenFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := run(context.Background(), lifecycleConfig(t, listener.Addr().String()), slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("expected listen error")
	}
}

func lifecycleConfig(t *testing.T, addr string) config.Config {
	t.Helper()
	cfg := config.Config{Addr: addr, DataDir: t.TempDir()}
	store, err := config.OpenStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("initial-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAdmin(config.Admin{PasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	return cfg
}
