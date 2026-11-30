package mikrotik

import (
	"context"
	"fmt"
	"reflect"
	"sort"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// vlans is the VLAN table: a pointer to the generated slice of items.
type vlans struct{ s reflect.Value }

func (d *Driver) readVlans(ctx context.Context) (any, vlans, error) {
	if d.spec.NoVlan != "" {
		return nil, vlans{}, driver.Unsupported("the VLAN table (" + d.spec.NoVlan + ")")
	}
	page, err := d.read(ctx, d.pages.Vlan, "vlan")
	if err != nil {
		return nil, vlans{}, err
	}
	s := reflect.ValueOf(page).Elem()
	if s.Kind() != reflect.Slice {
		return nil, vlans{}, driver.Device("the VLAN page is a %s, not a list", s.Kind())
	}
	return page, vlans{s: s}, nil
}

func (t vlans) len() int { return t.s.Len() }

func (t vlans) item(i int) rec { return recOf(t.s.Index(i).Addr().Interface()) }

// find returns the index of the VLAN, -1 when absent.
func (t vlans) find(id int) int {
	for i := 0; i < t.len(); i++ {
		if v, ok := t.item(i).int("VlanId"); ok && int(v) == id {
			return i
		}
	}
	return -1
}

func (t vlans) add() int {
	t.s.Set(reflect.Append(t.s, reflect.New(t.s.Type().Elem()).Elem()))
	return t.len() - 1
}

func (t vlans) remove(i int) {
	t.s.Set(reflect.AppendSlice(t.s.Slice(0, i), t.s.Slice(i+1, t.len())))
}

func (d *Driver) vlanOf(r rec) client.Vlan {
	id, _ := r.int("VlanId")
	members := []client.VlanMember{}
	if bits, ok := r.bits("Members", d.spec.ports()); ok {
		for i, in := range bits {
			if in {
				members = append(members, client.VlanMember{Port: i + 1, Tagging: ptr(client.TaggingUnspecified)})
			}
		}
	}
	v := client.Vlan{Id: int(id), Members: members}
	if d.spec.NameMax > 0 {
		if s, ok := r.str("Name"); ok {
			v.Name = &s
		}
	}
	if b, ok := r.int("IgmpSnooping"); ok {
		on := b != 0
		v.IgmpSnooping = &on
	}
	return v
}

func ptr[T any](v T) *T { return &v }

func vlanID(id int) error {
	if id < 1 || id > 4094 {
		return driver.Invalid("vlanId", "VLAN id %d is out of range (1 to 4094)", id)
	}
	return nil
}

// ListVlans returns the VLAN table.
func (d *Driver) ListVlans(ctx context.Context, _ client.ListVlansRequestObject) (client.ListVlansResponseObject, error) {
	_, t, err := d.readVlans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.Vlan, t.len())
	for i := range out {
		out[i] = d.vlanOf(t.item(i))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Id < out[b].Id })
	return client.ListVlans200JSONResponse(out), nil
}

// GetVlan returns one VLAN.
func (d *Driver) GetVlan(ctx context.Context, req client.GetVlanRequestObject) (client.GetVlanResponseObject, error) {
	if err := vlanID(req.VlanId); err != nil {
		return nil, err
	}
	_, t, err := d.readVlans(ctx)
	if err != nil {
		return nil, err
	}
	i := t.find(req.VlanId)
	if i < 0 {
		return nil, driver.NotFound("VLAN %d does not exist", req.VlanId)
	}
	return client.GetVlan200JSONResponse(d.vlanOf(t.item(i))), nil
}

// PutVlan creates a VLAN or replaces its members.
func (d *Driver) PutVlan(ctx context.Context, req client.PutVlanRequestObject) (client.PutVlanResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	body := *req.Body
	if err := vlanID(req.VlanId); err != nil {
		return nil, err
	}
	if body.Id != req.VlanId {
		return nil, driver.Invalid("id", "id %d differs from the VLAN of the path (%d)", body.Id, req.VlanId)
	}
	n := d.spec.ports()
	members := make([]bool, n)
	for k, m := range body.Members {
		if m.Port < 1 || m.Port > n {
			return nil, driver.UnsupportedValue("members.port", "port %d does not exist (1 to %d)", m.Port, n)
		}
		if m.Tagging != nil && *m.Tagging != client.TaggingUnspecified {
			return nil, driver.UnsupportedValue(fmt.Sprintf("members[%d].tagging", k), "%s keeps no tagging per VLAN, leave it unspecified", d.spec.ID)
		}
		members[m.Port-1] = true
	}
	if body.Name != nil && *body.Name != "" {
		if d.spec.NameMax == 0 {
			return nil, driver.UnsupportedValue("name", "%s has no VLAN names", d.spec.ID)
		}
		if len(*body.Name) > d.spec.NameMax {
			return nil, driver.UnsupportedValue("name", "%q is %d bytes, %s keeps at most %d (it would cut it silently)", *body.Name, len(*body.Name), d.spec.ID, d.spec.NameMax)
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, t, err := d.readVlans(ctx)
	if err != nil {
		return nil, err
	}
	i := t.find(req.VlanId)
	if i < 0 {
		i = t.add()
		r := t.item(i)
		r.setInt("VlanId", int64(req.VlanId))
		// What SwOS gives a VLAN created in its own UI.
		r.setInt("Learning", 1)
		r.setInt("PortIsolation", 1)
	}
	r := t.item(i)
	r.setBits("Members", members)
	if body.Name != nil && r.has("Name") {
		r.setStr("Name", *body.Name)
	}
	if body.IgmpSnooping != nil {
		if !r.has("IgmpSnooping") {
			return nil, driver.UnsupportedValue("igmpSnooping", "%s has no per-VLAN IGMP snooping", d.spec.ID)
		}
		var v int64
		if *body.IgmpSnooping {
			v = 1
		}
		r.setInt("IgmpSnooping", v)
	}
	if err := d.write(ctx, d.pages.Vlan, page, "vlan"); err != nil {
		return nil, err
	}

	_, t, err = d.readVlans(ctx)
	if err != nil {
		return nil, err
	}
	i = t.find(req.VlanId)
	if i < 0 {
		return nil, driver.Device("VLAN %d is not in the table after the write", req.VlanId)
	}
	return client.PutVlan200JSONResponse(d.vlanOf(t.item(i))), nil
}

// DeleteVlan removes a VLAN.
func (d *Driver) DeleteVlan(ctx context.Context, req client.DeleteVlanRequestObject) (client.DeleteVlanResponseObject, error) {
	if err := vlanID(req.VlanId); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	page, t, err := d.readVlans(ctx)
	if err != nil {
		return nil, err
	}
	i := t.find(req.VlanId)
	if i < 0 {
		return nil, driver.NotFound("VLAN %d does not exist", req.VlanId)
	}
	t.remove(i)
	if err := d.write(ctx, d.pages.Vlan, page, "vlan"); err != nil {
		return nil, err
	}
	return client.DeleteVlan204Response{}, nil
}

// fwdView is the forwarding page seen per port: the ingress VLAN settings.
type fwdView struct {
	r         rec
	pvid      []int64
	force     []bool
	receive   []int64
	vlanModes []int64
}

func (d *Driver) readFwd(ctx context.Context) (any, fwdView, error) {
	page, err := d.read(ctx, d.pages.Fwd, "fwd")
	if err != nil {
		return nil, fwdView{}, err
	}
	r := recOf(page)
	v := fwdView{r: r}
	v.pvid, _ = r.ints("DefaultVlanId")
	v.force, _ = r.bits("ForceVlanId", d.spec.ports())
	v.receive, _ = r.ints("VlanReceive")
	v.vlanModes, _ = r.ints("VlanMode")
	return page, v, nil
}

var receiveCodes = []struct {
	wire  int64
	value client.AcceptFrameType
}{
	{0, client.AcceptFrameTypeAll},
	{1, client.AcceptFrameTypeTagged},
	{2, client.AcceptFrameTypeUntagged},
}

func (d *Driver) portVlanOf(v fwdView, i int) client.PortVlan {
	p := client.PortVlan{Port: i + 1}
	if x, ok := at(v.pvid, i); ok {
		pv := int(x)
		p.Pvid = &pv
	}
	if b, ok := at(v.force, i); ok {
		p.ForcePvid = &b
	}
	if code, ok := at(v.receive, i); ok {
		for _, c := range receiveCodes {
			if c.wire == code {
				t := c.value
				p.AcceptFrameType = &t
			}
		}
	}
	if code, ok := at(v.vlanModes, i); ok {
		if m, ok := d.spec.modeFor(code); ok {
			p.Mode = &m
		}
	}
	return p
}

// ListPortVlans returns the ingress VLAN settings of every port.
func (d *Driver) ListPortVlans(ctx context.Context, _ client.ListPortVlansRequestObject) (client.ListPortVlansResponseObject, error) {
	_, v, err := d.readFwd(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]client.PortVlan, d.spec.ports())
	for i := range out {
		out[i] = d.portVlanOf(v, i)
	}
	return client.ListPortVlans200JSONResponse(out), nil
}

// GetPortVlan returns the ingress VLAN settings of one port.
func (d *Driver) GetPortVlan(ctx context.Context, req client.GetPortVlanRequestObject) (client.GetPortVlanResponseObject, error) {
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	_, v, err := d.readFwd(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPortVlan200JSONResponse(d.portVlanOf(v, i)), nil
}

// PatchPortVlan changes the ingress VLAN settings of a port.
func (d *Driver) PatchPortVlan(ctx context.Context, req client.PatchPortVlanRequestObject) (client.PatchPortVlanResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	c := *req.Body
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	n := d.spec.ports()

	var (
		mode    int64
		receive int64
	)
	if c.Mode != nil {
		code, ok := d.spec.codeForMode(*c.Mode)
		if !ok {
			return nil, driver.UnsupportedValue("mode", "%s is not a VLAN mode of %s", *c.Mode, d.spec.ID)
		}
		mode = code
	}
	if c.AcceptFrameType != nil {
		found := false
		for _, rc := range receiveCodes {
			if rc.value == *c.AcceptFrameType {
				receive, found = rc.wire, true
			}
		}
		if !found {
			return nil, driver.UnsupportedValue("acceptFrameType", "unknown value %q", *c.AcceptFrameType)
		}
	}
	if c.Pvid != nil && (*c.Pvid < 1 || *c.Pvid > 4094) {
		return nil, driver.UnsupportedValue("pvid", "pvid %d is out of range (1 to 4094)", *c.Pvid)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, v, err := d.readFwd(ctx)
	if err != nil {
		return nil, err
	}
	check := func(field, name string, present bool) error {
		if !present {
			return driver.UnsupportedValue(field, "%s is not supported on %s", field, d.spec.ID)
		}
		return nil
	}
	if c.Mode != nil {
		if err := check("mode", "VlanMode", v.r.has("VlanMode")); err != nil {
			return nil, err
		}
		codes := make([]int64, n)
		copy(codes, v.vlanModes)
		codes[i] = mode
		v.r.setInts("VlanMode", codes)
	}
	if c.AcceptFrameType != nil {
		if err := check("acceptFrameType", "VlanReceive", v.r.has("VlanReceive")); err != nil {
			return nil, err
		}
		codes := make([]int64, n)
		copy(codes, v.receive)
		codes[i] = receive
		v.r.setInts("VlanReceive", codes)
	}
	if c.Pvid != nil {
		if err := check("pvid", "DefaultVlanId", v.r.has("DefaultVlanId")); err != nil {
			return nil, err
		}
		ids := make([]int64, n)
		copy(ids, v.pvid)
		ids[i] = int64(*c.Pvid)
		v.r.setInts("DefaultVlanId", ids)
	}
	if c.ForcePvid != nil {
		if err := check("forcePvid", "ForceVlanId", v.r.has("ForceVlanId")); err != nil {
			return nil, err
		}
		b := make([]bool, n)
		copy(b, v.force)
		b[i] = *c.ForcePvid
		v.r.setBits("ForceVlanId", b)
	}
	if err := d.write(ctx, d.pages.Fwd, page, "fwd"); err != nil {
		return nil, err
	}
	_, v, err = d.readFwd(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPortVlan200JSONResponse(d.portVlanOf(v, i)), nil
}
