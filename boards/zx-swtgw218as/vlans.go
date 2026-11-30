// VLANs: the static VLAN table and the per-port PVID and accepted frame type.

package zxswtgw218as

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// parsePorts reads a list of ports as the switch shows it: `1-3,5`, or `-`
// for none.
func parsePorts(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" || part == "-" {
			continue
		}
		if lo, hi, ok := strings.Cut(part, "-"); ok {
			a, errA := strconv.Atoi(strings.TrimSpace(lo))
			b, errB := strconv.Atoi(strings.TrimSpace(hi))
			if errA == nil && errB == nil {
				for p := a; p <= b; p++ {
					out = append(out, p)
				}
			}
			continue
		}
		if p, err := strconv.Atoi(part); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// vlans reads the table of vlan.cgi?page=static: VLAN, name, member, tagged
// and untagged ports.
func (d *Driver) vlans(ctx context.Context) ([]client.Vlan, error) {
	r, err := d.c.GetVlanWithResponse(ctx, &GetVlanParams{Page: GetVlanParamsPage("static")})
	if err != nil {
		return nil, err
	}
	doc, err := html("read the VLANs", r.StatusCode(), r.Body)
	if err != nil {
		return nil, err
	}
	out := []client.Vlan{}
	doc.Find("form[name='formVlanStatus'] table tr").Each(func(_ int, tr *goquery.Selection) {
		id, ok := atoi(tr.Find("td:nth-child(1) a").Text())
		if !ok {
			return // header row
		}
		v := client.Vlan{Id: id, Members: []client.VlanMember{}}
		if name := strings.TrimSpace(tr.Find("td:nth-child(2)").Text()); name != "" {
			v.Name = &name
		}
		tagged, untagged := client.TaggingTagged, client.TaggingUntagged
		for _, p := range parsePorts(tr.Find("td:nth-child(4)").Text()) {
			v.Members = append(v.Members, client.VlanMember{Port: p, Tagging: &tagged})
		}
		for _, p := range parsePorts(tr.Find("td:nth-child(5)").Text()) {
			v.Members = append(v.Members, client.VlanMember{Port: p, Tagging: &untagged})
		}
		sort.Slice(v.Members, func(i, j int) bool { return v.Members[i].Port < v.Members[j].Port })
		out = append(out, v)
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return out, nil
}

// ListVlans returns every VLAN.
func (d *Driver) ListVlans(ctx context.Context, _ client.ListVlansRequestObject) (client.ListVlansResponseObject, error) {
	v, err := d.vlans(ctx)
	if err != nil {
		return nil, err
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
	if req.Body.IgmpSnooping != nil {
		return nil, driver.UnsupportedValue("igmpSnooping", "igmpSnooping is not a property of a VLAN on this switch")
	}

	name := ""
	if req.Body.Name != nil {
		name = *req.Body.Name
	}
	// vlanPort_<port, 0-based>: 0 untagged, 1 tagged, 2 not a member.
	v := url.Values{"vid": {strconv.Itoa(id)}, "name": {name}}
	for p := 0; p < portCount; p++ {
		v.Set("vlanPort_"+strconv.Itoa(p), "2")
	}
	for _, m := range req.Body.Members {
		if err := checkPort(m.Port); err != nil {
			return nil, driver.Invalid("members", "%v", err)
		}
		switch {
		case m.Tagging != nil && *m.Tagging == client.TaggingUntagged:
			v.Set("vlanPort_"+strconv.Itoa(m.Port-1), "0")
		case m.Tagging != nil && *m.Tagging == client.TaggingTagged:
			v.Set("vlanPort_"+strconv.Itoa(m.Port-1), "1")
		default:
			return nil, driver.UnsupportedValue("members", "port %d needs tagging `tagged` or `untagged` on this switch", m.Port)
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	r, err := d.c.PostVlanWithBodyWithResponse(ctx, &PostVlanParams{Page: PostVlanParamsPage("static")}, formType, form(v))
	if err != nil {
		return nil, err
	}
	if err := written("write VLAN "+strconv.Itoa(id), r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	out, err := d.vlan(ctx, id)
	if err != nil {
		return nil, err
	}
	return client.PutVlan200JSONResponse(out), nil
}

// DeleteVlan deletes a VLAN.
func (d *Driver) DeleteVlan(ctx context.Context, req client.DeleteVlanRequestObject) (client.DeleteVlanResponseObject, error) {
	if req.VlanId == 1 {
		return nil, driver.UnsupportedValue("id", "VLAN 1 cannot be deleted on this switch")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := d.vlan(ctx, req.VlanId); err != nil {
		return nil, err
	}
	v := url.Values{"remove_" + strconv.Itoa(req.VlanId): {"on"}}
	r, err := d.c.PostVlanWithBodyWithResponse(ctx, &PostVlanParams{Page: PostVlanParamsPage("getRmvVlanEntry")}, formType, form(v))
	if err != nil {
		return nil, err
	}
	if err := written("delete VLAN "+strconv.Itoa(req.VlanId), r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	return client.DeleteVlan204Response{}, nil
}

// frameTypes are the values of vlan_accept_frame_type, in order.
var frameTypes = []client.AcceptFrameType{client.AcceptFrameTypeAll, client.AcceptFrameTypeTagged, client.AcceptFrameTypeUntagged}

// frameTypeOf reads the Accepted Frame Type column: All, Tag-only, Untag-only.
func frameTypeOf(s string) (client.AcceptFrameType, bool) {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "untag"):
		return client.AcceptFrameTypeUntagged, true
	case strings.Contains(s, "tag"):
		return client.AcceptFrameTypeTagged, true
	case strings.Contains(s, "all"):
		return client.AcceptFrameTypeAll, true
	}
	return "", false
}

func (d *Driver) portVlans(ctx context.Context) ([]client.PortVlan, error) {
	r, err := d.c.GetVlanWithResponse(ctx, &GetVlanParams{Page: GetVlanParamsPage("port_based")})
	if err != nil {
		return nil, err
	}
	doc, err := html("read the port VLANs", r.StatusCode(), r.Body)
	if err != nil {
		return nil, err
	}
	out := make([]client.PortVlan, portCount)
	seen := make([]bool, portCount)
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		tds := tr.Find("td")
		if tds.Length() < 3 {
			return
		}
		name := strings.TrimSpace(tds.Eq(0).Text())
		n, ok := atoi(strings.TrimPrefix(name, "Port "))
		if !strings.HasPrefix(name, "Port ") || !ok || n < 1 || n > portCount {
			return
		}
		pv := client.PortVlan{Port: n}
		if pvid, ok := atoi(tds.Eq(1).Text()); ok {
			pv.Pvid = &pvid
		}
		if ft, ok := frameTypeOf(strings.TrimSpace(tds.Eq(2).Text())); ok {
			pv.AcceptFrameType = &ft
		}
		out[n-1], seen[n-1] = pv, true
	})
	for i, ok := range seen {
		if !ok {
			return nil, driver.Device("read the port VLANs: the page has no port %d", i+1)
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
// form takes both, so the one that is not in the request is sent as it is now.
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

	id := strconv.Itoa(req.Port - 1) // 0-based on the wire
	v := url.Values{
		"ports": {id}, "port" + id: {"on"}, "pvid": {strconv.Itoa(pvid)},
		"vlan_accept_frame_type": {strconv.Itoa(frame)}, "accept_type": {strconv.Itoa(frame)},
	}
	r, err := d.c.PostVlanWithBodyWithResponse(ctx, &PostVlanParams{Page: PostVlanParamsPage("port_based")}, formType, form(v))
	if err != nil {
		return nil, err
	}
	if err := written("configure the VLAN settings of port "+strconv.Itoa(req.Port), r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	all, err = d.portVlans(ctx)
	if err != nil {
		return nil, err
	}
	return client.PatchPortVlan200JSONResponse(all[req.Port-1]), nil
}
