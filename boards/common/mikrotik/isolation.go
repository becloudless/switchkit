package mikrotik

import (
	"context"
	"fmt"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// The port isolation table lives in the fwd page: one bit-packed field per
// source port, `FromPort<N>` (bit j set = frames received on port N may go to
// port j+1). A port never forwards to itself: its own bit is never reported,
// never accepted, and kept as the device has it when a row is written.

func fromPortField(port int) string { return fmt.Sprintf("FromPort%d", port) }

// isolationRows reads the row of every port; a row is nil when the device did
// not send its field.
func (d *Driver) isolationRows(ctx context.Context) (any, rec, error) {
	page, err := d.read(ctx, d.pages.Fwd, "fwd")
	if err != nil {
		return nil, rec{}, err
	}
	r := recOf(page)
	if !r.has(fromPortField(1)) {
		return nil, rec{}, driver.Unsupported("port isolation")
	}
	return page, r, nil
}

func (d *Driver) isolationOf(r rec, i int) client.Isolation {
	n := d.spec.ports()
	out := client.Isolation{Port: i + 1, ForwardTo: []int{}}
	row, ok := r.bits(fromPortField(i+1), n)
	if !ok {
		// A device that does not send the row has no isolation set up.
		for j := 0; j < n; j++ {
			if j != i {
				out.ForwardTo = append(out.ForwardTo, j+1)
			}
		}
		return out
	}
	for j, on := range row {
		if on && j != i {
			out.ForwardTo = append(out.ForwardTo, j+1)
		}
	}
	return out
}

// ListIsolation returns the isolation of every port.
func (d *Driver) ListIsolation(ctx context.Context, _ client.ListIsolationRequestObject) (client.ListIsolationResponseObject, error) {
	_, r, err := d.isolationRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.Isolation, d.spec.ports())
	for i := range out {
		out[i] = d.isolationOf(r, i)
	}
	return client.ListIsolation200JSONResponse(out), nil
}

// GetIsolation returns the isolation of one port.
func (d *Driver) GetIsolation(ctx context.Context, req client.GetIsolationRequestObject) (client.GetIsolationResponseObject, error) {
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	_, r, err := d.isolationRows(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetIsolation200JSONResponse(d.isolationOf(r, i)), nil
}

// PutIsolation sets the ports a port may forward to.
func (d *Driver) PutIsolation(ctx context.Context, req client.PutIsolationRequestObject) (client.PutIsolationResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	if req.Body.Port != req.Port {
		return nil, driver.Invalid("port", "port %d of the body differs from the port of the path (%d)", req.Body.Port, req.Port)
	}
	n := d.spec.ports()
	allowed := make([]bool, n)
	for _, p := range req.Body.ForwardTo {
		if p < 1 || p > n {
			return nil, driver.UnsupportedValue("forwardTo", "port %d does not exist (1 to %d)", p, n)
		}
		if p == req.Port {
			return nil, driver.UnsupportedValue("forwardTo", "port %d cannot forward to itself, leave it out", p)
		}
		allowed[p-1] = true
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, r, err := d.isolationRows(ctx)
	if err != nil {
		return nil, err
	}
	// Keep what the device has for the own bit and for the bits past the last
	// port: only the other ports of this switch are ours to change.
	field := fromPortField(req.Port)
	old, _ := r.int(field)
	keep := old & (1 << uint(i)) // own bit
	keep |= old &^ (1<<uint(n) - 1)
	row := packBits(allowed)
	if !r.setInt(field, row|keep) {
		return nil, driver.Unsupported("port isolation")
	}
	if err := d.write(ctx, d.pages.Fwd, page, "fwd"); err != nil {
		return nil, err
	}
	_, r, err = d.isolationRows(ctx)
	if err != nil {
		return nil, err
	}
	return client.PutIsolation200JSONResponse(d.isolationOf(r, i)), nil
}
