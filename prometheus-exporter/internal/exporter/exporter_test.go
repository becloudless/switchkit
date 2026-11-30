package exporter

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

func ptr[T any](v T) *T { return &v }

// fake is a switch that reports what the test gives it.
type fake struct {
	driver.Unimplemented
	features []client.Feature
}

func (f *fake) GetCapabilities(context.Context, client.GetCapabilitiesRequestObject) (client.GetCapabilitiesResponseObject, error) {
	return client.GetCapabilities200JSONResponse(client.Capabilities{
		Board: "fake", PortCount: 2, Persistence: client.Immediate, Features: f.features,
	}), nil
}

func (f *fake) GetDevice(context.Context, client.GetDeviceRequestObject) (client.GetDeviceResponseObject, error) {
	return client.GetDevice200JSONResponse(client.Device{Board: "fake", Vendor: "Acme", Model: "X1", UptimeSeconds: ptr(int64(60))}), nil
}

func (f *fake) GetHealth(context.Context, client.GetHealthRequestObject) (client.GetHealthResponseObject, error) {
	return client.GetHealth200JSONResponse(client.Health{TemperatureC: ptr(float32(41)), InputVoltageV: ptr(float32(24))}), nil
}

func (f *fake) ListPorts(context.Context, client.ListPortsRequestObject) (client.ListPortsResponseObject, error) {
	up, down := client.N1G, client.Full
	return client.ListPorts200JSONResponse([]client.Port{
		{Number: ptr(1), Name: ptr("uplink"), Kind: ptr(client.PortKindCopper), Enabled: ptr(true),
			Link: &client.PortLink{Up: true, Speed: &up, Duplex: &down}},
		{Number: ptr(2), Kind: ptr(client.PortKindSfpPlus), Link: &client.PortLink{}},
	}), nil
}

func (f *fake) ListPortStats(context.Context, client.ListPortStatsRequestObject) (client.ListPortStatsResponseObject, error) {
	return client.ListPortStats200JSONResponse([]client.PortStats{
		{Port: 1, RxBytes: ptr(int64(1000)), RxFrameSizes: &map[string]int64{"64": 7}},
		{Port: 2},
	}), nil
}

func (f *fake) ListPoe(context.Context, client.ListPoeRequestObject) (client.ListPoeResponseObject, error) {
	s := client.PoeStatusPoweredOn
	return client.ListPoe200JSONResponse([]client.Poe{{Port: 1, Status: &s, PowerW: ptr(float32(6.5)), CurrentMa: ptr(float32(130))}}), nil
}

func scrapeFake(t *testing.T, f *fake, dial Dialer) map[string][]*dto.Metric {
	t.Helper()
	if dial == nil {
		dial = func(context.Context, Target) (client.ClientWithResponsesInterface, error) {
			return driver.NewClient(f)
		}
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(New(5*time.Second, dial).Collector([]Target{{Address: "sw1"}}))
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]*dto.Metric{}
	for _, f := range families {
		out[f.GetName()] = f.GetMetric()
	}
	return out
}

func label(m *dto.Metric, name string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}

func find(ms []*dto.Metric, kv ...string) *dto.Metric {
outer:
	for _, m := range ms {
		for i := 0; i < len(kv); i += 2 {
			if label(m, kv[i]) != kv[i+1] {
				continue outer
			}
		}
		return m
	}
	return nil
}

func TestCollectsWhatTheSwitchLists(t *testing.T) {
	got := scrapeFake(t, &fake{features: []client.Feature{client.FeatureHealth, client.FeaturePortStats, client.FeaturePoe}}, nil)

	if m := find(got["switchkit_up"], "target", "sw1"); m == nil || m.GetGauge().GetValue() != 1 {
		t.Fatalf("up: %v", got["switchkit_up"])
	}
	if m := find(got["switchkit_device_info"], "model", "X1", "vendor", "Acme"); m == nil {
		t.Fatalf("device_info: %v", got["switchkit_device_info"])
	}
	if m := find(got["switchkit_temperature_celsius"], "sensor", "board"); m == nil || m.GetGauge().GetValue() != 41 {
		t.Fatalf("temperature: %v", got["switchkit_temperature_celsius"])
	}
	if m := find(got["switchkit_port_speed_bits_per_second"], "port", "1"); m == nil || m.GetGauge().GetValue() != 1e9 {
		t.Fatalf("speed: %v", got["switchkit_port_speed_bits_per_second"])
	}
	if find(got["switchkit_port_speed_bits_per_second"], "port", "2") != nil {
		t.Fatal("a port without link has no speed")
	}
	if m := find(got["switchkit_port_rx_bytes_total"], "port", "1"); m == nil || m.GetCounter().GetValue() != 1000 {
		t.Fatalf("rx bytes: %v", got["switchkit_port_rx_bytes_total"])
	}
	if find(got["switchkit_port_rx_bytes_total"], "port", "2") != nil {
		t.Fatal("a counter the switch does not report must not be exported")
	}
	if m := find(got["switchkit_port_rx_frames_total"], "size", "64"); m == nil || m.GetCounter().GetValue() != 7 {
		t.Fatalf("frames: %v", got["switchkit_port_rx_frames_total"])
	}
	if m := find(got["switchkit_poe_status"], "status", "powered_on"); m == nil || m.GetGauge().GetValue() != 1 {
		t.Fatalf("poe status: %v", got["switchkit_poe_status"])
	}
	if m := find(got["switchkit_poe_status"], "status", "overload"); m == nil || m.GetGauge().GetValue() != 0 {
		t.Fatalf("poe state set: %v", got["switchkit_poe_status"])
	}
	if m := find(got["switchkit_poe_current_amperes"], "port", "1"); m == nil || m.GetGauge().GetValue() < 0.129 || m.GetGauge().GetValue() > 0.131 {
		t.Fatalf("poe current: %v", got["switchkit_poe_current_amperes"])
	}
	// sfp is not in the capabilities: it is not asked.
	if _, ok := got["switchkit_sfp_present"]; ok {
		t.Fatal("sfp metrics without the feature")
	}
	if find(got["switchkit_collector_success"], "collector", "sfp") != nil {
		t.Fatal("a collector the switch does not have must not be reported")
	}
}

func TestOnlyBasicsWithoutFeatures(t *testing.T) {
	got := scrapeFake(t, &fake{}, nil)
	for _, name := range []string{"switchkit_temperature_celsius", "switchkit_port_rx_bytes_total", "switchkit_poe_status"} {
		if _, ok := got[name]; ok {
			t.Fatalf("%s exported without its feature", name)
		}
	}
	if find(got["switchkit_port_link_up"], "port", "1") == nil {
		t.Fatal("ports are always exported")
	}
}

func TestDownWhenDialFails(t *testing.T) {
	got := scrapeFake(t, nil, func(context.Context, Target) (client.ClientWithResponsesInterface, error) {
		return nil, errors.New("unreachable")
	})
	if m := find(got["switchkit_up"], "target", "sw1"); m == nil || m.GetGauge().GetValue() != 0 {
		t.Fatalf("up: %v", got["switchkit_up"])
	}
	if _, ok := got["switchkit_port_link_up"]; ok {
		t.Fatal("no metric expected for an unreachable switch")
	}
}

func TestConfig(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/c.yaml"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("default_username: u\ndefault_password: p\ntargets:\n  - address: 10.0.0.1\n  - address: https://10.0.0.2\n    username: x\n")
	cfg, err := LoadConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Targets[0].Username != "u" || cfg.Targets[0].Password != "p" || cfg.Targets[1].Username != "x" {
		t.Fatalf("defaults: %+v", cfg.Targets)
	}
	if cfg.Targets[0].URL() != "http://10.0.0.1" || cfg.Targets[1].URL() != "https://10.0.0.2" {
		t.Fatalf("urls: %s %s", cfg.Targets[0].URL(), cfg.Targets[1].URL())
	}
	if _, ok := cfg.Find("https://10.0.0.2"); !ok {
		t.Fatal("Find")
	}
	write("targets:\n  - username: x\n")
	if _, err := LoadConfig(file); err == nil || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("want no address, got %v", err)
	}
	write("targets:\n  - address: a\n  - address: a\n")
	if _, err := LoadConfig(file); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("want duplicate, got %v", err)
	}
}
