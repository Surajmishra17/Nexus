package config

import (
	"os"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := LoadEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "shell")
	t.Setenv("CONFIG_REFRESH_INTERVAL", "")
	if err := os.Unsetenv("CONFIG_REFRESH_INTERVAL"); err != nil {
		t.Fatal(err)
	}
	data := "\uFEFFCONFIG_REFRESH_INTERVAL = \"3s\"\r\nDATABASE_URL = file\r\n"
	if err := os.WriteFile(".env", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadEnv(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DATABASE_URL") != "shell" || os.Getenv("CONFIG_REFRESH_INTERVAL") != "3s" {
		t.Fatal("unexpected .env parsing or precedence")
	}
}
