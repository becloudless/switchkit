// VLANs: the 802.1Q table (a Server-Sent Events stream on the wire) and the
// per-port PVID and accepted frame type.

package sks32008e2x

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// flexInt reads a number the switch sends as a number or as a string.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return err
	}
	*f = flexInt(v)
	return nil
}

type vlanEntry struct {
	VlanID     flexInt   `json:"vlan_id"`
	VlanName   string    `json:"vlan_name"`
	PortStates []flexInt `json:"port_states"`
}

// Port states of a VLAN on the wire.
const (
	stateNone     = 0
	stateUntagged = 1
	stateTagged   = 2
)

func (e vlanEntry) vlan() client.Vlan {
	name := e.VlanName
	v := client.Vlan{Id: int(e.VlanID), Members: []client.VlanMember{}}
	if name != "" {
		v.Name = &name
	}
	for i, s := range e.PortStates {
		var t client.Tagging
		switch int(s) {
		case stateUntagged:
			t = client.TaggingUntagged
		case stateTagged:
			t = client.TaggingTagged
		default:
			continue
		}
		v.Members = append(v.Members, client.VlanMember{Port: i + 1, Tagging: &t})
	}
	return v
}

// vlans reads the 802.1Q table: the first frame is {"PortNum":N}, every other
// one a VLAN.
func (d *Driver) vlans(ctx context.Context) ([]client.Vlan, error) {
	r, err := d.c.GetTagVlansWithResponse(ctx)
	if err != nil {
		return nil, err
	}
	if isRedirectBody(r.Body) {
		return nil, driver.Unauthorized("the switch rejected the session")
	}
	if r.StatusCode() != 200 {
		return nil, driver.Device("read the VLANs: the switch answered %d: %q", r.StatusCode(), trim(r.Body))
	}
	var out []client.Vlan
	sc := bufio.NewScanner(bytes.NewReader(r.Body))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		var probe map[string]json.RawMessage
		if err := json.Unmarshal([]byte(data), &probe); err != nil {
			return nil, driver.Device("read the VLANs: unreadable frame %q: %v", trim([]byte(data)), err)
		}
		if _, ok := probe["vlan_id"]; !ok {
			continue // the PortNum frame
		}
		var e vlanEntry
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			return nil, driver.Device("read the VLANs: unreadable frame %q: %v", trim([]byte(data)), err)
		}
		out = append(out, e.vlan())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return out, nil
}

// ListVlans returns every VLAN.
func (d *Driver) ListVlans(ctx context.Context, _ client.ListVlansRequestObject) (client.ListVlansResponseObject, error) {
	v, err := d.vlans(ctx)
	if err != nil {
		return nil, err
	}
	if v == nil {
		v = []client.Vlan{}
	}
	return client.ListVlans200JSONResponse(v), nil
}

func (d *Driver) vlan(ctx context.Context, id int) (client.Vlan, error) {
	all, err := d.vlans(ctx)
	if err != nil {
		return client.Vlan{}, err
	}
	for _, v := range all {
		if v.Id == id {
			return v, nil
		}
	}
	return client.Vlan{}, driver.NotFound("VLAN %d does not exist", id)
}

// GetVlan returns one VLAN.
func (d *Driver) GetVlan(ctx context.Context, req client.GetVlanRequestObject) (client.GetVlanResponseObject, error) {
	v, err := d.vlan(ctx, req.VlanId)
	if err != nil {
		return nil, err
	}
	return client.GetVlan200JSONResponse(v), nil
}

// PutVlan creates the VLAN or replaces its name and members.
func (d *Driver) PutVlan(ctx context.Context, req client.PutVlanRequestObject) (client.PutVlanResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	id := req.VlanId
	if id < 1 || id > 4094 {
		return nil, driver.Invalid("id", "VLAN id %d is not between 1 and 4094", id)
	}
	if req.Body.Id != id {
		return nil, driver.Invalid("id", "the id of the body (%d) is not the one of the path (%d)", req.Body.Id, id)
	}

	// The request has a dummy 0 at index 0 so that port N is at index N.
	states := make([]int, portCount+1)
	for _, m := range req.Body.Members {
		if err := checkPort(m.Port); err != nil {
			return nil, driver.Invalid("members", "%v", err)
		}
		switch {
		case m.Tagging != nil && *m.Tagging == client.TaggingTagged:
			states[m.Port] = stateTagged
		case m.Tagging != nil && *m.Tagging == client.TaggingUntagged:
			states[m.Port] = stateUntagged
		default:
			return nil, driver.UnsupportedValue("members", "port %d needs tagging `tagged` or `untagged` on this switch", m.Port)
		}
	}
	name := ""
	if req.Body.Name != nil {
		name = *req.Body.Name
	}
	if req.Body.IgmpSnooping != nil {
		return nil, driver.UnsupportedValue("igmpSnooping", "igmpSnooping is not a property of a VLAN on this switch")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	err := d.update(ctx, map[string]any{"updatedVlans": []any{map[string]any{
		"vlan_id": strconv.Itoa(id), "vlan_name": name, "port_states": states,
	}}}, fmt.Sprintf("write VLAN %d", id))
	if err != nil {
		return nil, err
	}
	v, err := d.vlan(ctx, id)
	if err != nil {
		return nil, err
	}
	return client.PutVlan200JSONResponse(v), nil
}

// DeleteVlan deletes a VLAN.
func (d *Driver) DeleteVlan(ctx context.Context, req client.DeleteVlanRequestObject) (client.DeleteVlanResponseObject, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := d.vlan(ctx, req.VlanId); err != nil {
		return nil, err
	}
	if err := d.update(ctx, map[string]any{"deletedVlans": []string{strconv.Itoa(req.VlanId)}}, fmt.Sprintf("delete VLAN %d", req.VlanId)); err != nil {
		return nil, err
	}
	return client.DeleteVlan204Response{}, nil
}

func (d *Driver) update(ctx context.Context, body map[string]any, what string) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	r, err := d.c.SetTagVlansWithBodyWithResponse(ctx, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	return written(what, r.StatusCode(), r.Body)
}

var frameTypes = []client.AcceptFrameType{client.AcceptFrameTypeAll, client.AcceptFrameTypeTagged, client.AcceptFrameTypeUntagged}

func (d *Driver) portVlans(ctx context.Context) ([]client.PortVlan, error) {
	r, err := d.c.GetPortVlanWithResponse(ctx)
	if err != nil {
		return nil, err
	}
	var pv PortVlan
	if err := read("read the port VLANs", r.StatusCode(), r.Body, &pv); err != nil {
		return nil, err
	}
	out := make([]client.PortVlan, portCount)
	for i := range out {
		e, ok := pv.AdditionalProperties[fmt.Sprintf("Port_%d", i+1)]
		if !ok {
			return nil, driver.Device("read the port VLANs: the switch did not report port %d", i+1)
		}
		out[i] = client.PortVlan{Port: i + 1, Pvid: e.PVID}
		if e.FrameType != nil && int(*e.FrameType) >= 0 && int(*e.FrameType) < len(frameTypes) {
			ft := frameTypes[*e.FrameType]
			out[i].AcceptFrameType = &ft
		}
	}
	return out, nil
}

// ListPortVlans returns the VLAN settings of every port.
func (d *Driver) ListPortVlans(ctx context.Context, _ client.ListPortVlansRequestObject) (client.ListPortVlansResponseObject, error) {
	v, err := d.portVlans(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListPortVlans200JSONResponse(v), nil
}

// GetPortVlan returns the VLAN settings of one port.
func (d *Driver) GetPortVlan(ctx context.Context, req client.GetPortVlanRequestObject) (client.GetPortVlanResponseObject, error) {
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	v, err := d.portVlans(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPortVlan200JSONResponse(v[req.Port-1]), nil
}

// PatchPortVlan changes the PVID and the accepted frame type of a port; the
// switch takes both together, so the one that is not in the request is sent as
// it is now.
func (d *Driver) PatchPortVlan(ctx context.Context, req client.PatchPortVlanRequestObject) (client.PatchPortVlanResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	if err := checkPort(req.Port); err != nil {
		return nil, err
	}
	c := *req.Body
	if c.Mode != nil {
		return nil, driver.UnsupportedValue("mode", "this switch has no VLAN mode per port")
	}
	if c.ForcePvid != nil {
		return nil, driver.UnsupportedValue("forcePvid", "this switch cannot force the PVID")
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	all, err := d.portVlans(ctx)
	if err != nil {
		return nil, err
	}
	cur := all[req.Port-1]
	pvid, frame := 1, 0
	if cur.Pvid != nil {
		pvid = *cur.Pvid
	}
	if cur.AcceptFrameType != nil {
		for i, f := range frameTypes {
			if f == *cur.AcceptFrameType {
				frame = i
			}
		}
	}
	if c.Pvid != nil {
		pvid = *c.Pvid
	}
	if c.AcceptFrameType != nil {
		frame = -1
		for i, f := range frameTypes {
			if f == *c.AcceptFrameType {
				frame = i
			}
		}
		if frame < 0 {
			return nil, driver.UnsupportedValue("acceptFrameType", "unknown frame type %q", *c.AcceptFrameType)
		}
	}
	if pvid < 1 || pvid > 4094 {
		return nil, driver.Invalid("pvid", "pvid %d is not between 1 and 4094", pvid)
	}

	// All values are strings on the wire, and the selection is an array.
	b, err := json.Marshal(map[string]any{
		"port_based_vlan_frame_type": strconv.Itoa(frame),
		"port_based_vlan_pvid_input": strconv.Itoa(pvid),
		"port_based_vlan_selection":  []string{strconv.Itoa(req.Port)},
	})
	if err != nil {
		return nil, err
	}
	r, err := d.c.SetPortVlanWithBodyWithResponse(ctx, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if err := written(fmt.Sprintf("configure the VLAN settings of port %d", req.Port), r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	all, err = d.portVlans(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPortVlan200JSONResponse(all[req.Port-1]), nil
}
