package zxswtgw218as

import (
	"context"
	"net/url"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// Management is the IP page: DHCP or a static address, netmask and gateway.
// The switch has no identity, DNS or access restriction.

func (d *Driver) readManagement(ctx context.Context) (client.Management, error) {
	r, err := d.c.GetIpSettingsWithResponse(ctx)
	if err != nil {
		return client.Management{}, err
	}
	doc, err := html("read the IP settings", r.StatusCode(), r.Body)
	if err != nil {
		return client.Management{}, err
	}
	var m client.Management
	value := func(name string) *string {
		v, ok := doc.Find(`input[name="` + name + `"]`).First().Attr("value")
		if !ok || v == "" {
			return nil
		}
		return &v
	}
	m.Address, m.Netmask, m.Gateway = value("ip"), value("netmask"), value("gateway")
	acq := client.ManagementAcquisitionStatic
	if v, ok := doc.Find(`select[name="dhcp_state"] option[selected]`).First().Attr("value"); ok && v == "1" {
		acq = client.ManagementAcquisitionDhcp
	}
	m.Acquisition = &acq
	return m, nil
}

// GetManagement reads the IP settings.
func (d *Driver) GetManagement(ctx context.Context, _ client.GetManagementRequestObject) (client.GetManagementResponseObject, error) {
	m, err := d.readManagement(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetManagement200JSONResponse(m), nil
}

// PutManagement changes the IP settings. A field that is not in the request
// is left as it is. The switch changes address when the address changes.
func (d *Driver) PutManagement(ctx context.Context, req client.PutManagementRequestObject) (client.PutManagementResponseObject, error) {
	if req.Body == nil {
		return nil, driver.Invalid("", "a body is required")
	}
	m := *req.Body
	for field, given := range map[string]bool{
		"identity": m.Identity != nil, "dns": m.Dns != nil, "allowFrom": m.AllowFrom != nil,
	} {
		if given {
			return nil, driver.UnsupportedValue(field, "this switch has no %s setting", field)
		}
	}
	if m.Acquisition != nil && *m.Acquisition == client.ManagementAcquisitionDhcpWithFallback {
		return nil, driver.UnsupportedValue("acquisition", "this switch has no dhcp-with-fallback, use static or dhcp")
	}

	cur, err := d.readManagement(ctx)
	if err != nil {
		return nil, err
	}
	pick := func(want, have *string) string {
		if want != nil {
			return *want
		}
		if have != nil {
			return *have
		}
		return ""
	}
	state := "0"
	if m.Acquisition != nil && *m.Acquisition == client.ManagementAcquisitionDhcp ||
		m.Acquisition == nil && cur.Acquisition != nil && *cur.Acquisition == client.ManagementAcquisitionDhcp {
		state = "1"
	}
	r, err := d.c.SetIpSettingsWithBodyWithResponse(ctx, formType, form(url.Values{
		"cmd":        {"ip"},
		"dhcp_state": {state},
		"ip":         {pick(m.Address, cur.Address)},
		"netmask":    {pick(m.Netmask, cur.Netmask)},
		"gateway":    {pick(m.Gateway, cur.Gateway)},
	}))
	if err != nil {
		return nil, err
	}
	if err := written("change the IP settings", r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	// When the address changed the switch is no longer there: report what was asked.
	if got, err := d.readManagement(ctx); err == nil {
		return client.PutManagement200JSONResponse(got), nil
	}
	return client.PutManagement200JSONResponse(m), nil
}
