package mikrotik

import (
	"context"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// GetCapabilities lists what this board has. A feature is listed only when the
// board has the page behind it, so the gate of the driver package answers 501
// for the rest.
func (d *Driver) GetCapabilities(_ context.Context, _ client.GetCapabilitiesRequestObject) (client.GetCapabilitiesResponseObject, error) {
	caps := client.Capabilities{
		Board:       d.spec.ID,
		PortCount:   d.spec.ports(),
		Persistence: client.Immediate,
		Features:    []client.Feature{},
	}
	if d.pages.Sys.Get != nil {
		// every board has sensors in its sys page
		caps.Features = append(caps.Features, client.FeatureHealth)
	}
	if d.pages.Stats.Get != nil {
		caps.Features = append(caps.Features, client.FeaturePortStats)
	}
	if d.pages.Poe.Get != nil && d.spec.PoEPorts > 0 {
		caps.Features = append(caps.Features, client.FeaturePoe)
	}
	if d.pages.Sfp.Get != nil && d.spec.SFP > 0 {
		caps.Features = append(caps.Features, client.FeatureSfp)
	}
	if d.pages.Fwd.Get != nil {
		caps.Features = append(caps.Features, client.FeaturePortVlans, client.FeatureVlanMode, client.FeaturePortIsolation)
		modes := make([]client.VlanMode, 0, len(d.spec.VlanModes))
		for _, m := range d.spec.VlanModes {
			modes = append(modes, m.Value)
		}
		caps.Limits.VlanModes = &modes
	}
	if d.spec.NameMax > 0 {
		n := d.spec.NameMax
		caps.Limits.NameMaxLength = &n
	}
	tagging := client.MembershipOnly
	caps.Limits.VlanTagging = &tagging
	return client.GetCapabilities200JSONResponse(caps), nil
}

// GetDevice reads the identity of the switch from the sys page.
func (d *Driver) GetDevice(ctx context.Context, _ client.GetDeviceRequestObject) (client.GetDeviceResponseObject, error) {
	page, err := d.read(ctx, d.pages.Sys, "sys")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	dev := client.Device{Board: d.spec.ID, Vendor: "MikroTik", Model: d.spec.Model}
	if name := r.first("Model", "BoardName"); name != "" {
		if s, ok := r.str(name); ok && s != "" {
			dev.Model = s
		}
	}
	if s, ok := r.str("MacAddress"); ok {
		dev.MacAddress = &s
	}
	if s, ok := r.str("SerialNumber"); ok {
		dev.SerialNumber = &s
	}
	if v, ok := r.int("Uptime"); ok && d.spec.UptimeScale > 0 {
		sec := v / d.spec.UptimeScale
		dev.UptimeSeconds = &sec
	}
	return client.GetDevice200JSONResponse(dev), nil
}

// GetManagement reads the management identity and address from the sys page.
func (d *Driver) GetManagement(ctx context.Context, _ client.GetManagementRequestObject) (client.GetManagementResponseObject, error) {
	page, err := d.read(ctx, d.pages.Sys, "sys")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	var m client.Management
	if s, ok := r.str("Identity"); ok {
		m.Identity = &s
	}
	if code, ok := r.int("AddressAcquisition"); ok {
		var a client.ManagementAcquisition
		switch code {
		case 0:
			a = client.ManagementAcquisitionDhcpWithFallback
		case 1:
			a = client.ManagementAcquisitionStatic
		case 2:
			a = client.ManagementAcquisitionDhcp
		default:
			return nil, driver.Device("unknown address acquisition code %d", code)
		}
		m.Acquisition = &a
	}
	if s, ok := r.str("StaticIpAddress"); ok && s != "" {
		m.Address = &s
	}
	m.AllowFrom = allowFromOf(r)
	return client.GetManagement200JSONResponse(m), nil
}
