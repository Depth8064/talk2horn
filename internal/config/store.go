package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"go.yaml.in/yaml/v3"
)

const maxSettingsBytes = 64 << 10

type Admin struct {
	PasswordHash string `yaml:"password_hash"`
	MustChange   bool   `yaml:"must_change_password"`
}

type Protect struct {
	Host        string `yaml:"host"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	InsecureTLS bool   `yaml:"insecure_tls"`
}

type Settings struct {
	Admin   Admin   `yaml:"admin"`
	Protect Protect `yaml:"protect"`
}

type Store struct {
	mu       sync.RWMutex
	path     string
	settings Settings
}

func OpenStore(directory string) (*Store, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create settings directory: %w", err)
	}
	store := &Store{path: filepath.Join(directory, "config.yaml")}
	file, err := os.Open(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open settings: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect settings: %w", err)
	}
	if info.Size() > maxSettingsBytes {
		return nil, errors.New("settings exceed the 64 KiB limit")
	}
	decoder := yaml.NewDecoder(io.LimitReader(file, maxSettingsBytes))
	decoder.KnownFields(true)
	if err := decoder.Decode(&store.settings); err != nil {
		return nil, errors.New("settings must contain valid YAML with supported keys")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("settings must contain one YAML document")
	}
	return store, nil
}

func (s *Store) Snapshot() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Store) SaveAdmin(admin Admin) error {
	return s.update(func(settings *Settings) { settings.Admin = admin })
}

func (s *Store) SaveProtect(protect Protect) error {
	return s.update(func(settings *Settings) { settings.Protect = protect })
}

func (s *Store) update(change func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	change(&next)
	data, err := yaml.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	if len(data) > maxSettingsBytes {
		return errors.New("settings exceed the 64 KiB limit")
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".config-*")
	if err != nil {
		return fmt.Errorf("prepare settings: %w", err)
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("write settings: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync settings: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close settings: %w", err)
	}
	if err := os.Rename(file.Name(), s.path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	s.settings = next
	return nil
}
