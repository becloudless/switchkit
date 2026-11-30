package exporter

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/becloudless/switchkit/client"
)

const ns = "switchkit_"

// desc builds a description; every series has the `target` label first.
func desc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(ns+name, help, append([]string{"target"}, labels...), nil)
}

var (
	up               = desc("up", "1 when the switch answered the last scrape, 0 when it could not be reached.")
	scrapeDuration   = desc("scrape_duration_seconds", "Time taken to scrape the switch.")
	collectorSuccess = desc("collector_success", "1 when the family of metrics was read from the switch, 0 when it failed.", "collector")

	deviceInfo    = desc("device_info", "Identity of the switch. Always 1.", "board", "vendor", "model", "serial", "mac", "firmware", "firmware_build", "hardware")
	deviceUptime  = desc("device_uptime_seconds", "Seconds since the switch booted.")
	temperature   = desc("temperature_celsius", "Temperature of a sensor of the switch.", "sensor")
	inputVoltage  = desc("input_voltage_volts", "Supply voltage of the switch.")
	powerUse      = desc("power_consumption_watts", "Power drawn by the switch.")
	fanSpeed      = desc("fan_speed_rpm", "Speed of a fan.", "fan")
	psuUp         = desc("psu_up", "1 when the power supply is ok.", "psu")
	psuVoltage    = desc("psu_voltage_volts", "Output voltage of a power supply.", "psu")
	psuCurrent    = desc("psu_current_amperes", "Output current of a power supply.", "psu")
	portInfo      = desc("port_info", "Static information of a port. Always 1.", "port", "name", "kind")
	portEnabled   = desc("port_enabled", "1 when the port is enabled.", "port")
	portLinkUp    = desc("port_link_up", "1 when the port has a link.", "port")
	portSpeed     = desc("port_speed_bits_per_second", "Negotiated speed of the port, while it has a link.", "port")
	portDuplex    = desc("port_full_duplex", "1 when the link is full duplex, 0 when it is half duplex.", "port")
	portAutoneg   = desc("port_autonegotiation_enabled", "1 when the port negotiates its speed.", "port")
	poeStatus     = desc("poe_status", "PoE state of the port: 1 for the current status, 0 for the others.", "port", "status")
	poePower      = desc("poe_power_watts", "Power delivered on the port.", "port")
	poeVoltage    = desc("poe_voltage_volts", "Voltage delivered on the port.", "port")
	poeCurrent    = desc("poe_current_amperes", "Current delivered on the port.", "port")
	sfpPresent    = desc("sfp_present", "1 when a transceiver is in the port.", "port")
	sfpInfo       = desc("sfp_info", "Identity of the transceiver. Always 1.", "port", "vendor", "part_number", "revision", "serial", "type", "manufacture_date")
	sfpTemp       = desc("sfp_temperature_celsius", "Temperature of the transceiver.", "port")
	sfpVoltage    = desc("sfp_voltage_volts", "Supply voltage of the transceiver.", "port")
	sfpTxBias     = desc("sfp_tx_bias_amperes", "Transmit bias current of the transceiver.", "port")
	sfpTxPower    = desc("sfp_tx_power_dbm", "Transmit power of the transceiver.", "port")
	sfpRxPower    = desc("sfp_rx_power_dbm", "Receive power of the transceiver.", "port")
	rxBitsPerSec  = desc("port_rx_bits_per_second", "Receive rate of the port, as measured by the switch.", "port")
	txBitsPerSec  = desc("port_tx_bits_per_second", "Transmit rate of the port, as measured by the switch.", "port")
	rxFrames      = desc("port_rx_frames_total", "Frames received, by size in bytes.", "port", "size")
	txFrames      = desc("port_tx_frames_total", "Frames sent, by size in bytes.", "port", "size")
	statsCounters = []struct {
		desc *prometheus.Desc
		get  func(*client.PortStats) *int64
	}{
		{desc("port_rx_bytes_total", "Bytes received.", "port"), func(s *client.PortStats) *int64 { return s.RxBytes }},
		{desc("port_tx_bytes_total", "Bytes sent.", "port"), func(s *client.PortStats) *int64 { return s.TxBytes }},
		{desc("port_rx_packets_total", "Packets received.", "port"), func(s *client.PortStats) *int64 { return s.RxPackets }},
		{desc("port_tx_packets_total", "Packets sent.", "port"), func(s *client.PortStats) *int64 { return s.TxPackets }},
		{desc("port_rx_unicast_packets_total", "Unicast packets received.", "port"), func(s *client.PortStats) *int64 { return s.RxUnicast }},
		{desc("port_tx_unicast_packets_total", "Unicast packets sent.", "port"), func(s *client.PortStats) *int64 { return s.TxUnicast }},
		{desc("port_rx_broadcast_packets_total", "Broadcast packets received.", "port"), func(s *client.PortStats) *int64 { return s.RxBroadcast }},
		{desc("port_tx_broadcast_packets_total", "Broadcast packets sent.", "port"), func(s *client.PortStats) *int64 { return s.TxBroadcast }},
		{desc("port_rx_multicast_packets_total", "Multicast packets received.", "port"), func(s *client.PortStats) *int64 { return s.RxMulticast }},
		{desc("port_tx_multicast_packets_total", "Multicast packets sent.", "port"), func(s *client.PortStats) *int64 { return s.TxMulticast }},
		{desc("port_rx_errors_total", "Bad packets received.", "port"), func(s *client.PortStats) *int64 { return s.RxErrors }},
		{desc("port_tx_errors_total", "Packets that could not be sent.", "port"), func(s *client.PortStats) *int64 { return s.TxErrors }},
		{desc("port_rx_fcs_errors_total", "Frames received with a bad checksum.", "port"), func(s *client.PortStats) *int64 { return s.RxFcsErrors }},
		{desc("port_rx_align_errors_total", "Frames received with an alignment error.", "port"), func(s *client.PortStats) *int64 { return s.RxAlignErrors }},
		{desc("port_rx_pause_frames_total", "Pause frames received.", "port"), func(s *client.PortStats) *int64 { return s.RxPauses }},
		{desc("port_tx_pause_frames_total", "Pause frames sent.", "port"), func(s *client.PortStats) *int64 { return s.TxPauses }},
		{desc("port_tx_collisions_total", "Collisions while sending.", "port"), func(s *client.PortStats) *int64 { return s.TxCollisions }},
	}
)

// emitter sends the series of one target.
type emitter struct {
	ch     chan<- prometheus.Metric
	target string
}

func (e *emitter) send(d *prometheus.Desc, t prometheus.ValueType, v float64, labels ...string) {
	e.ch <- prometheus.MustNewConstMetric(d, t, v, append([]string{e.target}, labels...)...)
}

func (e *emitter) gauge(d *prometheus.Desc, v float64, labels ...string) {
	e.send(d, prometheus.GaugeValue, v, labels...)
}

// optional helpers: nothing is sent for a value the switch does not report.

type number interface {
	~int | ~int32 | ~int64 | ~float32 | ~float64
}

func gaugeOf[T number](e *emitter, d *prometheus.Desc, p *T, scale float64, labels ...string) {
	if p != nil {
		e.gauge(d, float64(*p)*scale, labels...)
	}
}

func counterOf(e *emitter, d *prometheus.Desc, p *int64, labels ...string) {
	if p != nil {
		e.send(d, prometheus.CounterValue, float64(*p), labels...)
	}
}

func boolOf(e *emitter, d *prometheus.Desc, p *bool, labels ...string) {
	if p != nil {
		e.gauge(d, boolValue(*p), labels...)
	}
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
