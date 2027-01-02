package tests

import (
	"encoding/json"
	"os"
	"testing"

	"go.yaml.in/yaml/v2"
)

func TestMonitoringFiles(t *testing.T) {
	for _, path := range []string{"compose.yaml", "prometheus/prometheus.yml", "prometheus/alerts.yml", "grafana/provisioning/datasources/prometheus.yml", "grafana/provisioning/dashboards/dashboards.yml", "grafana/dashboards/nexus-overview.json"} {
		data, err := os.ReadFile("../deployments/monitoring/" + path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if path[len(path)-4:] == "json" {
			err = json.Unmarshal(data, &cfg)
		} else {
			err = yaml.Unmarshal(data, &cfg)
		}
		if err != nil || len(cfg) == 0 {
			t.Fatal(path, err)
		}
	}
}
