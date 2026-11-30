package exporter

import (
	"os"
	"regexp"
	"testing"
)

// Every metric the Grafana dashboard queries must be one the exporter defines.
func TestDashboardUsesDefinedMetrics(t *testing.T) {
	src, err := os.ReadFile("metrics.go")
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`desc\("([a-z0-9_]+)"`).FindAllSubmatch(src, -1) {
		defined[ns+string(m[1])] = true
	}
	if len(defined) == 0 {
		t.Fatal("no metric found in metrics.go")
	}

	dash, err := os.ReadFile("../../grafana/switchkit-dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	used := regexp.MustCompile(`switchkit_[a-z0-9_]+`).FindAllString(string(dash), -1)
	for _, name := range used {
		if name == "switchkit_exporter" { // the dashboard uid
			continue
		}
		if !defined[name] {
			t.Errorf("the dashboard queries %s, which the exporter does not export", name)
		}
	}
}
