// Ports and their counters.

package sks32008e2x

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// speedNames are the speed and duplex values of the web UI, as the switch
// sends them in Spd_Duplex_Actual with the spaces dropped.
var speedNames = []struct {
	name   string // as written to the switch
	speed  client.LinkSpeed
	duplex client.Duplex
}{
	{"10Mbps Half", client.N10M, client.Half},
	{"10Mbps Full", client.N10M, client.Full},
	{"100Mbps Half", client.N100M, client.Half},
	{"100Mbps Full", client.N100M, client.Full},
	{"1000Mbps Full", client.N1G, client.Full},
	{"2500Mbps Full", client.N25G, client.Full},
	{"10Gbps Full", client.N10G, client.Full},
}

func compact(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }

func parseSpeed(s string) (client.LinkSpeed, client.Duplex, bool) {
	for _, n := range speedNames {
		if compact(n.name) == compact(s) {
			return n.speed, n.duplex, true
		}
	}
	return "", "", false
}

func speedName(speed client.LinkSpeed, duplex client.Duplex) (string, bool) {
	for _, n := range speedNames {
		if n.speed == speed && n.duplex == duplex {
			return n.name, true
		}
	}
	return "", false
}

func isSFP(n int) bool { return n > copperPorts }

func kindOf(n int) client.PortKind {
	if isSFP(n) {
		return client.PortKindSfpPlus
	}
	return client.PortKindCopper
}

func supportedSpeeds(n int) []client.LinkSpeed {
	if isSFP(n) {
		return []client.LinkSpeed{client.N1G, client.N25G, client.N10G}
	}
	return []client.LinkSpeed{client.N10M, client.N100M, client.N1G, client.N25G}
}

func (d *Driver) settings(ctx context.Context) ([]PortSetting, error) {
	r, err := d.c.GetPortSettingsWithResponse(ctx)
	if err != nil {
		return nil, err
	}
	var ps PortSettings
	if err := read("read the ports", r.StatusCode(), r.Body, &ps); err != nil {
		return nil, err
	}
	out := make([]PortSetting, portCount)
	for i := range out {
		s, ok := ps.AdditionalProperties[fmt.Sprintf("Port_%d", i+1)]
		if !ok {
			return nil, driver.Device("read the ports: the switch did not report port %d", i+1)
		}
		out[i] = s
	}
	return out, nil
}

func (d *Driver) portOf(n int, s PortSetting) client.Port {
	number, kind := n, kindOf(n)
	speeds := supportedSpeeds(n)
	p := client.Port{Number: &number, Kind: &kind, SupportedSpeeds: &speeds}

	if s.PortStatus != nil {
		on := string(*s.PortStatus) == "Enabled"
		p.Enabled = &on
	}
	if s.SpdDuplexCfg != nil {
		auto := compact(*s.SpdDuplexCfg) == "auto"
		p.AutoNegotiation = &auto
		if speed, duplex, ok := parseSpeed(*s.SpdDuplexCfg); ok {
			p.Speed, p.Duplex = &speed, &duplex
		}
	}
	if s.FlowCtrlCfg != nil {
		on := string(*s.FlowCtrlCfg) == "On"
		p.FlowControlRx, p.FlowControlTx = &on, &on
	}

	link := client.PortLink{}
	if s.SpdDuplexActual != nil {
		if speed, duplex, ok := parseSpeed(*s.SpdDuplexActual); ok {
			link.Up, link.Speed, link.Duplex = true, &speed, &duplex
		}
	}
	p.Link = &link
	return p
}

// ListPorts returns every port.
func (d *Driver) ListPorts(ctx context.Context, _ client.ListPortsRequestObject) (client.ListPortsResponseObject, error) {
	all, err := d.settings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.Port, len(all))
	for i, s := range all {
		out[i] = d.portOf(i+1, s)
	}
	return client.ListPorts200JSONResponse(out), nil
}

func checkPort(n int) error {
	if n < 1 || n > portCount {
		return driver.NotFound("port %d does not exist (1 to %d)", n, portCount)
	}
	return nil
}

// GetPort returns one port.
func (d *Driver) GetPort(ctx context.Context, req client.GetPortRequestObject) (client.GetPortResponseObject, error) {
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	all, err := d.settings(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPort200JSONResponse(d.portOf(req.Port, all[req.Port-1])), nil
}

// PatchPort changes the settings of a port. The switch takes enabled, speed
// with duplex, and flow control together, so the ones that are not in the
// request are sent as they are now.
func (d *Driver) PatchPort(ctx context.Context, req client.PatchPortRequestObject) (client.PatchPortResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	c := *req.Body
	switch {
	case c.Name != nil:
		return nil, driver.UnsupportedValue("name", "this switch has no port names")
	case c.Eee != nil:
		return nil, driver.UnsupportedValue("eee", "eee is not supported on this switch")
	case c.Combo != nil:
		return nil, driver.UnsupportedValue("combo", "this switch has no combo ports")
	case c.FlowControlRx != nil && c.FlowControlTx != nil && *c.FlowControlRx != *c.FlowControlTx:
		return nil, driver.UnsupportedValue("flowControlTx", "this switch has one flow control switch, rx and tx must be equal")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	all, err := d.settings(ctx)
	if err != nil {
		return nil, err
	}
	cur := d.portOf(req.Port, all[req.Port-1])

	enabled := cur.Enabled != nil && *cur.Enabled
	if c.Enabled != nil {
		enabled = *c.Enabled
	}
	flow := cur.FlowControlRx != nil && *cur.FlowControlRx
	if c.FlowControlRx != nil {
		flow = *c.FlowControlRx
	} else if c.FlowControlTx != nil {
		flow = *c.FlowControlTx
	}

	// Speed and duplex: auto negotiation, or one value of the table.
	var spd string
	auto := cur.AutoNegotiation != nil && *cur.AutoNegotiation
	if c.AutoNegotiation != nil {
		auto = *c.AutoNegotiation
	}
	fixed := c.Speed != nil || c.Duplex != nil
	if c.AutoNegotiation == nil && fixed {
		auto = false // a speed that is given means a fixed speed
	}
	if auto && fixed {
		return nil, driver.UnsupportedValue("speed", "a speed cannot be set while autoNegotiation is true")
	}
	if auto {
		spd = "Auto"
	} else {
		speed, duplex := client.LinkSpeed(""), client.Duplex("")
		if cur.Speed != nil {
			speed = *cur.Speed
		}
		if cur.Duplex != nil {
			duplex = *cur.Duplex
		}
		if c.Speed != nil {
			speed = *c.Speed
		}
		if c.Duplex != nil {
			duplex = *c.Duplex
		}
		if speed == "" {
			return nil, driver.UnsupportedValue("speed", "give a speed: the port negotiates it now and the switch cannot tell which to fix")
		}
		if duplex == "" {
			duplex = client.Full
		}
		name, ok := speedName(speed, duplex)
		if !ok || !contains(supportedSpeeds(req.Port), speed) {
			return nil, driver.UnsupportedValue("speed", "port %d cannot do %s %s", req.Port, speed, duplex)
		}
		spd = name
	}

	if err := d.apply(ctx, req.Port, enabled, spd, flow); err != nil {
		return nil, err
	}
	all, err = d.settings(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPort200JSONResponse(d.portOf(req.Port, all[req.Port-1])), nil
}

func contains[T comparable](s []T, v T) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// apply writes the settings of one port with the call of its kind: the copper
// ports take scalars, the SFP+ ports arrays.
func (d *Driver) apply(ctx context.Context, n int, enabled bool, spd string, flow bool) error {
	sts, fc := "Disable", "Off"
	if enabled {
		sts = "Enable"
	}
	if flow {
		fc = "On"
	}
	port := strconv.Itoa(n)

	var body any
	if isSFP(n) {
		body = map[string]any{
			"port_sts": []string{sts}, "port_spd_duplex": []string{spd}, "flow_ctrl": []string{fc},
			"mode": []int{0}, "port_list": []string{port},
		}
	} else {
		body = map[string]any{
			"port_sts": sts, "port_spd_duplex": spd, "flow_ctrl": fc, "port_num": 1, "port_list": []string{port},
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	what := "configure port " + port
	if isSFP(n) {
		r, err := d.c.ApplyOpticalPortSettingsWithBodyWithResponse(ctx, "application/json", bytes.NewReader(b))
		if err != nil {
			return err
		}
		return written(what, r.StatusCode(), r.Body)
	}
	r, err := d.c.ApplyElectricalPortSettingsWithBodyWithResponse(ctx, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	return written(what, r.StatusCode(), r.Body)
}

func (d *Driver) stats(ctx context.Context) ([]client.PortStats, error) {
	r, err := d.c.GetPortStatisticsWithResponse(ctx)
	if err != nil {
		return nil, err
	}
	var ps PortStatistics
	if err := read("read the counters", r.StatusCode(), r.Body, &ps); err != nil {
		return nil, err
	}
	num := func(s *string) *int64 {
		if s == nil {
			return nil
		}
		v, err := strconv.ParseInt(strings.TrimSpace(*s), 10, 64)
		if err != nil {
			return nil
		}
		return &v
	}
	out := make([]client.PortStats, portCount)
	for i := range out {
		s, ok := ps.AdditionalProperties[fmt.Sprintf("Port_%d", i+1)]
		if !ok {
			return nil, driver.Device("read the counters: the switch did not report port %d", i+1)
		}
		out[i] = client.PortStats{
			Port: i + 1, RxPackets: num(s.RxGoodPkt), RxErrors: num(s.RxBadPkt),
			TxPackets: num(s.TxGoodPkt), TxErrors: num(s.TxBadPkt),
		}
	}
	return out, nil
}

// ListPortStats returns the counters of every port.
func (d *Driver) ListPortStats(ctx context.Context, _ client.ListPortStatsRequestObject) (client.ListPortStatsResponseObject, error) {
	s, err := d.stats(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListPortStats200JSONResponse(s), nil
}

// GetPortStats returns the counters of one port.
func (d *Driver) GetPortStats(ctx context.Context, req client.GetPortStatsRequestObject) (client.GetPortStatsResponseObject, error) {
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	s, err := d.stats(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPortStats200JSONResponse(s[req.Port-1]), nil
}
