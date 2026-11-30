package exporter

import (
	"context"
	"fmt"
	"strconv"

	"github.com/becloudless/switchkit/client"
)

func collectDevice(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.GetDeviceWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the device: %w", err)
	}
	d := r.JSON200
	if d == nil {
		return unexpected("read the device", r.StatusCode())
	}
	em.gauge(deviceInfo, 1, d.Board, d.Vendor, d.Model, str(d.SerialNumber), str(d.MacAddress),
		str(d.FirmwareVersion), str(d.FirmwareBuild), str(d.HardwareVersion))
	gaugeOf(em, deviceUptime, d.UptimeSeconds, 1)
	return nil
}

func collectHealth(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.GetHealthWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the health: %w", err)
	}
	h := r.JSON200
	if h == nil {
		return unexpected("read the health", r.StatusCode())
	}
	gaugeOf(em, temperature, h.TemperatureC, 1, "board")
	gaugeOf(em, temperature, h.BoardTemperatureC, 1, "board")
	gaugeOf(em, temperature, h.CpuTemperatureC, 1, "cpu")
	gaugeOf(em, inputVoltage, h.InputVoltageV, 1)
	gaugeOf(em, powerUse, h.PowerConsumptionW, 1)
	if h.Fans != nil {
		for _, f := range *h.Fans {
			gaugeOf(em, fanSpeed, f.Rpm, 1, strconv.Itoa(f.Index))
		}
	}
	if h.Psus != nil {
		for _, p := range *h.Psus {
			idx := strconv.Itoa(p.Index)
			if p.Status != client.HealthPsusStatus("unknown") {
				em.gauge(psuUp, boolValue(p.Status == client.HealthPsusStatus("ok")), idx)
			}
			gaugeOf(em, psuVoltage, p.VoltageV, 1, idx)
			gaugeOf(em, psuCurrent, p.CurrentA, 1, idx)
		}
	}
	return nil
}

// speedBits are the bits per second of the speeds of the common API.
var speedBits = map[client.LinkSpeed]float64{
	"10M": 10e6, "100M": 100e6, "200M": 200e6, "1G": 1e9, "2.5G": 2.5e9, "5G": 5e9, "10G": 10e9, "40G": 40e9,
}

func collectPorts(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.ListPortsWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the ports: %w", err)
	}
	if r.JSON200 == nil {
		return unexpected("read the ports", r.StatusCode())
	}
	for _, p := range *r.JSON200 {
		if p.Number == nil {
			continue
		}
		port := strconv.Itoa(*p.Number)
		kind := ""
		if p.Kind != nil {
			kind = string(*p.Kind)
		}
		em.gauge(portInfo, 1, port, str(p.Name), kind)
		boolOf(em, portEnabled, p.Enabled, port)
		boolOf(em, portAutoneg, p.AutoNegotiation, port)
		if p.Link == nil {
			continue
		}
		em.gauge(portLinkUp, boolValue(p.Link.Up), port)
		if p.Link.Speed != nil {
			if bits, ok := speedBits[*p.Link.Speed]; ok {
				em.gauge(portSpeed, bits, port)
			}
		}
		if p.Link.Duplex != nil {
			em.gauge(portDuplex, boolValue(*p.Link.Duplex == client.Full), port)
		}
	}
	return nil
}

func collectStats(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.ListPortStatsWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the counters: %w", err)
	}
	if r.JSON200 == nil {
		return unexpected("read the counters", r.StatusCode())
	}
	for i := range *r.JSON200 {
		s := &(*r.JSON200)[i]
		port := strconv.Itoa(s.Port)
		for _, m := range statsCounters {
			counterOf(em, m.desc, m.get(s), port)
		}
		gaugeOf(em, rxBitsPerSec, s.RxBitsPerSecond, 1, port)
		gaugeOf(em, txBitsPerSec, s.TxBitsPerSecond, 1, port)
		if s.RxFrameSizes != nil {
			for size, n := range *s.RxFrameSizes {
				counterOf(em, rxFrames, &n, port, size)
			}
		}
		if s.TxFrameSizes != nil {
			for size, n := range *s.TxFrameSizes {
				counterOf(em, txFrames, &n, port, size)
			}
		}
	}
	return nil
}

// poeStatuses are every status of the common API, so a port reports one series
// per status (a state set).
var poeStatuses = []client.PoeStatus{
	client.PoeStatusNone, client.PoeStatusDisabled, client.PoeStatusWaitingForLoad, client.PoeStatusPoweredOn,
	client.PoeStatusOverload, client.PoeStatusShortCircuit, client.PoeStatusVoltageTooHigh,
	client.PoeStatusVoltageTooLow, client.PoeStatusCurrentTooLow, client.PoeStatusPowerCycle,
	client.PoeStatusControllerError,
}

func collectPoe(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.ListPoeWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the PoE: %w", err)
	}
	if r.JSON200 == nil {
		return unexpected("read the PoE", r.StatusCode())
	}
	for _, p := range *r.JSON200 {
		port := strconv.Itoa(p.Port)
		if p.Status != nil {
			for _, s := range poeStatuses {
				em.gauge(poeStatus, boolValue(s == *p.Status), port, string(s))
			}
		}
		gaugeOf(em, poePower, p.PowerW, 1, port)
		gaugeOf(em, poeVoltage, p.VoltageV, 1, port)
		gaugeOf(em, poeCurrent, p.CurrentMa, 0.001, port)
	}
	return nil
}

func collectSfp(ctx context.Context, c client.ClientWithResponsesInterface, em *emitter, _ *client.Capabilities) error {
	r, err := c.ListSfpWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("read the transceivers: %w", err)
	}
	if r.JSON200 == nil {
		return unexpected("read the transceivers", r.StatusCode())
	}
	for _, s := range *r.JSON200 {
		port := strconv.Itoa(s.Port)
		em.gauge(sfpPresent, boolValue(s.Present), port)
		if !s.Present {
			continue
		}
		em.gauge(sfpInfo, 1, port, str(s.Vendor), str(s.PartNumber), str(s.Revision), str(s.Serial), str(s.Type), str(s.ManufactureDate))
		gaugeOf(em, sfpTemp, s.TemperatureC, 1, port)
		gaugeOf(em, sfpVoltage, s.VoltageV, 1, port)
		gaugeOf(em, sfpTxBias, s.TxBiasMa, 0.001, port)
		gaugeOf(em, sfpTxPower, s.TxPowerDbm, 1, port)
		gaugeOf(em, sfpRxPower, s.RxPowerDbm, 1, port)
	}
	return nil
}
