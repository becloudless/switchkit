package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

func (f *fakeDriver) PutIsolation(_ context.Context, req client.PutIsolationRequestObject) (client.PutIsolationResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.isolated = append(f.isolated, *req.Body)
	return client.PutIsolation200JSONResponse(*req.Body), nil
}

func (f *fakeDriver) PutManagement(_ context.Context, req client.PutManagementRequestObject) (client.PutManagementResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.managed = append(f.managed, *req.Body)
	return client.PutManagement200JSONResponse(*req.Body), nil
}

func TestIsolationSendsThePortsAndResetsOnDelete(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 4, Persistence: client.Immediate, Features: []client.Feature{client.FeaturePortIsolation}}}
	sw := newSwitch(t, f)
	r := NewPortIsolationResource()
	resp, state := create(t, r, sw, portIsolationModel{Port: types.Int64Value(2), ForwardTo: int64Set(4, 1)})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if got := f.isolated[0]; got.Port != 2 || len(got.ForwardTo) != 2 || got.ForwardTo[0] != 1 || got.ForwardTo[1] != 4 {
		t.Fatalf("unexpected isolation: %+v", got)
	}

	del := &resource.DeleteResponse{}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, del)
	if del.Diagnostics.HasError() {
		t.Fatal(del.Diagnostics)
	}
	if got := f.isolated[1]; got.Port != 2 || len(got.ForwardTo) != 3 || got.ForwardTo[0] != 1 || got.ForwardTo[1] != 3 || got.ForwardTo[2] != 4 {
		t.Fatalf("delete must forward to every other port: %+v", got)
	}
}

func TestManagementSendsOnlyWhatIsSet(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 4, Persistence: client.Immediate, Features: []client.Feature{}}}
	resp, _ := create(t, NewManagementResource(), newSwitch(t, f), managementModel{
		ID: types.StringUnknown(), Identity: types.StringValue("net-poe"), Acquisition: types.StringUnknown(),
		Address: types.StringUnknown(), Netmask: types.StringUnknown(), Gateway: types.StringUnknown(),
		AllowFromVlan: types.Int64Value(10), AllowFromAddress: types.StringUnknown(), AllowFromPrefixLength: types.Int64Unknown(),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	m := f.managed[0]
	if m.Identity == nil || *m.Identity != "net-poe" || m.Address != nil || m.Acquisition != nil || m.Netmask != nil ||
		m.AllowFrom == nil || *m.AllowFrom.Vlan != 10 || m.AllowFrom.Address != nil {
		t.Fatalf("only identity and the VLAN must be sent: %+v", m)
	}
}

func (f *fakeDriver) PutLag(_ context.Context, req client.PutLagRequestObject) (client.PutLagResponseObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lags = append(f.lags, *req.Body)
	return client.PutLag200JSONResponse(*req.Body), nil
}

func TestLagSendsTheModeAndMembers(t *testing.T) {
	f := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 10, Persistence: client.ExplicitSave, Features: []client.Feature{client.FeatureLags, client.FeatureConfigSave}}}
	resp, _ := create(t, NewLagResource(), newSwitch(t, f), lagModel{LagID: types.Int64Value(1), Mode: types.StringValue("lacp-active"), Members: int64Set(10, 9)})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	l := f.lags[0]
	if l.Id != 1 || l.Mode != client.LagModeLacpActive || len(l.Members) != 2 || l.Members[0] != 9 || l.Members[1] != 10 {
		t.Fatalf("unexpected group: %+v", l)
	}
	if f.saves != 1 {
		t.Fatalf("an explicit-save switch must be saved once, got %d", f.saves)
	}

	missing := &fakeDriver{caps: client.Capabilities{Board: "whatever", PortCount: 4, Persistence: client.Immediate, Features: []client.Feature{}}}
	bad, _ := create(t, NewLagResource(), newSwitch(t, missing), lagModel{LagID: types.Int64Value(1), Mode: types.StringValue("static"), Members: int64Set(1, 2)})
	if !bad.Diagnostics.HasError() {
		t.Fatal("a switch without the lags feature must be refused")
	}
}
