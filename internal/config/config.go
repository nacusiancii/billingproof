package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const DefaultServiceURL = "http://127.0.0.1:4300"

type Config struct {
	ServiceURL string `json:"serviceUrl"`
	APIKey     string `json:"apiKey"`
	CustomerID string `json:"customerId,omitempty"`
}

func DefaultPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("BILLINGPROOF_CONFIG")); custom != "" {
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".billingproof", "config.json"), nil
}

func StateDir() (string, error) {
	cfgPath, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Dir(cfgPath), nil
}

func Load() (*Config, error) {
	cfg := &Config{
		ServiceURL: DefaultServiceURL,
	}

	p, err := DefaultPath()
	if err == nil {
		data, readErr := os.ReadFile(p)
		if readErr == nil {
			_ = json.Unmarshal(data, cfg)
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return nil, readErr
		}
	}

	if envURL := strings.TrimSpace(os.Getenv("BILLINGPROOF_SERVICE_URL")); envURL != "" {
		cfg.ServiceURL = envURL
	}
	if envKey := strings.TrimSpace(os.Getenv("BILLINGPROOF_API_KEY")); envKey != "" {
		cfg.APIKey = envKey
	}
	if cfg.ServiceURL == "" {
		cfg.ServiceURL = DefaultServiceURL
	}
	cfg.ServiceURL = strings.TrimRight(cfg.ServiceURL, "/")
	return cfg, nil
}

func Save(cfg *Config) (string, error) {
	p, err := DefaultPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}
