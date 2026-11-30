package mikrotik

import (
	"context"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

var poeModes = []struct {
	wire  int64
	value client.PoeMode
}{
	{0, client.PoeModeOff},
	{1, client.PoeModeOn},
	{2, client.PoeModeAuto},
}

var poeLevels = []struct {
	wire  int64
	value client.PoeVoltageLevel
}{
	{0, client.PoeVoltageLevel("auto")},
	{1, client.PoeVoltageLevel("low")},
	{2, client.PoeVoltageLevel("high")},
}

var poeStatuses = []client.PoeStatus{
	client.PoeStatusNone,
	client.PoeStatusDisabled,
	client.PoeStatusWaitingForLoad,
	client.PoeStatusPoweredOn,
	client.PoeStatusOverload,
	client.PoeStatusShortCircuit,
	client.PoeStatusVoltageTooLow,
	client.PoeStatusCurrentTooLow,
	client.PoeStatusPowerCycle,
	client.PoeStatusVoltageTooHigh,
	client.PoeStatusControllerError,
}

// poeView is the poe page seen per PoE port (the first ports of the board).
type poeView struct {
	r                                 rec
	out, level, status                []int64
	power, voltage, current, lldpPowr []int64
	lldp                              []bool
}

func (d *Driver) readPoe(ctx context.Context) (any, poeView, error) {
	page, err := d.read(ctx, d.pages.Poe, "poe")
	if err != nil {
		return nil, poeView{}, err
	}
	r := recOf(page)
	v := poeView{r: r}
	v.out, _ = r.ints("PoeOut")
	v.level, _ = r.ints("VoltageLevel")
	v.status, _ = r.ints("PoeStatus")
	v.power, _ = r.ints("PoePower")
	v.voltage, _ = r.ints("PoeVoltage")
	v.current, _ = r.ints("PoeCurrent")
	v.lldpPowr, _ = r.ints("PoeLldpPower")
	v.lldp, _ = r.bits("PoeLldpEnabled", len(v.out))
	return page, v, nil
}

func (d *Driver) poeOf(v poeView, i int) client.Poe {
	p := client.Poe{Port: i + 1}
	if code, ok := at(v.out, i); ok {
		for _, m := range poeModes {
			if m.wire == code {
				mode := m.value
				p.Mode = &mode
			}
		}
	}
	if code, ok := at(v.level, i); ok {
		for _, l := range poeLevels {
			if l.wire == code {
				lv := l.value
				p.VoltageLevel = &lv
			}
		}
	}
	if code, ok := at(v.status, i); ok && code >= 0 && int(code) < len(poeStatuses) {
		s := poeStatuses[code]
		p.Status = &s
	}
	if x, ok := at(v.power, i); ok {
		w := float32(x) / 10
		p.PowerW = &w
	}
	if x, ok := at(v.voltage, i); ok {
		volts := float32(x) / 10
		p.VoltageV = &volts
	}
	if x, ok := at(v.current, i); ok {
		ma := float32(x)
		p.CurrentMa = &ma
	}
	if x, ok := at(v.lldpPowr, i); ok {
		w := float32(x) / 10
		p.LldpPowerW = &w
	}
	if b, ok := at(v.lldp, i); ok {
		p.LldpEnabled = &b
	}
	return p
}

func (d *Driver) poePort(n int, v poeView) (int, error) {
	if n < 1 || n > len(v.out) {
		return 0, driver.NotFound("port %d has no PoE (1 to %d)", n, len(v.out))
	}
	return n - 1, nil
}

// ListPoe returns the PoE state of every PoE port.
func (d *Driver) ListPoe(ctx context.Context, _ client.ListPoeRequestObject) (client.ListPoeResponseObject, error) {
	_, v, err := d.readPoe(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.Poe, len(v.out))
	for i := range out {
		out[i] = d.poeOf(v, i)
	}
	return client.ListPoe200JSONResponse(out), nil
}

// GetPoe returns the PoE state of one port.
func (d *Driver) GetPoe(ctx context.Context, req client.GetPoeRequestObject) (client.GetPoeResponseObject, error) {
	_, v, err := d.readPoe(ctx)
	if err != nil {
		return nil, err
	}
	i, err := d.poePort(req.Port, v)
	if err != nil {
		return nil, err
	}
	return client.GetPoe200JSONResponse(d.poeOf(v, i)), nil
}

// PatchPoe changes the PoE settings of a port.
func (d *Driver) PatchPoe(ctx context.Context, req client.PatchPoeRequestObject) (client.PatchPoeResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	c := *req.Body
	if c.Priority != nil {
		return nil, driver.UnsupportedValue("priority", "PoE priority is not handled yet on %s", d.spec.ID)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, v, err := d.readPoe(ctx)
	if err != nil {
		return nil, err
	}
	i, err := d.poePort(req.Port, v)
	if err != nil {
		return nil, err
	}
	n := len(v.out)

	if c.Mode != nil {
		code, found := int64(0), false
		for _, m := range poeModes {
			if m.value == *c.Mode {
				code, found = m.wire, true
			}
		}
		if !found {
			return nil, driver.UnsupportedValue("mode", "unknown PoE mode %q", *c.Mode)
		}
		codes := make([]int64, n)
		copy(codes, v.out)
		codes[i] = code
		v.r.setInts("PoeOut", codes)
	}
	if c.VoltageLevel != nil {
		if !v.r.has("VoltageLevel") {
			return nil, driver.UnsupportedValue("voltageLevel", "voltageLevel is not supported on %s", d.spec.ID)
		}
		code, found := int64(0), false
		for _, l := range poeLevels {
			if string(l.value) == string(*c.VoltageLevel) {
				code, found = l.wire, true
			}
		}
		if !found {
			return nil, driver.UnsupportedValue("voltageLevel", "unknown voltage level %q", *c.VoltageLevel)
		}
		codes := make([]int64, n)
		copy(codes, v.level)
		codes[i] = code
		v.r.setInts("VoltageLevel", codes)
	}
	if c.LldpEnabled != nil {
		if !v.r.has("PoeLldpEnabled") {
			return nil, driver.UnsupportedValue("lldpEnabled", "lldpEnabled is not supported on %s", d.spec.ID)
		}
		b := make([]bool, n)
		copy(b, v.lldp)
		b[i] = *c.LldpEnabled
		v.r.setBits("PoeLldpEnabled", b)
	}
	if err := d.write(ctx, d.pages.Poe, page, "poe"); err != nil {
		return nil, err
	}
	_, v, err = d.readPoe(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPoe200JSONResponse(d.poeOf(v, i)), nil
}
