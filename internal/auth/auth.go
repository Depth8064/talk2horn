package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const iterations = 600000
const Lifetime = 12 * time.Hour

func ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < 16 || len(password) > 1024 || strings.TrimSpace(password) == "" {
		return errors.New("use a password of at least 16 characters and at most 1024 bytes")
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return "pbkdf2-sha256$600000$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func ValidateHash(hash string) error {
	_, _, err := parseHash(hash)
	return err
}

func parseHash(hash string) ([]byte, []byte, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || parts[1] != "600000" {
		return nil, nil, errors.New("unsupported administrator password hash")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) != 16 {
		return nil, nil, errors.New("invalid administrator password salt")
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(key) != 32 {
		return nil, nil, errors.New("invalid administrator password hash")
	}
	return salt, key, nil
}

func VerifyPassword(hash, password string) (bool, error) {
	salt, expected, err := parseHash(hash)
	if err != nil {
		return false, err
	}
	if len(password) > 1024 {
		return false, nil
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(key, expected) == 1, nil
}

type Session struct {
	CSRF    string
	Expires time.Time
}

type attempt struct {
	count int
	until time.Time
}

type Manager struct {
	mu       sync.Mutex
	sessions map[[32]byte]Session
	attempts map[string]attempt
}

func NewManager() *Manager {
	return &Manager{sessions: make(map[[32]byte]Session), attempts: make(map[string]attempt)}
}

func token() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func (m *Manager) Create() (string, Session, error) {
	value, err := token()
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := token()
	if err != nil {
		return "", Session{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for key, session := range m.sessions {
		if !session.Expires.After(now) {
			delete(m.sessions, key)
		}
	}
	if len(m.sessions) >= 128 {
		return "", Session{}, errors.New("too many active administrator sessions")
	}
	session := Session{CSRF: csrf, Expires: now.Add(Lifetime)}
	m.sessions[sha256.Sum256([]byte(value))] = session
	return value, session, nil
}

func (m *Manager) Lookup(value string) (Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := sha256.Sum256([]byte(value))
	session, ok := m.sessions[key]
	if ok && !session.Expires.After(time.Now()) {
		delete(m.sessions, key)
		ok = false
	}
	return session, ok
}

func (m *Manager) Delete(value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, sha256.Sum256([]byte(value)))
}

func (m *Manager) InvalidateAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.sessions)
}

func (m *Manager) AllowLogin(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for key, record := range m.attempts {
		if !record.until.After(now) {
			delete(m.attempts, key)
		}
	}
	record, exists := m.attempts[ip]
	if !exists {
		if len(m.attempts) >= 1024 {
			return false
		}
		record.until = now.Add(time.Minute)
	}
	record.count++
	m.attempts[ip] = record
	return record.count <= 5
}

func CheckCSRF(expected, actual string) error {
	if expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) != 1 {
		return fmt.Errorf("invalid form token; reload the page and try again")
	}
	return nil
}
