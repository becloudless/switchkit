// Package exporter exposes the state of switches as Prometheus metrics.
//
// It only uses the common switchkit API. What a switch reports is decided by
// its capabilities (GET /capabilities): a collector runs when the switch lists
// its feature, and a field the switch does not report is not exported. There
// is no code for a given board here, see AGENTS.md at the root of the
// repository.
package exporter

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
	_ "github.com/becloudless/switchkit/driver/all"
)

// Dialer opens the common-API client of a target.
type Dialer func(ctx context.Context, t Target) (client.ClientWithResponsesInterface, error)

// DefaultDialer detects the board and opens it.
func DefaultDialer(ctx context.Context, t Target) (client.ClientWithResponsesInterface, error) {
	return driver.Dial(ctx, driver.Config{Address: t.URL(), Username: t.Username, Password: t.Password, Board: t.Board})
}

// Exporter scrapes switches. A switch is scraped by one request at a time
// (their web UI is slow and fragile) and its client is kept between scrapes.
type Exporter struct {
	timeout time.Duration
	dial    Dialer

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	mu   sync.Mutex
	c    client.ClientWithResponsesInterface
	caps *client.Capabilities
}

// New returns an Exporter; dial nil means DefaultDialer.
func New(timeout time.Duration, dial Dialer) *Exporter {
	if dial == nil {
		dial = DefaultDialer
	}
	return &Exporter{timeout: timeout, dial: dial, sessions: map[string]*session{}}
}

func (e *Exporter) session(address string) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.sessions[address]
	if !ok {
		s = &session{}
		e.sessions[address] = s
	}
	return s
}

// Collector returns the prometheus.Collector that scrapes the targets.
func (e *Exporter) Collector(targets []Target) prometheus.Collector {
	return &collector{e: e, targets: targets}
}

type collector struct {
	e       *Exporter
	targets []Target
}

// Describe sends nothing: the series depend on the switches (unchecked
// collector, the same as blackbox_exporter and snmp_exporter).
func (c *collector) Describe(chan<- *prometheus.Desc) {}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	var wg sync.WaitGroup
	for _, t := range c.targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.e.scrape(ch, t)
		}()
	}
	wg.Wait()
}

func (e *Exporter) scrape(ch chan<- prometheus.Metric, t Target) {
	start := time.Now()
	em := &emitter{ch: ch, target: t.Address}
	s := e.session(t.Address)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { em.gauge(scrapeDuration, time.Since(start).Seconds()) }()

	ctx, cancel := context.WithTimeout(context.Background(), e.timeout)
	defer cancel()

	if s.c == nil {
		c, err := e.dial(ctx, t)
		if err != nil {
			em.gauge(up, 0)
			return
		}
		r, err := c.GetCapabilitiesWithResponse(ctx)
		if err != nil || r.JSON200 == nil {
			em.gauge(up, 0)
			return
		}
		s.c, s.caps = c, r.JSON200
	}

	if !s.run(ctx, em) {
		s.c, s.caps = nil, nil // dial again at the next scrape
		em.gauge(up, 0)
		return
	}
	em.gauge(up, 1)
}

// collectorFunc gathers one family of metrics; err is a failure to talk to the
// switch.
type collectorFunc struct {
	name    string
	feature client.Feature // empty: always available
	run     func(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, caps *client.Capabilities) error
}

var collectors = []collectorFunc{
	{name: "device", run: collectDevice},
	{name: "health", feature: client.FeatureHealth, run: collectHealth},
	{name: "ports", run: collectPorts},
	{name: "stats", feature: client.FeaturePortStats, run: collectStats},
	{name: "poe", feature: client.FeaturePoe, run: collectPoe},
	{name: "sfp", feature: client.FeatureSfp, run: collectSfp},
}

// run calls the collectors the switch has. It reports false when none could
// reach the switch, which means the session has to be opened again.
func (s *session) run(ctx context.Context, em *emitter) bool {
	reached := false
	for _, cf := range collectors {
		if cf.feature != "" && !slices.Contains(s.caps.Features, cf.feature) {
			continue
		}
		err := cf.run(ctx, s.c, em, s.caps)
		if err == nil {
			reached = true
		}
		em.gauge(collectorSuccess, boolValue(err == nil), cf.name)
	}
	return reached
}

// unexpected is the error of a call the switch did not answer with 200.
func unexpected(what string, status int) error {
	return fmt.Errorf("%s: status %d", what, status)
}
