package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestConfirmationRetries(t *testing.T) {
	first, second := strings.Repeat("x", 15), strings.Repeat("y", 18)
	inputs := []string{first, second, second, second}
	var out bytes.Buffer
	hash, err := confirmedPassword(&out, func() ([]byte, error) {
		if len(inputs) == 0 {
			return nil, io.EOF
		}
		value := inputs[0]
		inputs = inputs[1:]
		return []byte(value), nil
	})
	if err != nil || len(inputs) != 0 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(second)) != nil || strings.Contains(out.String(), first) || strings.Contains(out.String(), second) {
		t.Fatal("expected private confirmation with retry")
	}
}

func TestPromptRetriesWithoutEcho(t *testing.T) {
	inputs := []string{"", "short", strings.Repeat("x", 73), strings.Repeat("y", 12)}
	var out bytes.Buffer
	i := 0
	got, err := prompt(&out, func() ([]byte, error) {
		if i == len(inputs) {
			return nil, io.EOF
		}
		i++
		return []byte(inputs[i-1]), nil
	})
	if err != nil || string(got) != inputs[3] || strings.Count(out.String(), "Try again") != 3 {
		t.Fatal("expected three retries followed by a valid password")
	}
	for _, input := range inputs[1:] {
		if strings.Contains(out.String(), input) {
			t.Fatal("prompt exposed password input")
		}
	}
}

func TestPromptReadFailure(t *testing.T) {
	if _, err := prompt(io.Discard, func() ([]byte, error) {
		return nil, errors.New("terminal unavailable")
	}); err == nil {
		t.Fatal("expected terminal error")
	}
}
