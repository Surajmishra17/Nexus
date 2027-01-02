package config

import (
	"errors"
	"os"
	"strings"
)

// LoadEnv reads simple KEY=value entries from the working directory.
// Only application settings are eligible, and the shell always wins.
func LoadEnv() error {
	data, err := os.ReadFile(".env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		switch key {
		case "ADMIN_ADDR", "CONSOLE_ORIGIN", "PROMETHEUS_URL", "ADMIN_UPSTREAM_PORTS":
		case "METRICS_ENABLED", "METRICS_ADDR", "LOG_LEVEL", "DATABASE_URL", "CONFIG_REFRESH_INTERVAL", "NEXUS_FREE_KEY_HASH", "NEXUS_PREMIUM_KEY_HASH":
		default:
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if err := os.Setenv(key, value); err != nil {
			return errors.New("cannot load " + key + " from .env")
		}
	}
	return nil
}
