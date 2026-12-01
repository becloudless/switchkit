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
	_ resource.Resource                = &lagResource{}
	_ resource.ResourceWithConfigure   = &lagResource{}
	_ resource.ResourceWithImportState = &lagResource{}
)

// NewLagResource is the switchkit_lag resource.
func NewLagResource() resource.Resource { return &lagResource{} }

type lagResource struct{ switchResource }

type lagModel struct {
	LagID   types.Int64  `tfsdk:"lag_id"`
	Mode    types.String `tfsdk:"mode"`
	Members types.Set    `tfsdk:"members"`
}

func (r *lagResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_lag"
}

func (r *lagResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A link aggregation group, on a switch with the lags feature. Destroying the resource makes its ports plain ports again.",
		Attributes: map[string]schema.Attribute{
			"lag_id": schema.Int64Attribute{
				Required: true, Description: "Group number, starting at 1, at most limits.maxLags of the switchkit_capabilities data source.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"mode": schema.StringAttribute{
				Required: true, Description: "static, lacp-active or lacp-passive. The modes the switch has are refused with the reason when it has not one.",
			},
			"members": schema.SetAttribute{
				Required: true, ElementType: types.Int64Type,
				Description: "The ports of the group, starting at 1. A port is in one group only.",
			},
		},
	}
}

func (r *lagResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the group number, e.g. 1.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("lag_id"), n)...)
}

func (r *lagResource) write(ctx context.Context, plan lagModel, state *tfsdk.State, diags *diag.Diagnostics) {
	if !requireFeature(r.sw, client.FeatureLags, "switchkit_lag", diags) {
		return
	}
	id := int(plan.LagID.ValueInt64())
	res, err := r.sw.C.PutLagWithResponse(ctx, id, client.PutLagJSONRequestBody{
		Id: id, Mode: client.LagMode(plan.Mode.ValueString()), Members: portsOf(ctx, plan.Members, diags),
	})
	if err != nil {
		diags.AddError("Cannot configure the link aggregation group", err.Error())
		return
	}
	if err := statusError("configure link aggregation group "+plan.LagID.String(), res.StatusCode(), res.Body); err != nil {
		diags.AddError("Cannot configure the link aggregation group", err.Error())
		return
	}
	persist(ctx, r.sw, diags)
	if res.JSON200 != nil {
		diags.Append(state.Set(ctx, lagState(*res.JSON200))...)
	}
}

func lagState(l client.Lag) lagModel {
	return lagModel{
		LagID: types.Int64Value(int64(l.Id)), Mode: types.StringValue(string(l.Mode)),
		Members: portSet(types.SetNull(types.Int64Type), l.Members),
	}
}

func (r *lagResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan lagModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *lagResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan lagModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *lagResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state lagModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetLagWithResponse(ctx, int(state.LagID.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the link aggregation group", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read link aggregation group "+state.LagID.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the link aggregation group", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, lagState(*res.JSON200))...)
}

func (r *lagResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state lagModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.DeleteLagWithResponse(ctx, int(state.LagID.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot delete the link aggregation group", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		return
	}
	if err := statusError("delete link aggregation group "+state.LagID.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot delete the link aggregation group", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
}
