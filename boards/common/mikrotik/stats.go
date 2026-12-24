package mikrotik

import (
	"context"
	"math"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// statField says which wire field(s) feed a counter: the generators name the
// same counter differently on the classic and the lite boards.
type statField struct {
	names []string
	set   func(*client.PortStats, int64)
}

var statFields = []statField{
	{[]string{"RxBytes", "Bytes"}, func(s *client.PortStats, v int64) { s.RxBytes = &v }},
	{[]string{"TxBytes"}, func(s *client.PortStats, v int64) { s.TxBytes = &v }},
	{[]string{"RxTotalPackets", "TotalPackets"}, func(s *client.PortStats, v int64) { s.RxPackets = &v }},
	{[]string{"TxTotalPackets"}, func(s *client.PortStats, v int64) { s.TxPackets = &v }},
	{[]string{"RxUnicasts", "Unicasts"}, func(s *client.PortStats, v int64) { s.RxUnicast = &v }},
	{[]string{"TxUnicasts"}, func(s *client.PortStats, v int64) { s.TxUnicast = &v }},
	{[]string{"RxBroadcasts", "Broadcasts"}, func(s *client.PortStats, v int64) { s.RxBroadcast = &v }},
	{[]string{"TxBroadcasts"}, func(s *client.PortStats, v int64) { s.TxBroadcast = &v }},
	{[]string{"RxMulticasts", "Multicasts"}, func(s *client.PortStats, v int64) { s.RxMulticast = &v }},
	{[]string{"TxMulticasts"}, func(s *client.PortStats, v int64) { s.TxMulticast = &v }},
	{[]string{"RxErrors"}, func(s *client.PortStats, v int64) { s.RxErrors = &v }},
	{[]string{"RxFcsErrors", "FcsErrors"}, func(s *client.PortStats, v int64) { s.RxFcsErrors = &v }},
	{[]string{"RxPauses", "Pauses"}, func(s *client.PortStats, v int64) { s.RxPauses = &v }},
	{[]string{"TxPauses"}, func(s *client.PortStats, v int64) { s.TxPauses = &v }},
	{[]string{"TxCollisions", "Collisions"}, func(s *client.PortStats, v int64) { s.TxCollisions = &v }},
}

func (d *Driver) readStats(ctx context.Context) ([]client.PortStats, error) {
	page, err := d.read(ctx, d.pages.Stats, "stats")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	out := make([]client.PortStats, d.spec.ports())
	for i := range out {
		out[i].Port = i + 1
	}
	for _, f := range statFields {
		name := ""
		for _, n := range f.names {
			if r.present(n) {
				name = n
				break
			}
		}
		if name == "" {
			continue
		}
		vals, _ := r.ints(name)
		for i := range out {
			if v, ok := at(vals, i); ok {
				f.set(&out[i], v)
			}
		}
	}
	return out, nil
}

// ListPortStats returns the counters of every port.
func (d *Driver) ListPortStats(ctx context.Context, _ client.ListPortStatsRequestObject) (client.ListPortStatsResponseObject, error) {
	stats, err := d.readStats(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListPortStats200JSONResponse(stats), nil
}

// GetPortStats returns the counters of one port.
func (d *Driver) GetPortStats(ctx context.Context, req client.GetPortStatsRequestObject) (client.GetPortStatsResponseObject, error) {
	i, err := d.port(req.Port)
	if err != nil {
		return nil, err
	}
	stats, err := d.readStats(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPortStats200JSONResponse(stats[i]), nil
}

func (d *Driver) sfpPort(n int) (int, error) {
	if n <= d.spec.Copper || n > d.spec.ports() {
		return 0, driver.NotFound("port %d is not an SFP port (%d to %d)", n, d.spec.Copper+1, d.spec.ports())
	}
	return n - d.spec.Copper - 1, nil
}

func (d *Driver) readSfp(ctx context.Context) ([]client.Sfp, error) {
	page, err := d.read(ctx, d.pages.Sfp, "sfp")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	vendor, _ := r.strings("Vendor")
	partNumber, _ := r.strings("PartNumber")
	revision, _ := r.strings("Revision")
	serial, _ := r.strings("Serial")
	date, _ := r.strings("Date")
	typ, _ := r.strings("Type")
	temp, _ := r.ints("Temperature")
	volt, _ := r.ints("Voltage")
	bias, _ := r.ints("TxBias")
	tx, _ := r.ints("TxPower")
	rx, _ := r.ints("RxPower")

	str := func(s []string, i int) *string {
		if v, ok := at(s, i); ok && v != "" {
			return &v
		}
		return nil
	}
	out := make([]client.Sfp, d.spec.SFP)
	for i := range out {
		s := client.Sfp{Port: d.spec.Copper + i + 1}
		s.Vendor, s.PartNumber, s.Revision = str(vendor, i), str(partNumber, i), str(revision, i)
		s.Serial, s.ManufactureDate, s.Type = str(serial, i), str(date, i), str(typ, i)
		// an empty cage, and a module without diagnostics, report -128 and zeros
		if v, ok := at(temp, i); ok && signed(v) != noTemperature {
			c := float32(signed(v))
			s.TemperatureC = &c
		}
		s.Present = s.Vendor != nil || s.TemperatureC != nil
		if s.Present {
			if v, ok := at(volt, i); ok && v != 0 {
				x := float32(v) / 1000
				s.VoltageV = &x
			}
			if v, ok := at(bias, i); ok && v != 0 {
				x := float32(v)
				s.TxBiasMa = &x
			}
			if v, ok := at(tx, i); ok {
				s.TxPowerDbm = dBm(v)
			}
			if v, ok := at(rx, i); ok {
				s.RxPowerDbm = dBm(v)
			}
		}
		out[i] = s
	}
	return out, nil
}

// dBm converts an optical power of the wire, in units of 0.1 µW; nil without light.
func dBm(v int64) *float32 {
	if v <= 0 {
		return nil
	}
	x := float32(10 * math.Log10(float64(v)/10000))
	return &x
}

// ListSfp returns the transceiver diagnostics of every SFP port.
func (d *Driver) ListSfp(ctx context.Context, _ client.ListSfpRequestObject) (client.ListSfpResponseObject, error) {
	sfps, err := d.readSfp(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListSfp200JSONResponse(sfps), nil
}

// GetSfp returns the transceiver diagnostics of one SFP port.
func (d *Driver) GetSfp(ctx context.Context, req client.GetSfpRequestObject) (client.GetSfpResponseObject, error) {
	i, err := d.sfpPort(req.Port)
	if err != nil {
		return nil, err
	}
	sfps, err := d.readSfp(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetSfp200JSONResponse(sfps[i]), nil
}
