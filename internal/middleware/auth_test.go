package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"nexus/internal/auth"
)

func TestAuthenticationAndAuthorization(t *testing.T) {

	store := auth.NewMemoryStore()

	freeKey, err := auth.GenerateAPIKey()

	if err != nil {
		t.Fatal(err)
	}

	premiumKey, err := auth.GenerateAPIKey()

	if err != nil {
		t.Fatal(err)
	}

	inactiveKey, err := auth.GenerateAPIKey()

	if err != nil {
		t.Fatal(err)
	}

	store.AddClient(
		auth.HashAPIKey(freeKey),
		auth.Client{
			ID:     "client-001",
			Plan:   "free",
			Active: true,
			Permissions: []string{
				"users:read",
			},
		},
	)

	store.AddClient(
		auth.HashAPIKey(premiumKey),
		auth.Client{
			ID:     "client-002",
			Plan:   "premium",
			Active: true,
			Permissions: []string{
				"users:read",
				"orders:read",
			},
		},
	)

	store.AddClient(
		auth.HashAPIKey(inactiveKey),
		auth.Client{
			ID:     "client-003",
			Active: false,
			Permissions: []string{
				"users:read",
			},
		},
	)

	tests := []struct {
		name       string
		key        string
		permission string
		expected   int
		clientID   string
	}{
		{
			name:       "Missing API key",
			key:        "",
			permission: "users:read",
			expected:   http.StatusUnauthorized,
		},
		{
			name:       "Invalid API key",
			key:        "invalid-key",
			permission: "users:read",
			expected:   http.StatusUnauthorized,
		},
		{
			name:       "Free client accessing users",
			key:        freeKey,
			permission: "users:read",
			expected:   http.StatusOK,
			clientID:   "client-001",
		},
		{
			name:       "Free client accessing orders",
			key:        freeKey,
			permission: "orders:read",
			expected:   http.StatusForbidden,
		},
		{
			name:       "Premium client accessing users",
			key:        premiumKey,
			permission: "users:read",
			expected:   http.StatusOK,
			clientID:   "client-002",
		},
		{
			name:       "Premium client accessing orders",
			key:        premiumKey,
			permission: "orders:read",
			expected:   http.StatusOK,
			clientID:   "client-002",
		},
		{
			name:       "Inactive client",
			key:        inactiveKey,
			permission: "users:read",
			expected:   http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {

			called := false

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {

					called = true

					client, ok := auth.ClientFromContext(
						r.Context(),
					)

					if !ok {
						t.Error("Missing client identity")
					}

					if client.ID != tt.clientID {
						t.Error("Unexpected client ID")
					}

					if r.Header.Get("X-API-Key") != "" {
						t.Error("API key was forwarded")
					}

					w.WriteHeader(http.StatusOK)
				},
			)

			handler := Chain(
				next,
				Authenticate(store),
				Authorize(tt.permission),
			)

			req := httptest.NewRequest(
				http.MethodGet,
				"/api/test/123",
				nil,
			)

			if tt.key != "" {
				req.Header.Set("X-API-Key", tt.key)
			}

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, req)

			if recorder.Code != tt.expected {

				t.Fatalf(
					"Expected status %d, got %d",
					tt.expected,
					recorder.Code,
				)
			}

			if called != (tt.expected == http.StatusOK) {
				t.Fatal("Unexpected backend invocation")
			}
		})
	}
}
