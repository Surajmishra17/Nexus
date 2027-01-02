package loadbalancer

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

func StartHealthChecks(
	ctx context.Context,
	backends []*Backend,
	interval time.Duration,
) {
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Second,
	}

	check := func() {
		for _, backend := range backends {
			req, err := http.NewRequestWithContext(
				ctx,
				http.MethodGet,
				backend.URL+"/health",
				nil,
			)

			if err != nil {
				backend.SetAlive(false)
				continue
			}

			response, err := client.Do(req)

			healthy := false

			if err == nil {
				healthy = response.StatusCode == http.StatusOK
				response.Body.Close()
			}

			if ctx.Err() != nil {
				return
			}
			if stats := backend.Breaker.Stats; stats != nil {
				result := "unhealthy"
				if healthy {
					result = "healthy"
				}
				stats.Checks.WithLabelValues(result).Inc()
			}
			previous := backend.IsAlive()
			backend.SetAlive(healthy)

			if previous != healthy {
				id := "direct"
				if stats := backend.Breaker.Stats; stats != nil {
					id = stats.ID
				}
				slog.Info("backend health changed", "event", "health_change", "backend_id", id, "healthy", healthy)
			}
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	check()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			check()
		}
	}
}
