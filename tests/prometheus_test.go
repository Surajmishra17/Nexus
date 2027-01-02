package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexus/internal/observability"
	"nexus/internal/router"
)

// Optional native Prometheus test for hosts without Docker. Both listeners
// stay on loopback and all process data goes into the test directory.
func TestPrometheus(t *testing.T) {
	exe := os.Getenv("NEXUS_PROMETHEUS_EXE")
	if exe == "" {
		t.Skip("set NEXUS_PROMETHEUS_EXE to a trusted Prometheus binary")
	}
	m := observability.New(nil)
	gateway := m.HTTP(router.PublicMux())
	scrape := httptest.NewServer(m.Handler())
	defer scrape.Close()
	temp := t.TempDir()
	conf := fmt.Sprintf("global:\n  scrape_interval: 1s\n  scrape_timeout: 1s\nscrape_configs:\n  - job_name: nexus-gateway\n    static_configs:\n      - targets: ['%s']\n", scrape.Listener.Addr())
	if err := os.WriteFile(filepath.Join(temp, "prometheus.yml"), []byte(conf), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--web.listen-address="+addr, "--storage.tsdb.path=data", "--config.file=prometheus.yml")
	cmd.Dir = temp
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	query := func(expr string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/api/v1/query?query="+url.QueryEscape(expr), nil)
		if err != nil {
			return 0, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			body, _ := io.ReadAll(resp.Body)
			return 0, fmt.Errorf("%s", body)
		}
		var reply struct {
			Data struct{ Result []json.RawMessage }
		}
		err = json.NewDecoder(resp.Body).Decode(&reply)
		return len(reply.Data.Result), err
	}
	for {
		gateway.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/health", nil))
		n, err := query(`rate(nexus_http_requests_total{route="/health"}[1m]) > 0`)
		if err == nil && n == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no traffic data: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
	}
	if n, err := query(`up{job="nexus-gateway"} == 1`); err != nil || n != 1 {
		t.Fatal("target down", err)
	}
	data, err := os.ReadFile("../deployments/monitoring/grafana/dashboards/nexus-overview.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct{ Targets []struct{ Expr string } }
	}
	if err = json.Unmarshal(data, &dashboard); err != nil {
		t.Fatal(err)
	}
	replace := strings.NewReplacer("$__rate_interval", "1m", "$__range", "15m", "$instance", ".*", "$route", ".*", "$backend", ".*")
	total, nonempty := 0, 0
	for _, panel := range dashboard.Panels {
		for _, target := range panel.Targets {
			total++
			n, err := query(replace.Replace(target.Expr))
			if err != nil {
				t.Errorf("%s: %v", target.Expr, err)
			} else if n > 0 {
				nonempty++
			}
		}
	}
	t.Logf("%d of %d queries returned samples with public health traffic", nonempty, total)
	if nonempty == 0 {
		t.Fatal("empty dashboard")
	}
}
