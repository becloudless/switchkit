package mikrotik

import (
	"context"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// linkView is the link page seen per port.
type linkView struct {
	r                  rec
	enabled, auto      []bool
	full               []bool
	speedCtl, speedNow []int64
	names              []string
	up, fullNow        []bool
	fcRx, fcTx, fc     []bool
	fcRxName, fcTxName string
}

func (d *Driver) linkView(page any) linkView {
	r := recOf(page)
	n := d.spec.ports()
	v := linkView{r: r}
	v.enabled, _ = r.bits("Enabled", n)
	v.auto, _ = r.bits("AutoNegotiation", n)
	v.full, _ = r.bits("DuplexControl", n)
	v.speedCtl, _ = r.ints("SpeedControl")
	v.speedNow, _ = r.ints("Speed")
	v.names, _ = r.strings("Name")
	if name := r.first("LinkStatus", "LinkState"); name != "" {
		v.up, _ = r.bits(name, n)
	}
	v.fullNow, _ = r.bits("Duplex", n)
	v.fcRxName = r.first("FlowControlRx", "FlowControlRxCapable")
	v.fcTxName = r.first("FlowControlTx", "FlowControlTxCapable")
	if v.fcRxName != "" {
		v.fcRx, _ = r.bits(v.fcRxName, n)
	}
	if v.fcTxName != "" {
		v.fcTx, _ = r.bits(v.fcTxName, n)
	}
	v.fc, _ = r.bits("FlowControl", n)
	return v
}

func at[T any](s []T, i int) (T, bool) {
	var zero T
	if i < 0 || i >= len(s) {
		return zero, false
	}
	return s[i], true
}

func (d *Driver) portOf(v linkView, i int) client.Port {
	number, kind, poe := i+1, d.spec.kind(i), i < d.spec.PoEPorts
	p := client.Port{Number: &number, Kind: &kind, PoeCapable: &poe}

	if b, ok := at(v.enabled, i); ok {
		p.Enabled = &b
	}
	if b, ok := at(v.auto, i); ok {
		p.AutoNegotiation = &b
	}
	if code, ok := at(v.speedCtl, i); ok {
		if s, ok := d.spec.speedFor(code); ok {
			p.Speed = &s
		}
	}
	if b, ok := at(v.full, i); ok {
		dup := client.Half
		if b {
			dup = client.Full
		}
		p.Duplex = &dup
	}
	if b, ok := at(v.fcRx, i); ok {
		p.FlowControlRx = &b
	} else if b, ok := at(v.fc, i); ok {
		p.FlowControlRx = &b
	}
	if b, ok := at(v.fcTx, i); ok {
		p.FlowControlTx = &b
	} else if b, ok := at(v.fc, i); ok {
		p.FlowControlTx = &b
	}
	if d.spec.NameMax > 0 {
		if s, ok := at(v.names, i); ok {
			p.Name = &s
		}
	}

	link := client.PortLink{}
	if b, ok := at(v.up, i); ok {
		link.Up = b
	}
	if link.Up {
		if code, ok := at(v.speedNow, i); ok {
			if s, ok := d.spec.speedFor(code); ok {
				link.Speed = &s
			}
		}
		if b, ok := at(v.fullNow, i); ok {
			dup := client.Half
			if b {
				dup = client.Full
			}
			link.Duplex = &dup
		}
	}
	p.Link = &link
	return p
}

func (d *Driver) readLink(ctx context.Context) (any, linkView, error) {
	page, err := d.read(ctx, d.pages.Link, "link")
	if err != nil {
		return nil, linkView{}, err
	}
	return page, d.linkView(page), nil
}

// ListPorts returns every port.
func (d *Driver) ListPorts(ctx context.Context, _ client.ListPortsRequestObject) (client.ListPortsResponseObject, error) {
	_, v, err := d.readLink(ctx)
	if err != nil {
		return nil, err
	}
	ports := make([]client.Port, d.spec.ports())
	for i := range ports {
		ports[i] = d.portOf(v, i)
	}
	return client.ListPorts200JSONResponse(ports), nil
}

// GetPort returns one port.
func (d *Driver) GetPort(ctx context.Context, req client.GetPortRequestObject) (client.GetPortResponseObject, error) {
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	_, v, err := d.readLink(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPort200JSONResponse(d.portOf(v, i)), nil
}

// PatchPort changes the settings of a port, leaving the others as they are.
func (d *Driver) PatchPort(ctx context.Context, req client.PatchPortRequestObject) (client.PatchPortResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, v, err := d.readLink(ctx)
	if err != nil {
		return nil, err
	}
	if err := d.applyPortConfig(v, i, *req.Body); err != nil {
		return nil, err
	}
	if err := d.write(ctx, d.pages.Link, page, "link"); err != nil {
		return nil, err
	}
	_, v, err = d.readLink(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPort200JSONResponse(d.portOf(v, i)), nil
}

// applyPortConfig validates c fully, then changes the page; nothing is changed
// when it returns an error.
func (d *Driver) applyPortConfig(v linkView, i int, c client.PortConfig) error {
	n := d.spec.ports()
	unsupported := func(field string) error {
		return driver.UnsupportedValue(field, "%s is not supported on %s", field, d.spec.ID)
	}

	var (
		name     *string
		speed    int64
		setSpeed bool
		splitRx  *bool
		splitTx  *bool
		combined *bool
	)

	if c.Name != nil {
		if d.spec.NameMax == 0 || !v.r.has("Name") {
			return unsupported("name")
		}
		if len(*c.Name) > d.spec.NameMax {
			return driver.UnsupportedValue("name", "%q is %d bytes, %s keeps at most %d (it would cut it silently)", *c.Name, len(*c.Name), d.spec.ID, d.spec.NameMax)
		}
		name = c.Name
	}
	if c.Enabled != nil && !v.r.has("Enabled") {
		return unsupported("enabled")
	}
	if c.AutoNegotiation != nil && !v.r.has("AutoNegotiation") {
		return unsupported("autoNegotiation")
	}
	if c.Duplex != nil && !v.r.has("DuplexControl") {
		return unsupported("duplex")
	}
	if c.Speed != nil {
		code, ok := d.spec.codeForSpeed(*c.Speed)
		if !ok || !v.r.has("SpeedControl") {
			return driver.UnsupportedValue("speed", "%s is not a speed of %s", *c.Speed, d.spec.ID)
		}
		speed, setSpeed = code, true
	}
	if c.FlowControlRx != nil || c.FlowControlTx != nil {
		switch {
		case v.fcRxName != "" && v.fcTxName != "":
			splitRx, splitTx = c.FlowControlRx, c.FlowControlTx
		case v.r.has("FlowControl"):
			if c.FlowControlRx != nil && c.FlowControlTx != nil && *c.FlowControlRx != *c.FlowControlTx {
				return driver.UnsupportedValue("flowControlTx", "%s has one flow control switch, rx and tx must be equal", d.spec.ID)
			}
			both := c.FlowControlRx
			if both == nil {
				both = c.FlowControlTx
			}
			combined = both
		default:
			return unsupported("flowControl")
		}
	}
	if c.Eee != nil {
		return unsupported("eee")
	}
	if c.Combo != nil {
		return unsupported("combo")
	}

	r := v.r
	if name != nil {
		names := make([]string, n)
		copy(names, v.names)
		names[i] = *name
		r.setStrings("Name", names)
	}
	flip := func(field string, cur []bool, on *bool) {
		b := make([]bool, n)
		copy(b, cur)
		b[i] = *on
		r.setBits(field, b)
	}
	if c.Enabled != nil {
		flip("Enabled", v.enabled, c.Enabled)
	}
	if c.AutoNegotiation != nil {
		flip("AutoNegotiation", v.auto, c.AutoNegotiation)
	}
	if c.Duplex != nil {
		full := *c.Duplex == client.Full
		flip("DuplexControl", v.full, &full)
	}
	if setSpeed {
		codes := make([]int64, n)
		copy(codes, v.speedCtl)
		codes[i] = speed
		r.setInts("SpeedControl", codes)
	}
	if splitRx != nil {
		flip(v.fcRxName, v.fcRx, splitRx)
	}
	if splitTx != nil {
		flip(v.fcTxName, v.fcTx, splitTx)
	}
	if combined != nil {
		flip("FlowControl", v.fc, combined)
	}
	return nil
}
