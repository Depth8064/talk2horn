package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr              string
	LogLevel          slog.Level
	DataDir           string
	BootstrapPassword string
	SecureCookies     bool
}

func Load() (Config, error) {
	cfg := Config{Addr: "127.0.0.1:8080", LogLevel: slog.LevelInfo, DataDir: "data", SecureCookies: true}
	if value := os.Getenv("APP_ADDR"); value != "" {
		cfg.Addr = value
	}
	_, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return Config{}, fmt.Errorf("APP_ADDR must be host:port: %w", err)
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return Config{}, fmt.Errorf("APP_ADDR port must be between 1 and 65535")
	}
	if value := os.Getenv("APP_LOG_LEVEL"); value != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(value)); err != nil {
			return Config{}, fmt.Errorf("invalid APP_LOG_LEVEL: %w", err)
		}
	}
	if value := os.Getenv("APP_DATA_DIR"); value != "" {
		cfg.DataDir = value
	}
	cfg.BootstrapPassword = os.Getenv("APP_ADMIN_PASSWORD")
	if path := os.Getenv("APP_ADMIN_PASSWORD_FILE"); path != "" {
		if cfg.BootstrapPassword != "" {
			return Config{}, fmt.Errorf("set only one of APP_ADMIN_PASSWORD and APP_ADMIN_PASSWORD_FILE")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read administrator secret file: %w", err)
		}
		cfg.BootstrapPassword = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	}
	if value, ok := os.LookupEnv("APP_COOKIE_SECURE"); ok {
		cfg.SecureCookies, err = strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("APP_COOKIE_SECURE must be true or false")
		}
	}
	return cfg, nil
}
