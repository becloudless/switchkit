package sks32008e2x

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// Management is the IPv4 page: DHCP or a static address, netmask and gateway.
// The switch has no identity, DNS or access restriction, and no management
// VLAN: its address belongs to whatever VLAN reaches it untagged.

func (d *Driver) readManagement(ctx context.Context) (client.Management, error) {
	var m client.Management
	r, err := d.c.GetNetworkSettingsWithResponse(ctx)
	if err != nil {
		return m, err
	}
	var s NetworkSettings
	if err := read("read the IPv4 settings", r.StatusCode(), r.Body, &s); err != nil {
		return m, err
	}
	acq := client.ManagementAcquisitionStatic
	if s.DhcpEnabled != nil && *s.DhcpEnabled == NetworkSettingsDhcpEnabledN1 {
		acq = client.ManagementAcquisitionDhcp
	}
	m.Acquisition = &acq
	m.Address, m.Netmask, m.Gateway = s.IpAddress, s.Netmask, s.Gateway
	return m, nil
}

// GetManagement reads the IPv4 settings.
func (d *Driver) GetManagement(ctx context.Context, _ client.GetManagementRequestObject) (client.GetManagementResponseObject, error) {
	m, err := d.readManagement(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetManagement200JSONResponse(m), nil
}

// PutManagement changes the IPv4 settings. A field that is not in the request
// is left as it is. When the address changes the switch is no longer at the
// address it was reached with: the session follows it, so the save that comes
// after the write reaches the switch if the new address can be reached.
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

	d.mu.Lock()
	defer d.mu.Unlock()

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
	dhcp := m.Acquisition != nil && *m.Acquisition == client.ManagementAcquisitionDhcp ||
		m.Acquisition == nil && cur.Acquisition != nil && *cur.Acquisition == client.ManagementAcquisitionDhcp
	form := map[string]string{"dhcp_enable": "0"}
	addr := pick(m.Address, cur.Address)
	if dhcp {
		form["dhcp_enable"] = "1"
	} else {
		if addr == "" {
			return nil, driver.Invalid("address", "a static address is required")
		}
		form["input_ip"], form["input_netmask"], form["input_gateway"] = addr, pick(m.Netmask, cur.Netmask), pick(m.Gateway, cur.Gateway)
	}
	b, err := json.Marshal(form)
	if err != nil {
		return nil, err
	}
	r, err := d.c.SetNetworkSettingsWithBodyWithResponse(ctx, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if err := managementWritten(r.StatusCode(), r.Body); err != nil {
		return nil, err
	}

	if d.sess != nil && !dhcp && cur.Address != nil && addr != *cur.Address {
		d.sess.follow(addr)
	}
	// When the address changed the switch may not be reachable yet: report
	// what was asked then.
	if got, err := d.readManagement(ctx); err == nil {
		return client.PutManagement200JSONResponse(got), nil
	}
	return client.PutManagement200JSONResponse(m), nil
}

// managementWritten accepts the answer of the IPv4 page: the switch answers
// `alert_success`, where the other writes answer nothing.
func managementWritten(status int, body []byte) error {
	var a struct {
		AlertKey string `json:"alert_key"`
	}
	if status == http.StatusOK && json.Unmarshal(body, &a) == nil && a.AlertKey == "alert_success" {
		return nil
	}
	return written("change the IPv4 settings", status, body)
}

// follow makes the session talk to a new address of the switch; the session
// cookie belongs to the old one, so the next request logs in again.
func (s *session) follow(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, err := url.Parse(s.baseURL); err == nil {
		s.host = host
		if p := u.Port(); p != "" {
			s.host = host + ":" + p
		}
	}
	s.cookie = ""
}
