package mikrotik

import (
	"context"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// Management lives in the sys page: identity, address acquisition, the static
// address and the "allow from" restriction of the management access. The page
// has no netmask, gateway or DNS: they are refused when given.

type allowFrom = struct {
	Address      *string `json:"address,omitempty"`
	Ports        *[]int  `json:"ports,omitempty"`
	PrefixLength *int    `json:"prefixLength,omitempty"`
	Vlan         *int    `json:"vlan,omitempty"`
}

func allowFromOf(r rec) *allowFrom {
	var a allowFrom
	found := false
	if s, ok := r.str("AllowFromAddress"); ok {
		a.Address, found = &s, true
	}
	if v, ok := r.int("AllowFromPrefixLen"); ok {
		n := int(v)
		a.PrefixLength, found = &n, true
	}
	if v, ok := r.int("AllowFromVlan"); ok {
		n := int(v)
		a.Vlan, found = &n, true
	}
	if !found {
		return nil
	}
	return &a
}

// PutManagement changes the management settings. A field that is not in the
// request is left as it is.
func (d *Driver) PutManagement(ctx context.Context, req client.PutManagementRequestObject) (client.PutManagementResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	m := *req.Body
	for field, given := range map[string]bool{
		"netmask": m.Netmask != nil, "gateway": m.Gateway != nil, "dns": m.Dns != nil,
	} {
		if given {
			return nil, driver.UnsupportedValue(field, "this switch has no %s setting", field)
		}
	}
	if m.AllowFrom != nil && m.AllowFrom.Ports != nil {
		return nil, driver.UnsupportedValue("allowFrom.ports", "allowFrom.ports is not handled on this switch")
	}
	if m.AllowFrom != nil && m.AllowFrom.Vlan != nil && (*m.AllowFrom.Vlan < 0 || *m.AllowFrom.Vlan > 4094) {
		return nil, driver.UnsupportedValue("allowFrom.vlan", "VLAN %d is out of range (0 to 4094)", *m.AllowFrom.Vlan)
	}
	if m.AllowFrom != nil && m.AllowFrom.PrefixLength != nil && (*m.AllowFrom.PrefixLength < 0 || *m.AllowFrom.PrefixLength > 32) {
		return nil, driver.UnsupportedValue("allowFrom.prefixLength", "prefix length %d is out of range (0 to 32)", *m.AllowFrom.PrefixLength)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	page, err := d.read(ctx, d.pages.Sys, "sys")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	need := func(field, name string) error {
		if !r.has(name) {
			return driver.UnsupportedValue(field, "this switch has no %s", field)
		}
		return nil
	}

	if m.Identity != nil {
		if err := need("identity", "Identity"); err != nil {
			return nil, err
		}
		r.setStr("Identity", *m.Identity)
	}
	if m.Acquisition != nil {
		if err := need("acquisition", "AddressAcquisition"); err != nil {
			return nil, err
		}
		var code int64
		switch *m.Acquisition {
		case client.ManagementAcquisitionDhcpWithFallback:
			code = 0
		case client.ManagementAcquisitionStatic:
			code = 1
		case client.ManagementAcquisitionDhcp:
			code = 2
		default:
			return nil, driver.UnsupportedValue("acquisition", "unknown acquisition %q", *m.Acquisition)
		}
		r.setInt("AddressAcquisition", code)
	}
	if m.Address != nil {
		if err := need("address", "StaticIpAddress"); err != nil {
			return nil, err
		}
		r.setStr("StaticIpAddress", *m.Address)
	}
	if a := m.AllowFrom; a != nil {
		if a.Address != nil {
			if err := need("allowFrom.address", "AllowFromAddress"); err != nil {
				return nil, err
			}
			r.setStr("AllowFromAddress", *a.Address)
		}
		if a.PrefixLength != nil {
			if err := need("allowFrom.prefixLength", "AllowFromPrefixLen"); err != nil {
				return nil, err
			}
			r.setInt("AllowFromPrefixLen", int64(*a.PrefixLength))
		}
		if a.Vlan != nil {
			if err := need("allowFrom.vlan", "AllowFromVlan"); err != nil {
				return nil, err
			}
			r.setInt("AllowFromVlan", int64(*a.Vlan))
		}
	}

	if err := d.write(ctx, d.pages.Sys, page, "sys"); err != nil {
		return nil, err
	}
	out, err := d.GetManagement(ctx, client.GetManagementRequestObject{})
	if err != nil {
		return nil, err
	}
	got, ok := out.(client.GetManagement200JSONResponse)
	if !ok {
		return nil, driver.Device("the management settings could not be read back")
	}
	return client.PutManagement200JSONResponse(got), nil
}
