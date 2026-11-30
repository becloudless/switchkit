// Ports and their counters.

package zxswtgw218as

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// speedCodes are the values of the `speed_duplex` field of the port form.
var speedCodes = []struct {
	code   int
	speed  client.LinkSpeed
	duplex client.Duplex
}{
	{1, client.N10M, client.Half},
	{2, client.N10M, client.Full},
	{3, client.N100M, client.Half},
	{4, client.N100M, client.Full},
	{5, client.N1G, client.Full},
	{6, client.N25G, client.Full},
	{8, client.N10G, client.Full},
}

// speedPrefix maps the speed part of the strings the switch shows (`2500Full`,
// `10GFull`, `100Half`, `1000M/Full`) to a speed.
var speedPrefix = map[string]client.LinkSpeed{
	"10g": client.N10G, "2500": client.N25G, "1000": client.N1G, "100": client.N100M, "10": client.N10M,
}

// parseSpeedDuplex reads what the switch shows for a speed; ok is false for
// `Auto` and `Link Down`.
func parseSpeedDuplex(s string) (client.LinkSpeed, client.Duplex, bool) {
	s = strings.ToLower(strings.NewReplacer("/", "", " ", "", "mbps", "", "m", "", "bps", "").Replace(s))
	var duplex client.Duplex
	switch {
	case strings.HasSuffix(s, "full"):
		duplex, s = client.Full, strings.TrimSuffix(s, "full")
	case strings.HasSuffix(s, "half"):
		duplex, s = client.Half, strings.TrimSuffix(s, "half")
	default:
		return "", "", false
	}
	speed, ok := speedPrefix[s]
	return speed, duplex, ok
}

func supportedSpeeds(n int) []client.LinkSpeed {
	if isSFP(n) {
		return []client.LinkSpeed{client.N1G, client.N25G, client.N10G}
	}
	return []client.LinkSpeed{client.N10M, client.N100M, client.N1G, client.N25G}
}

func kindOf(n int) client.PortKind {
	if isSFP(n) {
		return client.PortKindSfpPlus
	}
	return client.PortKindCopper
}

type portRow struct {
	enabled      bool
	cfg, actual  string
	flowCfg      string
	flowCfgKnown bool
}

// portRows reads the status table of port.cgi. The table has one row per port
// starting with `Port N`; the columns are state, configured and actual
// speed/duplex, configured and actual flow control (some firmwares split speed
// and duplex into two columns each).
func (d *Driver) portRows(ctx context.Context) ([]portRow, error) {
	r, err := d.c.GetPortsWithResponse(ctx, &GetPortsParams{})
	if err != nil {
		return nil, err
	}
	doc, err := html("read the ports", r.StatusCode(), r.Body)
	if err != nil {
		return nil, err
	}
	rows := make([]portRow, portCount)
	seen := make([]bool, portCount)
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		tds := tr.Find("td")
		if tds.Length() < 6 {
			return
		}
		name := strings.TrimSpace(tds.Eq(0).Text())
		n, ok := atoi(strings.TrimPrefix(name, "Port "))
		if !strings.HasPrefix(name, "Port ") || !ok || n < 1 || n > portCount {
			return
		}
		text := func(i int) string { return strings.TrimSpace(tds.Eq(i).Text()) }
		row := portRow{enabled: text(1) == "Enable"}
		if tds.Length() >= 8 {
			// Duplex and speed are separate columns.
			row.cfg, row.actual, row.flowCfg = text(4)+text(2), text(5)+text(3), text(6)
			if text(4) == "Auto" || text(2) == "Auto" {
				row.cfg = "Auto"
			}
			if text(5) == "Link Down" || text(3) == "Link Down" {
				row.actual = "Link Down"
			}
		} else {
			row.cfg, row.actual, row.flowCfg = text(2), text(3), text(4)
		}
		row.flowCfgKnown = row.flowCfg == "On" || row.flowCfg == "Off"
		rows[n-1], seen[n-1] = row, true
	})
	for i, ok := range seen {
		if !ok {
			return nil, driver.Device("read the ports: the page has no port %d", i+1)
		}
	}
	return rows, nil
}

func (d *Driver) portOf(n int, r portRow) client.Port {
	number, kind, speeds := n, kindOf(n), supportedSpeeds(n)
	p := client.Port{Number: &number, Kind: &kind, SupportedSpeeds: &speeds, Enabled: &r.enabled}

	auto := strings.EqualFold(r.cfg, "auto")
	p.AutoNegotiation = &auto
	if speed, duplex, ok := parseSpeedDuplex(r.cfg); ok {
		p.Speed, p.Duplex = &speed, &duplex
	}
	if r.flowCfgKnown {
		on := r.flowCfg == "On"
		p.FlowControlRx, p.FlowControlTx = &on, &on
	}
	link := client.PortLink{}
	if speed, duplex, ok := parseSpeedDuplex(r.actual); ok {
		link.Up, link.Speed, link.Duplex = true, &speed, &duplex
	}
	p.Link = &link
	return p
}

// ListPorts returns every port.
func (d *Driver) ListPorts(ctx context.Context, _ client.ListPortsRequestObject) (client.ListPortsResponseObject, error) {
	rows, err := d.portRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.Port, len(rows))
	for i, r := range rows {
		out[i] = d.portOf(i+1, r)
	}
	return client.ListPorts200JSONResponse(out), nil
}

// GetPort returns one port.
func (d *Driver) GetPort(ctx context.Context, req client.GetPortRequestObject) (client.GetPortResponseObject, error) {
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	rows, err := d.portRows(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPort200JSONResponse(d.portOf(req.Port, rows[req.Port-1])), nil
}

func contains[T comparable](s []T, v T) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// PatchPort changes the settings of a port. The form takes the state, the
// speed with duplex and the flow control together, so the ones that are not in
// the request are sent as they are now.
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
	case c.Combo != nil:
		return nil, driver.UnsupportedValue("combo", "this switch has no combo ports")
	case c.Eee != nil:
		return nil, driver.UnsupportedValue("eee", "eee is not handled yet on this switch")
	case c.FlowControlRx != nil && c.FlowControlTx != nil && *c.FlowControlRx != *c.FlowControlTx:
		return nil, driver.UnsupportedValue("flowControlTx", "this switch has one flow control switch, rx and tx must be equal")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	rows, err := d.portRows(ctx)
	if err != nil {
		return nil, err
	}
	cur := d.portOf(req.Port, rows[req.Port-1])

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

	auto := cur.AutoNegotiation != nil && *cur.AutoNegotiation
	fixed := c.Speed != nil || c.Duplex != nil
	switch {
	case c.AutoNegotiation != nil:
		auto = *c.AutoNegotiation
	case fixed:
		auto = false // a speed that is given means a fixed speed
	}
	if auto && fixed {
		return nil, driver.UnsupportedValue("speed", "a speed cannot be set while autoNegotiation is true")
	}
	code := 0 // Auto
	if !auto {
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
		found := false
		for _, sc := range speedCodes {
			if sc.speed == speed && sc.duplex == duplex {
				code, found = sc.code, true
			}
		}
		if !found || !contains(supportedSpeeds(req.Port), speed) {
			return nil, driver.UnsupportedValue("speed", "port %d cannot do %s %s", req.Port, speed, duplex)
		}
	}

	id := strconv.Itoa(req.Port - 1) // 0-based on the wire
	state, fc := "0", "0"
	if enabled {
		state = "1"
	}
	if flow {
		fc = "1"
	}
	v := url.Values{
		"cmd": {"port"}, "portid": {id}, "port" + id: {"on"},
		"state": {state}, "speed_duplex": {strconv.Itoa(code)}, "flow": {fc}, "flowctrl": {fc},
	}
	r, err := d.c.PostPortWithBodyWithResponse(ctx, &PostPortParams{}, formType, form(v))
	if err != nil {
		return nil, err
	}
	if err := written("configure port "+strconv.Itoa(req.Port), r.StatusCode(), r.Body); err != nil {
		return nil, err
	}

	rows, err = d.portRows(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPort200JSONResponse(d.portOf(req.Port, rows[req.Port-1])), nil
}

func (d *Driver) stats(ctx context.Context) ([]client.PortStats, error) {
	page := GetPortsParamsPage("stats")
	r, err := d.c.GetPortsWithResponse(ctx, &GetPortsParams{Page: &page})
	if err != nil {
		return nil, err
	}
	doc, err := html("read the counters", r.StatusCode(), r.Body)
	if err != nil {
		return nil, err
	}
	out := make([]client.PortStats, portCount)
	seen := make([]bool, portCount)
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		tds := tr.Find("td")
		if tds.Length() < 7 {
			return
		}
		name := strings.TrimSpace(tds.Eq(0).Text())
		n, ok := atoi(strings.TrimPrefix(name, "Port "))
		if !strings.HasPrefix(name, "Port ") || !ok || n < 1 || n > portCount {
			return
		}
		num := func(i int) *int64 {
			v, err := strconv.ParseInt(strings.TrimSpace(tds.Eq(i).Text()), 10, 64)
			if err != nil {
				return nil
			}
			return &v
		}
		out[n-1] = client.PortStats{Port: n, TxPackets: num(3), TxErrors: num(4), RxPackets: num(5), RxErrors: num(6)}
		seen[n-1] = true
	})
	for i, ok := range seen {
		if !ok {
			return nil, driver.Device("read the counters: the page has no port %d", i+1)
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
