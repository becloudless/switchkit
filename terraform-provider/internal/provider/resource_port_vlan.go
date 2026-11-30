package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

var (
	_ resource.Resource                = &portVlanResource{}
	_ resource.ResourceWithConfigure   = &portVlanResource{}
	_ resource.ResourceWithImportState = &portVlanResource{}
)

// NewPortVlanResource is the switchkit_port_vlan resource.
func NewPortVlanResource() resource.Resource { return &portVlanResource{} }

type portVlanResource struct{ switchResource }

type portVlanModel struct {
	Port            types.Int64  `tfsdk:"port"`
	Mode            types.String `tfsdk:"mode"`
	Pvid            types.Int64  `tfsdk:"pvid"`
	AcceptFrameType types.String `tfsdk:"accept_frame_type"`
	ForcePvid       types.Bool   `tfsdk:"force_pvid"`
}

func (r *portVlanResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_port_vlan"
}

func (r *portVlanResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The VLAN behaviour of one port. Destroying the resource stops managing the port and leaves it as it is. Settings that are not set are left alone.",
		Attributes: map[string]schema.Attribute{
			"port": schema.Int64Attribute{
				Required: true, Description: "Port number, starting at 1.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"mode": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "VLAN mode of the port. The modes the switch has are in limits.vlanModes of the switchkit_capabilities data source (disabled, optional, enabled, strict).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"pvid": schema.Int64Attribute{
				Optional: true, Computed: true, Description: "VLAN id given to untagged frames received on the port.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"accept_frame_type": schema.StringAttribute{
				Optional: true, Computed: true, Description: "all, tagged or untagged.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"force_pvid": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Give the pvid to tagged frames too.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *portVlanResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the port number, e.g. 3.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port"), n)...)
}

func portVlanState(n int64, p client.PortVlan) portVlanModel {
	return portVlanModel{
		Port:            types.Int64Value(n),
		Mode:            enumValue(p.Mode),
		Pvid:            intValue(p.Pvid),
		AcceptFrameType: enumValue(p.AcceptFrameType),
		ForcePvid:       boolValue(p.ForcePvid),
	}
}

func (r *portVlanResource) write(ctx context.Context, plan portVlanModel, resp *resource.CreateResponse) {
	if !requireFeature(r.sw, client.FeaturePortVlans, "switchkit_port_vlan", &resp.Diagnostics) {
		return
	}
	cfg := client.PatchPortVlanJSONRequestBody{
		Mode:            optEnum[client.VlanMode](plan.Mode),
		Pvid:            optInt(plan.Pvid),
		AcceptFrameType: optEnum[client.AcceptFrameType](plan.AcceptFrameType),
		ForcePvid:       optBool(plan.ForcePvid),
	}
	res, err := r.sw.C.PatchPortVlanWithResponse(ctx, int(plan.Port.ValueInt64()), cfg)
	if err != nil {
		resp.Diagnostics.AddError("Cannot configure the port VLAN settings", err.Error())
		return
	}
	if err := statusError("configure the VLAN settings of port "+plan.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot configure the port VLAN settings", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
	if res.JSON200 != nil {
		m := portVlanState(plan.Port.ValueInt64(), *res.JSON200)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *portVlanResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan portVlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, resp)
}

func (r *portVlanResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan portVlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	cr := &resource.CreateResponse{State: resp.State, Diagnostics: resp.Diagnostics}
	r.write(ctx, plan, cr)
	resp.State, resp.Diagnostics = cr.State, cr.Diagnostics
}

func (r *portVlanResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state portVlanModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetPortVlanWithResponse(ctx, int(state.Port.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the port VLAN settings", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read the VLAN settings of port "+state.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the port VLAN settings", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	next := portVlanState(state.Port.ValueInt64(), *res.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

// Delete only stops managing the port: a port always has VLAN settings.
func (r *portVlanResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}
