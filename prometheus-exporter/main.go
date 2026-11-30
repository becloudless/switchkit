// Command switchkit-exporter is a Prometheus exporter for the switches that
// switchkit supports. Targets are read from a YAML file.
//
// GET /metrics scrapes every target; GET /metrics?target=ADDRESS scrapes only
// that one (it must be in the configuration, which holds its credentials), as
// blackbox_exporter and snmp_exporter do.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/becloudless/switchkit/prometheus-exporter/internal/exporter"
)

func main() {
	var (
		configPath    = flag.String("config", "switchkit-exporter.yaml", "path to the target configuration file")
		listenAddress = flag.String("web.listen-address", ":9435", "address to listen on")
		metricsPath   = flag.String("web.telemetry-path", "/metrics", "path under which to expose metrics")
		timeout       = flag.Duration("scrape.timeout", 10*time.Second, "time allowed to scrape one switch")
	)
	flag.Parse()

	cfg, err := exporter.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("switchkit_exporter: %v", err)
	}
	exp := exporter.New(*timeout, nil)

	mux := http.NewServeMux()
	mux.HandleFunc(*metricsPath, func(w http.ResponseWriter, r *http.Request) {
		targets := cfg.Targets
		if address := r.URL.Query().Get("target"); address != "" {
			t, ok := cfg.Find(address)
			if !ok {
				http.Error(w, fmt.Sprintf("unknown target %q (not in the configuration)", address), http.StatusBadRequest)
				return
			}
			targets = []exporter.Target{t}
		}
		registry := prometheus.NewRegistry()
		registry.MustRegister(exp.Collector(targets))
		promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(w, r)
	})
	mux.HandleFunc("/-/healthy", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("OK")) })
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `<html><head><title>switchkit exporter</title></head><body>
<h1>switchkit exporter</h1>
<p><a href="%[1]s">Metrics</a> (every target)</p>
<p><code>%[1]s?target=ADDRESS</code> scrapes one target</p>
</body></html>`, *metricsPath)
	})

	log.Printf("switchkit_exporter: listening on %s, config=%s, %d target(s)", *listenAddress, *configPath, len(cfg.Targets))
	srv := &http.Server{Addr: *listenAddress, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
