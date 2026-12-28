package loadbalancer

import (
	"context"
	"log"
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
			previous := backend.IsAlive()
			backend.SetAlive(healthy)

			if previous != healthy {
				log.Printf(
					"Backend %s health changed: %t",
					backend.URL,
					healthy,
				)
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
