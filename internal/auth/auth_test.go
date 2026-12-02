package auth

import (
	"crypto/sha256"
	"testing"
	"time"
)

func TestPasswordHashing(t *testing.T) {
	first, err := HashPassword("a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword("a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("salt reused")
	}
	for password, want := range map[string]bool{"a-long-test-password": true, "incorrect": false} {
		got, err := VerifyPassword(first, password)
		if err != nil || got != want {
			t.Fatalf("verification: %v %v", got, err)
		}
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("weak bootstrap password accepted")
	}
	if _, err := VerifyPassword("broken", "password"); err == nil {
		t.Fatal("corrupt hash accepted")
	}
}

func TestSessionExpiryCapacityAndInvalidation(t *testing.T) {
	manager := NewManager()
	token, session, err := manager.Create()
	if err != nil {
		t.Fatal(err)
	}
	session.Expires = time.Now().Add(-time.Second)
	manager.sessions[sha256.Sum256([]byte(token))] = session
	if _, ok := manager.Lookup(token); ok {
		t.Fatal("expired session accepted")
	}
	for range 128 {
		if _, _, err := manager.Create(); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := manager.Create(); err == nil {
		t.Fatal("session storage unbounded")
	}
	manager.InvalidateAll()
	if _, _, err := manager.Create(); err != nil {
		t.Fatal(err)
	}
}
