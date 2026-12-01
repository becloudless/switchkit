package provider

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// fakeDriver is a switch that is no board in particular: it records what the
// provider sends and answers what the test says.
type fakeDriver struct {
	driver.Unimplemented
	caps client.Capabilities

	mu       sync.Mutex
	patched  []client.PortConfig
	vlans    []client.Vlan
	isolated []client.Isolation
	managed  []client.Management
	lags     []client.Lag
	saves    int
	patchErr *driver.Error
}

func (f *fakeDriver) GetCapabilities(context.Context, client.GetCapabilitiesRequestObject) (client.GetCapabilitiesResponseObject, error) {
	return client.GetCapabilities200JSONResponse(f.caps), nil
}

func (f *fakeDriver) PatchPort(_ context.Context, req client.PatchPortRequestObject) (client.PatchPortResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.patchErr != nil {
		return nil, f.patchErr
	}
	f.patched = append(f.patched, *req.Body)
	n, kind, on := req.Port, client.PortKindCopper, true
	name := "port"
	if req.Body.Name != nil {
		name = *req.Body.Name
	}
	return client.PatchPort200JSONResponse(client.Port{Number: &n, Kind: &kind, Enabled: &on, Name: &name, Link: &client.PortLink{Up: false}}), nil
}

func (f *fakeDriver) PutVlan(_ context.Context, req client.PutVlanRequestObject) (client.PutVlanResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vlans = append(f.vlans, *req.Body)
	return client.PutVlan200JSONResponse(*req.Body), nil
}

func (f *fakeDriver) SaveConfig(context.Context, client.SaveConfigRequestObject) (client.SaveConfigResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves++
	return client.SaveConfig204Response{}, nil
}

func newSwitch(t *testing.T, f *fakeDriver) *Switch {
	t.Helper()
	c, err := driver.NewClient(f)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.GetCapabilitiesWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("capabilities: %v", err)
	}
	return &Switch{C: c, Caps: *r.JSON200}
}

func plan(t *testing.T, r resource.Resource, model any) tfsdk.Plan {
	t.Helper()
	var sr resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sr)
	p := tfsdk.Plan{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(context.Background()), nil)}
	if d := p.Set(context.Background(), model); d.HasError() {
		t.Fatal(d)
	}
	return p
}

func emptyState(t *testing.T, r resource.Resource) tfsdk.State {
	t.Helper()
	var sr resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sr)
	return tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(sr.Schema.Type().TerraformType(context.Background()), nil)}
}

func create(t *testing.T, r resource.Resource, sw *Switch, model any) (*resource.CreateResponse, tfsdk.State) {
	t.Helper()
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: sw}, &resource.ConfigureResponse{})
	resp := &resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan(t, r, model)}, resp)
	return resp, resp.State
}

func portPlan(n int64, name types.String) portModel {
	return portModel{
		Port: types.Int64Value(n), Name: name, Enabled: types.BoolUnknown(), Speed: types.StringUnknown(),
		Duplex: types.StringUnknown(), AutoNegotiation: types.BoolUnknown(), FlowControlRx: types.BoolUnknown(),
		FlowControlTx: types.BoolUnknown(), Kind: types.StringUnknown(), LinkUp: types.BoolUnknown(), LinkSpeed: types.StringUnknown(),
	}
}

func TestPortSendsOnlyWhatIsSet(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 8, Persistence: client.Immediate, Features: []client.Feature{}}}
	resp, state := create(t, NewPortResource(), newSwitch(t, f), portPlan(3, types.StringValue("uplink")))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(f.patched) != 1 {
		t.Fatalf("want one PATCH, got %d", len(f.patched))
	}
	c := f.patched[0]
	if c.Name == nil || *c.Name != "uplink" || c.Enabled != nil || c.Speed != nil || c.Duplex != nil || c.AutoNegotiation != nil {
		t.Fatalf("only name must be sent: %+v", c)
	}
	var got portModel
	if d := state.Get(context.Background(), &got); d.HasError() {
		t.Fatal(d)
	}
	if got.Name.ValueString() != "uplink" || !got.Enabled.ValueBool() || got.Kind.ValueString() != "copper" || got.LinkUp.ValueBool() {
		t.Fatalf("unexpected state: %+v", got)
	}
	if f.saves != 0 {
		t.Fatal("an immediate-persistence switch must not be saved")
	}
}

func TestExplicitSaveSwitchIsSaved(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 8, Persistence: client.ExplicitSave, Features: []client.Feature{client.FeatureConfigSave}}}
	resp, _ := create(t, NewPortResource(), newSwitch(t, f), portPlan(1, types.StringValue("a")))
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if f.saves != 1 {
		t.Fatalf("want the configuration saved once, got %d", f.saves)
	}
}

func TestDriverRefusalReachesTheUser(t *testing.T) {
	f := &fakeDriver{
		caps:     client.Capabilities{Board: "whatever", PortCount: 8, Persistence: client.Immediate, Features: []client.Feature{}},
		patchErr: driver.UnsupportedValue("name", "name is too long"),
	}
	resp, _ := create(t, NewPortResource(), newSwitch(t, f), portPlan(1, types.StringValue("a")))
	if !resp.Diagnostics.HasError() {
		t.Fatal("a refusal must be an error")
	}
	d := resp.Diagnostics.Errors()[0]
	if !strings.Contains(d.Detail(), "name is too long") || !strings.Contains(d.Detail(), "does not accept that value") {
		t.Fatalf("the reason of the driver must be shown: %s", d.Detail())
	}
}

func TestMissingFeatureFailsBeforeWriting(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 8, Persistence: client.Immediate, Features: []client.Feature{}}}
	resp, _ := create(t, NewPoeResource(), newSwitch(t, f), poeModel{
		Port: types.Int64Value(1), Mode: types.StringValue("auto"), VoltageLevel: types.StringUnknown(),
		LldpEnabled: types.BoolUnknown(), Status: types.StringUnknown(), PowerW: types.Float64Unknown(),
	})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), `"poe"`) {
		t.Fatalf("want an error naming the missing feature, got %v", resp.Diagnostics)
	}
}

func int64Set(vals ...int64) types.Set {
	elems := make([]attr.Value, len(vals))
	for i, v := range vals {
		elems[i] = types.Int64Value(v)
	}
	return types.SetValueMust(types.Int64Type, elems)
}

func vlanCaps(tagging client.VlanTaggingModel) client.Capabilities {
	c := client.Capabilities{Board: "whatever", PortCount: 8, Persistence: client.Immediate, Features: []client.Feature{}}
	c.Limits.VlanTagging = &tagging
	return c
}

func TestVlanMembershipOnly(t *testing.T) {
	f := &fakeDriver{caps: vlanCaps(client.MembershipOnly)}
	resp, state := create(t, NewVlanResource(), newSwitch(t, f), vlanModel{
		VlanID: types.Int64Value(10), Name: types.StringValue("iot"),
		Ports: int64Set(2, 1), TaggedPorts: types.SetNull(types.Int64Type), UntaggedPorts: types.SetNull(types.Int64Type),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	v := f.vlans[0]
	if len(v.Members) != 2 || v.Members[0].Port != 1 || v.Members[0].Tagging != nil {
		t.Fatalf("members are ports without tagging: %+v", v.Members)
	}
	var got vlanModel
	state.Get(context.Background(), &got)
	if len(got.Ports.Elements()) != 2 || !got.TaggedPorts.IsNull() {
		t.Fatalf("unexpected state: %+v", got)
	}

	resp, _ = create(t, NewVlanResource(), newSwitch(t, f), vlanModel{
		VlanID: types.Int64Value(11), Name: types.StringNull(),
		Ports: types.SetNull(types.Int64Type), TaggedPorts: int64Set(1), UntaggedPorts: types.SetNull(types.Int64Type),
	})
	if !resp.Diagnostics.HasError() {
		t.Fatal("tagged_ports must be refused on a membership-only switch")
	}
}

func TestVlanPerVlan(t *testing.T) {
	f := &fakeDriver{caps: vlanCaps(client.PerVlan)}
	resp, state := create(t, NewVlanResource(), newSwitch(t, f), vlanModel{
		VlanID: types.Int64Value(10), Name: types.StringValue("iot"),
		Ports: types.SetNull(types.Int64Type), TaggedPorts: int64Set(9), UntaggedPorts: int64Set(1, 2),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var tagged, untagged []int
	for _, m := range f.vlans[0].Members {
		switch *m.Tagging {
		case client.TaggingTagged:
			tagged = append(tagged, m.Port)
		case client.TaggingUntagged:
			untagged = append(untagged, m.Port)
		}
	}
	if len(tagged) != 1 || tagged[0] != 9 || len(untagged) != 2 {
		t.Fatalf("tagging not sent: %+v", f.vlans[0].Members)
	}
	var got vlanModel
	state.Get(context.Background(), &got)
	if !got.Ports.IsNull() || len(got.TaggedPorts.Elements()) != 1 || len(got.UntaggedPorts.Elements()) != 2 {
		t.Fatalf("unexpected state: %+v", got)
	}

	resp, _ = create(t, NewVlanResource(), newSwitch(t, f), vlanModel{
		VlanID: types.Int64Value(11), Name: types.StringNull(),
		Ports: int64Set(1), TaggedPorts: types.SetNull(types.Int64Type), UntaggedPorts: types.SetNull(types.Int64Type),
	})
	if !resp.Diagnostics.HasError() {
		t.Fatal("ports must be refused on a per-vlan switch")
	}
}

func TestStatusError(t *testing.T) {
	err := statusError("do it", 501, []byte(`{"code":"unsupported_feature","message":"no stp"}`))
	if err == nil || !strings.Contains(err.Error(), "does not support it") || !strings.Contains(err.Error(), "no stp") {
		t.Fatalf("unexpected: %v", err)
	}
	if statusError("do it", 204, nil) != nil {
		t.Fatal("2xx is not an error")
	}
	if err := statusError("do it", 502, []byte("bad gateway")); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("unexpected: %v", err)
	}
}
