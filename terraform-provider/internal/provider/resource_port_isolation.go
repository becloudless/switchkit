package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

var (
	_ resource.Resource                = &portIsolationResource{}
	_ resource.ResourceWithConfigure   = &portIsolationResource{}
	_ resource.ResourceWithImportState = &portIsolationResource{}
)

// NewPortIsolationResource is the switchkit_port_isolation resource.
func NewPortIsolationResource() resource.Resource { return &portIsolationResource{} }

type portIsolationResource struct{ switchResource }

type portIsolationModel struct {
	Port      types.Int64 `tfsdk:"port"`
	ForwardTo types.Set   `tfsdk:"forward_to"`
}

func (r *portIsolationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_port_isolation"
}

func (r *portIsolationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The ports that frames received on one port may be forwarded to, on a switch with the portIsolation feature. Destroying the resource gives the port back its default: it forwards to every other port.",
		Attributes: map[string]schema.Attribute{
			"port": schema.Int64Attribute{
				Required: true, Description: "The port the frames are received on, starting at 1.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"forward_to": schema.SetAttribute{
				Required: true, ElementType: types.Int64Type,
				Description: "The ports the frames may be forwarded to. A port never forwards to itself.",
			},
		},
	}
}

func (r *portIsolationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the port number, e.g. 3.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port"), n)...)
}

func (r *portIsolationResource) put(ctx context.Context, port int, forwardTo []int) (*client.Isolation, error) {
	if forwardTo == nil {
		forwardTo = []int{}
	}
	res, err := r.sw.C.PutIsolationWithResponse(ctx, port, client.PutIsolationJSONRequestBody{Port: port, ForwardTo: forwardTo})
	if err != nil {
		return nil, err
	}
	if err := statusError("set the isolation of port "+strconv.Itoa(port), res.StatusCode(), res.Body); err != nil {
		return nil, err
	}
	return res.JSON200, nil
}

func (r *portIsolationResource) write(ctx context.Context, plan portIsolationModel, state *tfsdk.State, diags *diag.Diagnostics) {
	if !requireFeature(r.sw, client.FeaturePortIsolation, "switchkit_port_isolation", diags) {
		return
	}
	got, err := r.put(ctx, int(plan.Port.ValueInt64()), portsOf(ctx, plan.ForwardTo, diags))
	if err != nil {
		diags.AddError("Cannot configure the port isolation", err.Error())
		return
	}
	persist(ctx, r.sw, diags)
	if got != nil {
		plan.ForwardTo = portSet(plan.ForwardTo, got.ForwardTo)
	}
	diags.Append(state.Set(ctx, &plan)...)
}

func (r *portIsolationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan portIsolationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *portIsolationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan portIsolationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *portIsolationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state portIsolationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetIsolationWithResponse(ctx, int(state.Port.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the port isolation", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read the isolation of port "+state.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the port isolation", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	state.ForwardTo = portSet(state.ForwardTo, res.JSON200.ForwardTo)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete gives the port back the default: it forwards to every other port.
func (r *portIsolationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state portIsolationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	port := int(state.Port.ValueInt64())
	var all []int
	for p := 1; p <= r.sw.Caps.PortCount; p++ {
		if p != port {
			all = append(all, p)
		}
	}
	if _, err := r.put(ctx, port, all); err != nil {
		resp.Diagnostics.AddError("Cannot reset the port isolation", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
}
