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
	_ resource.Resource                = &poeResource{}
	_ resource.ResourceWithConfigure   = &poeResource{}
	_ resource.ResourceWithImportState = &poeResource{}
)

// NewPoeResource is the switchkit_poe resource.
func NewPoeResource() resource.Resource { return &poeResource{} }

type poeResource struct{ switchResource }

type poeModel struct {
	Port         types.Int64   `tfsdk:"port"`
	Mode         types.String  `tfsdk:"mode"`
	VoltageLevel types.String  `tfsdk:"voltage_level"`
	LldpEnabled  types.Bool    `tfsdk:"lldp_enabled"`
	Status       types.String  `tfsdk:"status"`
	PowerW       types.Float64 `tfsdk:"power_w"`
}

func (r *poeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_poe"
}

func (r *poeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The PoE settings of one port, on a switch with the poe feature. Destroying the resource stops managing the port and leaves it as it is. Settings that are not set are left alone.",
		Attributes: map[string]schema.Attribute{
			"port": schema.Int64Attribute{
				Required: true, Description: "Port number, starting at 1.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"mode": schema.StringAttribute{
				Optional: true, Computed: true, Description: "off, on or auto.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"voltage_level": schema.StringAttribute{
				Optional: true, Computed: true, Description: "auto, low or high, on a switch that lets the voltage be chosen.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"lldp_enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Negotiate the power with LLDP-MED.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"status":  schema.StringAttribute{Computed: true, Description: "What the port does now (powered-on, disabled, overload, ...)."},
			"power_w": schema.Float64Attribute{Computed: true, Description: "Power delivered now, in watts."},
		},
	}
}

func (r *poeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the port number, e.g. 3.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port"), n)...)
}

func poeState(n int64, p client.Poe) poeModel {
	return poeModel{
		Port:         types.Int64Value(n),
		Mode:         enumValue(p.Mode),
		VoltageLevel: enumValue(p.VoltageLevel),
		LldpEnabled:  boolValue(p.LldpEnabled),
		Status:       enumValue(p.Status),
		PowerW:       float32Value(p.PowerW),
	}
}

func (r *poeResource) write(ctx context.Context, plan poeModel, resp *resource.CreateResponse) {
	if !requireFeature(r.sw, client.FeaturePoe, "switchkit_poe", &resp.Diagnostics) {
		return
	}
	cfg := client.PatchPoeJSONRequestBody{
		Mode:         optEnum[client.PoeMode](plan.Mode),
		VoltageLevel: optEnum[client.PoeConfigVoltageLevel](plan.VoltageLevel),
		LldpEnabled:  optBool(plan.LldpEnabled),
	}
	res, err := r.sw.C.PatchPoeWithResponse(ctx, int(plan.Port.ValueInt64()), cfg)
	if err != nil {
		resp.Diagnostics.AddError("Cannot configure PoE", err.Error())
		return
	}
	if err := statusError("configure PoE on port "+plan.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot configure PoE", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
	if res.JSON200 != nil {
		m := poeState(plan.Port.ValueInt64(), *res.JSON200)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *poeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan poeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, resp)
}

func (r *poeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan poeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	cr := &resource.CreateResponse{State: resp.State, Diagnostics: resp.Diagnostics}
	r.write(ctx, plan, cr)
	resp.State, resp.Diagnostics = cr.State, cr.Diagnostics
}

func (r *poeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state poeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetPoeWithResponse(ctx, int(state.Port.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read PoE", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read PoE of port "+state.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read PoE", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	next := poeState(state.Port.ValueInt64(), *res.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

// Delete only stops managing the port: a port always has PoE settings.
func (r *poeResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}
