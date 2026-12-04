package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestSettingsPersistenceAndFailedWrite(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAdmin(Admin{PasswordHash: "test-hash", MustChange: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProtect(Protect{Host: "https://console.test", Password: "private"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := OpenStore(dir)
	if err != nil || reloaded.Snapshot() != store.Snapshot() {
		t.Fatal("state did not persist", err)
	}
	before := store.Snapshot()
	path := filepath.Join(dir, "config.yaml")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAdmin(Admin{PasswordHash: "replacement"}); err == nil {
		t.Fatal("save to directory succeeded")
	}
	if store.Snapshot() != before {
		t.Fatal("failed write changed in-memory settings")
	}
}

func TestRejectInvalidSettings(t *testing.T) {
	for _, content := range []string{"unknown: secret-value", "admin: [invalid", "admin: {}\n---\nadmin: {}"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(dir); err == nil {
			t.Fatal("invalid settings accepted")
		}
	}
}

func TestSettingsSizeBoundary(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	settings := Settings{Protect: Protect{Password: "x"}}
	encoded, err := yaml.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	settings.Protect.Password = strings.Repeat("x", maxSettingsBytes-len(encoded)+1)
	encoded, err = yaml.Marshal(settings)
	if err != nil || len(encoded) != maxSettingsBytes {
		t.Fatalf("boundary fixture has %d bytes: %v", len(encoded), err)
	}
	if err := store.SaveProtect(settings.Protect); err != nil {
		t.Fatal("settings at limit rejected", err)
	}
	reloaded, err := OpenStore(dir)
	if err != nil || reloaded.Snapshot() != settings {
		t.Fatal("settings at limit cannot be reloaded", err)
	}
	settings.Protect.Password += "x"
	if err := store.SaveProtect(settings.Protect); err == nil {
		t.Fatal("oversized settings saved")
	}
	reloaded, err = OpenStore(dir)
	if err != nil || reloaded.Snapshot() != store.Snapshot() || len(store.Snapshot().Protect.Password) != len(settings.Protect.Password)-1 {
		t.Fatal("rejected save changed disk or memory state", err)
	}
}
