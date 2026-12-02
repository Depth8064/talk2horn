package config

import (
	"os"
	"path/filepath"
	"testing"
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
