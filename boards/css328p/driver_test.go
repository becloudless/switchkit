package css328p_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/boards/common/mikrotik/mikrotiktest"
	"github.com/becloudless/switchkit/boards/css328p"
	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

const all28 = 1<<28 - 1

func repeat(v any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func decode[T any](t *testing.T, v map[string]any) *T {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

type fixture struct {
	link  *css328p.LinkPage
	fwd   *css328p.FwdPage
	vlans *css328p.VlanList
	poe   *css328p.PoePage
	sys   *css328p.SysPage
	c     *client.ClientWithResponses
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	names := make([]any, 28)
	for i := range names {
		names[i] = fmt.Sprintf("p%d", i+1)
	}
	f := &fixture{
		link: decode[css328p.LinkPage](t, map[string]any{
			"en": all28, "an": all28, "dpxc": all28, "dpx": all28, "lnk": 1,
			"nm": names, "spdc": repeat(2, 28), "spd": repeat(2, 28),
		}),
		fwd: decode[css328p.FwdPage](t, withIsolation(map[string]any{
			"vlan": repeat(0, 28), "vlni": repeat(0, 28), "dvid": repeat(1, 28), "fvid": 0,
		})),
		vlans: &css328p.VlanList{*decode[css328p.VlanItem](t, map[string]any{"vid": 1, "nm": "default", "mbr": all28})},
		poe: decode[css328p.PoePage](t, map[string]any{
			"poe": repeat(2, 24), "lvl": repeat(0, 24), "poes": repeat(1, 24), "prio": repeat(0, 24),
			"pwr": repeat(0, 24), "volt": repeat(0, 24), "curr": repeat(0, 24), "ldpw": repeat(0, 24), "lldp": 0,
		}),
	}
	sys := decode[css328p.SysPage](t, map[string]any{"brd": "CSS328P", "id": "tor", "mac": "AA:BB:CC:DD:EE:FF", "ip": "192.168.10.240", "iptp": 1, "avln": 0, "alla": "0.0.0.0", "allm": 0})
	f.sys = sys
	d := mikrotik.New(css328p.Spec, mikrotik.Pages{
		Sys:  mikrotiktest.Page(sys),
		Link: mikrotiktest.Page(f.link),
		Fwd:  mikrotiktest.Page(f.fwd),
		Vlan: mikrotiktest.Page(f.vlans),
		Poe:  mikrotiktest.Page(f.poe),
	})
	c, err := driver.NewClient(d)
	if err != nil {
		t.Fatal(err)
	}
	f.c = c
	return f
}

func ptr[T any](v T) *T { return &v }

func TestCapabilities(t *testing.T) {
	f := newFixture(t)
	r, err := f.c.GetCapabilitiesWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("capabilities: %v %s", err, r.Body)
	}
	caps := r.JSON200
	if caps.Board != "css328p" || caps.PortCount != 28 || caps.Persistence != client.Immediate {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	has := func(f client.Feature) bool {
		for _, x := range caps.Features {
			if x == f {
				return true
			}
		}
		return false
	}
	if !has(client.FeaturePoe) || !has(client.FeaturePortVlans) || has(client.FeatureSfp) || has(client.FeaturePortStats) {
		t.Fatalf("features follow the pages the board gave: %v", caps.Features)
	}
	if caps.Limits.VlanTagging == nil || *caps.Limits.VlanTagging != client.MembershipOnly {
		t.Fatalf("MikroTik tagging is membership-only: %+v", caps.Limits)
	}
}

func TestPatchPortKeepsTheOtherPorts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r, err := f.c.PatchPortWithResponse(ctx, 3, client.PatchPortJSONRequestBody{
		Name: ptr("uplink"), Speed: ptr(client.N100M), Enabled: ptr(false),
	})
	if err != nil || r.JSON200 == nil {
		t.Fatalf("patch: %v %s", err, r.Body)
	}
	p := r.JSON200
	if *p.Name != "uplink" || *p.Speed != client.N100M || *p.Enabled {
		t.Fatalf("unexpected port: %+v", p)
	}
	list, err := f.c.ListPortsWithResponse(ctx)
	if err != nil || list.JSON200 == nil {
		t.Fatal(err)
	}
	for _, q := range *list.JSON200 {
		if *q.Number == 3 {
			continue
		}
		if !*q.Enabled || *q.Speed != client.N1G || *q.Name != fmt.Sprintf("p%d", *q.Number) {
			t.Fatalf("port %d changed: %+v", *q.Number, q)
		}
	}
}

func TestPatchPortRejectsWithoutChanging(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	before, _ := json.Marshal(f.link)

	r, err := f.c.PatchPortWithResponse(ctx, 1, client.PatchPortJSONRequestBody{
		Enabled: ptr(false), Name: ptr(strings.Repeat("x", 40)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode() != http.StatusUnprocessableEntity || r.JSON422 == nil || r.JSON422.Code != client.ProblemCodeUnsupportedValue {
		t.Fatalf("want 422 unsupported_value, got %d %s", r.StatusCode(), r.Body)
	}
	after, _ := json.Marshal(f.link)
	if string(before) != string(after) {
		t.Fatal("a rejected patch changed the switch")
	}

	r, err = f.c.PatchPortWithResponse(ctx, 29, client.PatchPortJSONRequestBody{Enabled: ptr(false)})
	if err != nil || r.StatusCode() != http.StatusNotFound {
		t.Fatalf("want 404 for port 29, got %d %v", r.StatusCode(), err)
	}
}

func TestUnsupportedFeatureIs501(t *testing.T) {
	f := newFixture(t)
	r, err := f.c.GetStpWithResponse(context.Background())
	if err != nil || r.StatusCode() != http.StatusNotImplemented || r.JSON501 == nil {
		t.Fatalf("want 501, got %d %s %v", r.StatusCode(), r.Body, err)
	}
}

func TestVlans(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	r, err := f.c.PutVlanWithResponse(ctx, 10, client.PutVlanJSONRequestBody{
		Id: 10, Name: ptr("iot"), Members: []client.VlanMember{{Port: 1}, {Port: 2}},
	})
	if err != nil || r.StatusCode() != http.StatusOK {
		t.Fatalf("put vlan: %d %s %v", r.StatusCode(), r.Body, err)
	}
	g, err := f.c.GetVlanWithResponse(ctx, 10)
	if err != nil || g.JSON200 == nil {
		t.Fatalf("get vlan: %v %s", err, g.Body)
	}
	if *g.JSON200.Name != "iot" || len(g.JSON200.Members) != 2 || g.JSON200.Members[1].Port != 2 {
		t.Fatalf("unexpected vlan: %+v", g.JSON200)
	}

	bad, err := f.c.PutVlanWithResponse(ctx, 11, client.PutVlanJSONRequestBody{
		Id: 11, Members: []client.VlanMember{{Port: 1, Tagging: ptr(client.TaggingTagged)}},
	})
	if err != nil || bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("tagging on a membership-only board must be 422, got %d %s", bad.StatusCode(), bad.Body)
	}

	del, err := f.c.DeleteVlanWithResponse(ctx, 10)
	if err != nil || del.StatusCode() >= 300 {
		t.Fatalf("delete: %d %s %v", del.StatusCode(), del.Body, err)
	}
	list, err := f.c.ListVlansWithResponse(ctx)
	if err != nil || list.JSON200 == nil || len(*list.JSON200) != 1 || (*list.JSON200)[0].Id != 1 {
		t.Fatalf("after delete: %v %s", err, list.Body)
	}
}

func TestPortVlan(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	mode := client.VlanModeStrict
	r, err := f.c.PatchPortVlanWithResponse(ctx, 5, client.PatchPortVlanJSONRequestBody{Mode: &mode, Pvid: ptr(10)})
	if err != nil || r.JSON200 == nil {
		t.Fatalf("patch port vlan: %d %s %v", r.StatusCode(), r.Body, err)
	}
	if *r.JSON200.Mode != client.VlanModeStrict || *r.JSON200.Pvid != 10 {
		t.Fatalf("unexpected: %+v", r.JSON200)
	}
	o, err := f.c.GetPortVlanWithResponse(ctx, 6)
	if err != nil || o.JSON200 == nil || *o.JSON200.Pvid != 1 || *o.JSON200.Mode != client.VlanModeDisabled {
		t.Fatalf("port 6 must be untouched: %d %s", o.StatusCode(), o.Body)
	}
}

func TestPoe(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r, err := f.c.PatchPoeWithResponse(ctx, 2, client.PatchPoeJSONRequestBody{Mode: ptr(client.PoeModeOff)})
	if err != nil || r.JSON200 == nil || *r.JSON200.Mode != client.PoeModeOff {
		t.Fatalf("patch poe: %d %s %v", r.StatusCode(), r.Body, err)
	}
	o, _ := f.c.GetPoeWithResponse(ctx, 1)
	if o.JSON200 == nil || *o.JSON200.Mode != client.PoeModeAuto {
		t.Fatalf("poe port 1 must be untouched: %s", o.Body)
	}
	n, _ := f.c.GetPoeWithResponse(ctx, 25)
	if n.StatusCode() != http.StatusNotFound {
		t.Fatalf("port 25 has no PoE: %d", n.StatusCode())
	}
}

// withIsolation adds the isolation rows a device sends: every port may forward
// to every other port.
func withIsolation(page map[string]any) map[string]any {
	for i := 0; i < 28; i++ {
		page[fmt.Sprintf("fp%d", i+1)] = all28 &^ (1 << i)
	}
	return page
}

func TestIsolation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	caps, _ := f.c.GetCapabilitiesWithResponse(ctx)
	found := false
	for _, x := range caps.JSON200.Features {
		found = found || x == client.FeaturePortIsolation
	}
	if !found {
		t.Fatalf("portIsolation must be listed: %v", caps.JSON200.Features)
	}

	r, err := f.c.GetIsolationWithResponse(ctx, 2)
	if err != nil || r.JSON200 == nil || len(r.JSON200.ForwardTo) != 27 {
		t.Fatalf("default: %v %s", err, r.Body)
	}
	for _, p := range r.JSON200.ForwardTo {
		if p == 2 {
			t.Fatal("the own port must not be reported")
		}
	}

	p, err := f.c.PutIsolationWithResponse(ctx, 2, client.PutIsolationJSONRequestBody{Port: 2, ForwardTo: []int{1, 28}})
	if err != nil || p.JSON200 == nil || len(p.JSON200.ForwardTo) != 2 || p.JSON200.ForwardTo[0] != 1 || p.JSON200.ForwardTo[1] != 28 {
		t.Fatalf("put: %d %s %v", p.StatusCode(), p.Body, err)
	}
	if got := *f.fwd.FromPort2; got != 1|1<<27 {
		t.Fatalf("only the ports asked for are set (the own bit was clear), got %b", got)
	}
	if o, _ := f.c.GetIsolationWithResponse(ctx, 3); o.JSON200 == nil || len(o.JSON200.ForwardTo) != 27 {
		t.Fatalf("another port changed: %s", o.Body)
	}

	for name, body := range map[string]client.Isolation{
		"itself":  {Port: 2, ForwardTo: []int{2}},
		"unknown": {Port: 2, ForwardTo: []int{29}},
	} {
		if bad, _ := f.c.PutIsolationWithResponse(ctx, 2, body); bad.StatusCode() != http.StatusUnprocessableEntity {
			t.Fatalf("%s must be refused, got %d %s", name, bad.StatusCode(), bad.Body)
		}
	}
	if nf, _ := f.c.GetIsolationWithResponse(ctx, 29); nf.StatusCode() != http.StatusNotFound {
		t.Fatalf("port 29: %d", nf.StatusCode())
	}
}

func TestManagement(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	r, err := f.c.GetManagementWithResponse(ctx)
	if err != nil || r.JSON200 == nil || *r.JSON200.Identity != "tor" || *r.JSON200.Address != "192.168.10.240" ||
		*r.JSON200.Acquisition != client.ManagementAcquisitionStatic || *r.JSON200.AllowFrom.Vlan != 0 {
		t.Fatalf("get: %v %s", err, r.Body)
	}

	p, err := f.c.PutManagementWithResponse(ctx, client.PutManagementJSONRequestBody{
		Identity: ptr("net-poe"),
		AllowFrom: &struct {
			Address      *string `json:"address,omitempty"`
			Ports        *[]int  `json:"ports,omitempty"`
			PrefixLength *int    `json:"prefixLength,omitempty"`
			Vlan         *int    `json:"vlan,omitempty"`
		}{Vlan: ptr(10)},
	})
	if err != nil || p.JSON200 == nil || *p.JSON200.Identity != "net-poe" || *p.JSON200.AllowFrom.Vlan != 10 {
		t.Fatalf("put: %d %s %v", p.StatusCode(), p.Body, err)
	}
	if *f.sys.Identity != "net-poe" || *f.sys.AllowFromVlan != 10 || *f.sys.StaticIpAddress != "192.168.10.240" || int64(*f.sys.AddressAcquisition) != 1 {
		t.Fatalf("only the given fields change: %+v", f.sys)
	}

	for name, body := range map[string]client.Management{
		"gateway": {Gateway: ptr("192.168.10.254")},
		"dns":     {Dns: &[]string{"1.1.1.1"}},
	} {
		if bad, _ := f.c.PutManagementWithResponse(ctx, body); bad.StatusCode() != http.StatusUnprocessableEntity {
			t.Fatalf("%s must be refused, got %d %s", name, bad.StatusCode(), bad.Body)
		}
	}
}
