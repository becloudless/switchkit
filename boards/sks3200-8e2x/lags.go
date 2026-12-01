package sks32008e2x

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// The LAG table lives in port_trunk_cfg.json: for each port a type, a group
// index, a LACP priority and a LACP timeout. Type 0 is a port that is not
// aggregated, 1 a member of a static LAG and 2 a member of a LACP LAG. The
// members of a LAG are the ports of one type that share the group index. The
// LACP system priority is global and is kept as the switch has it.

const (
	trunkNone   = 0
	trunkStatic = 1
	trunkLacp   = 2

	// maxLags is the number of groups: a LAG has at least two ports.
	maxLags = portCount / 2
)

type trunkPort struct{ typ, priority, timeout, group int }

type trunkTable struct {
	systemPriority int
	ports          [portCount + 1]trunkPort // 1-based
}

func (d *Driver) trunks(ctx context.Context) (trunkTable, error) {
	var t trunkTable
	r, err := d.c.GetPortTrunkConfigWithResponse(ctx)
	if err != nil {
		return t, err
	}
	var cfg PortTrunkConfig
	if err := read("read the link aggregation", r.StatusCode(), r.Body, &cfg); err != nil {
		return t, err
	}
	t.systemPriority = 32768
	if cfg.SystemPriority != nil {
		t.systemPriority = *cfg.SystemPriority
	}
	for n := 1; n <= portCount; n++ {
		row, ok := cfg.AdditionalProperties[fmt.Sprintf("Port_%d", n)]
		if !ok {
			return t, driver.Device("read the link aggregation: the switch did not report port %d", n)
		}
		t.ports[n] = trunkPort{
			typ:      row[fmt.Sprintf("portTypeId_%d", n)],
			priority: row[fmt.Sprintf("portPriorityId_%d", n)],
			timeout:  row[fmt.Sprintf("lacpTimeoutId_%d", n)],
			group:    row[fmt.Sprintf("Port_%d_grpInd", n)],
		}
	}
	return t, nil
}

func (t trunkTable) lag(id int) (client.Lag, bool) {
	l := client.Lag{Id: id, Members: []int{}}
	for n := 1; n <= portCount; n++ {
		p := t.ports[n]
		if p.typ == trunkNone || p.group != id {
			continue
		}
		l.Members = append(l.Members, n)
		l.Mode = client.LagModeStatic
		if p.typ == trunkLacp {
			l.Mode = client.LagModeLacpActive
		}
	}
	return l, len(l.Members) > 0
}

func (t trunkTable) lags() []client.Lag {
	ids := map[int]bool{}
	for n := 1; n <= portCount; n++ {
		if p := t.ports[n]; p.typ != trunkNone && p.group > 0 {
			ids[p.group] = true
		}
	}
	out := []client.Lag{}
	for id := range ids {
		l, _ := t.lag(id)
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return out
}

// release makes the ports of a group plain ports again.
func (t *trunkTable) release(id int) {
	for n := 1; n <= portCount; n++ {
		if p := &t.ports[n]; p.typ != trunkNone && p.group == id {
			p.typ, p.group = trunkNone, 0
		}
	}
}

// write sends the whole table, as the web UI does: a field that does not apply
// to the type of a port is not sent.
func (d *Driver) writeTrunks(ctx context.Context, t trunkTable) error {
	form := map[string]interface{}{"system_priority": strconv.Itoa(t.systemPriority)}
	for n := 1; n <= portCount; n++ {
		p := t.ports[n]
		form[fmt.Sprintf("portTypeId_%d", n)] = strconv.Itoa(p.typ)
		switch p.typ {
		case trunkStatic:
			form[fmt.Sprintf("Port_%d_grpInd", n)] = strconv.Itoa(p.group)
		case trunkLacp:
			form[fmt.Sprintf("portPriorityId_%d", n)] = strconv.Itoa(p.priority)
			form[fmt.Sprintf("lacpTimeoutId_%d", n)] = strconv.Itoa(p.timeout)
			form[fmt.Sprintf("Port_%d_grpInd", n)] = strconv.Itoa(p.group)
		}
	}
	r, err := d.c.SetPortTrunkConfigWithResponse(ctx, SetPortTrunkConfigJSONRequestBody(form))
	if err != nil {
		return err
	}
	return written("configure the link aggregation", r.StatusCode(), r.Body)
}

func checkLag(id int) error {
	if id < 1 || id > maxLags {
		return driver.NotFound("link aggregation group %d does not exist (1 to %d)", id, maxLags)
	}
	return nil
}

// ListLags lists the groups that have members.
func (d *Driver) ListLags(ctx context.Context, _ client.ListLagsRequestObject) (client.ListLagsResponseObject, error) {
	t, err := d.trunks(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListLags200JSONResponse(t.lags()), nil
}

// GetLag reads one group.
func (d *Driver) GetLag(ctx context.Context, req client.GetLagRequestObject) (client.GetLagResponseObject, error) {
	if err := checkLag(req.LagId); err != nil {
		return nil, err
	}
	t, err := d.trunks(ctx)
	if err != nil {
		return nil, err
	}
	l, ok := t.lag(req.LagId)
	if !ok {
		return nil, driver.NotFound("link aggregation group %d has no members", req.LagId)
	}
	return client.GetLag200JSONResponse(l), nil
}

// PutLag creates a group or replaces its members and mode.
func (d *Driver) PutLag(ctx context.Context, req client.PutLagRequestObject) (client.PutLagResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	b := *req.Body
	if err := checkLag(req.LagId); err != nil {
		return nil, driver.UnsupportedValue("id", "%v", err)
	}
	if b.Id != req.LagId {
		return nil, driver.Invalid("id", "the id in the body (%d) is not the one in the path (%d)", b.Id, req.LagId)
	}
	var typ int
	switch b.Mode {
	case client.LagModeStatic:
		typ = trunkStatic
	case client.LagModeLacpActive:
		typ = trunkLacp
	case client.LagModeLacpPassive:
		return nil, driver.UnsupportedValue("mode", "this switch has no passive LACP, use lacp-active")
	default:
		return nil, driver.UnsupportedValue("mode", "unknown mode %q", b.Mode)
	}
	if len(b.Members) == 0 {
		return nil, driver.UnsupportedValue("members", "a group needs at least one port, delete it instead")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	t, err := d.trunks(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	for _, n := range b.Members {
		switch {
		case n < 1 || n > portCount:
			return nil, driver.UnsupportedValue("members", "port %d does not exist (1 to %d)", n, portCount)
		case seen[n]:
			return nil, driver.UnsupportedValue("members", "port %d is listed twice", n)
		case t.ports[n].typ != trunkNone && t.ports[n].group != req.LagId:
			return nil, driver.UnsupportedValue("members", "port %d is already in group %d", n, t.ports[n].group)
		}
		seen[n] = true
	}
	t.release(req.LagId)
	for n := range seen {
		t.ports[n].typ, t.ports[n].group = typ, req.LagId
	}
	if err := d.writeTrunks(ctx, t); err != nil {
		return nil, err
	}
	got, err := d.trunks(ctx)
	if err != nil {
		return nil, err
	}
	l, ok := got.lag(req.LagId)
	if !ok {
		return nil, driver.Device("the switch did not keep link aggregation group %d", req.LagId)
	}
	return client.PutLag200JSONResponse(l), nil
}

// DeleteLag makes the ports of a group plain ports again.
func (d *Driver) DeleteLag(ctx context.Context, req client.DeleteLagRequestObject) (client.DeleteLagResponseObject, error) {
	if err := checkLag(req.LagId); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	t, err := d.trunks(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := t.lag(req.LagId); !ok {
		return nil, driver.NotFound("link aggregation group %d has no members", req.LagId)
	}
	t.release(req.LagId)
	if err := d.writeTrunks(ctx, t); err != nil {
		return nil, err
	}
	return client.DeleteLag204Response{}, nil
}
