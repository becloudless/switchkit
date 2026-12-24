package mikrotik

import (
	"context"
	"math"

	"github.com/becloudless/switchkit/client"
)

// The sensors are in the sys page. The boards do not have the same ones: a
// field the board lacks or does not send is left out.

// noTemperature is what a board sends for a sensor it does not have.
const noTemperature = -128

// signed reads a 16 or 32 bit two's complement wire value.
func signed(v int64) int64 {
	if v > math.MaxUint16 {
		return int64(int32(uint32(v)))
	}
	return int64(int16(uint16(v)))
}

// temperature reads a signed field.
func (r rec) temperature(name string) *float32 {
	v, ok := r.int(name)
	if !ok || signed(v) == noTemperature {
		return nil
	}
	f := float32(signed(v))
	return &f
}

// measure reads a voltage, current or power: the wire value divided by scale.
// Zero means there is nothing to measure.
func (r rec) measure(name string, scale float32) *float32 {
	v, ok := r.int(name)
	if !ok || v == 0 {
		return nil
	}
	f := float32(v) / scale
	return &f
}

// GetHealth reads the sensors of the switch.
func (d *Driver) GetHealth(ctx context.Context, _ client.GetHealthRequestObject) (client.GetHealthResponseObject, error) {
	page, err := d.read(ctx, d.pages.Sys, "sys")
	if err != nil {
		return nil, err
	}
	r := recOf(page)
	h := client.Health{
		TemperatureC:      r.temperature("Temperature"),
		CpuTemperatureC:   r.temperature("CpuTemperature"),
		BoardTemperatureC: r.temperature("BoardTemperature1"),
		InputVoltageV:     r.measure("Voltage", 10),
		PowerConsumptionW: r.measure("PowerConsumption", 10),
	}

	var fans []struct {
		Index int  `json:"index"`
		Rpm   *int `json:"rpm,omitempty"`
	}
	for i, name := range []string{"Fan1", "Fan2", "Fan3", "Fan4"} {
		if v, ok := r.int(name); ok {
			rpm := int(v)
			fans = append(fans, struct {
				Index int  `json:"index"`
				Rpm   *int `json:"rpm,omitempty"`
			}{Index: i + 1, Rpm: &rpm})
		}
	}
	if fans != nil {
		h.Fans = &fans
	}

	var psus []struct {
		CurrentA *float32                `json:"currentA,omitempty"`
		Index    int                     `json:"index"`
		Status   client.HealthPsusStatus `json:"status"`
		VoltageV *float32                `json:"voltageV,omitempty"`
	}
	for i, prefix := range []string{"Psu1", "Psu2"} {
		voltage, current := r.measure(prefix+"Voltage", 100), r.measure(prefix+"Current", 1000)
		status := client.HealthPsusStatus("unknown")
		code, reported := r.int(prefix)
		if reported {
			status = "failed"
			if code == 1 {
				status = "ok"
			}
		}
		// an input without a power supply reads zero
		if voltage == nil && current == nil && !reported {
			continue
		}
		psus = append(psus, struct {
			CurrentA *float32                `json:"currentA,omitempty"`
			Index    int                     `json:"index"`
			Status   client.HealthPsusStatus `json:"status"`
			VoltageV *float32                `json:"voltageV,omitempty"`
		}{CurrentA: current, Index: i + 1, Status: status, VoltageV: voltage})
	}
	if psus != nil {
		h.Psus = &psus
	}
	return client.GetHealth200JSONResponse(h), nil
}
