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
	_ resource.Resource                = &portResource{}
	_ resource.ResourceWithConfigure   = &portResource{}
	_ resource.ResourceWithImportState = &portResource{}
)

// NewPortResource is the switchkit_port resource.
func NewPortResource() resource.Resource { return &portResource{} }

type portResource struct{ switchResource }

type portModel struct {
	Port            types.Int64  `tfsdk:"port"`
	Name            types.String `tfsdk:"name"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	Speed           types.String `tfsdk:"speed"`
	Duplex          types.String `tfsdk:"duplex"`
	AutoNegotiation types.Bool   `tfsdk:"auto_negotiation"`
	FlowControlRx   types.Bool   `tfsdk:"flow_control_rx"`
	FlowControlTx   types.Bool   `tfsdk:"flow_control_tx"`
	Kind            types.String `tfsdk:"kind"`
	LinkUp          types.Bool   `tfsdk:"link_up"`
	LinkSpeed       types.String `tfsdk:"link_speed"`
}

func (r *portResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_port"
}

func (r *portResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := func() []planmodifier.Bool { return []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()} }
	resp.Schema = schema.Schema{
		Description: "The settings of one port. A port always exists: creating the resource only starts managing it, destroying it stops managing it and leaves the port as it is. Settings that are not set are left alone.",
		Attributes: map[string]schema.Attribute{
			"port": schema.Int64Attribute{
				Required:      true,
				Description:   "Port number, starting at 1.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "Port name. The longest name the switch keeps is in the switchkit_capabilities data source (name_max_length).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Port administratively enabled.",
				PlanModifiers: keep(),
			},
			"speed": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "Speed to use, one of 10M, 100M, 200M, 1G, 2.5G, 5G, 10G, 40G; the switch rejects the ones its port cannot do.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"duplex": schema.StringAttribute{
				Optional: true, Computed: true, Description: "full or half.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"auto_negotiation": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Negotiate speed and duplex.",
				PlanModifiers: keep(),
			},
			"flow_control_rx": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Honour received pause frames.",
				PlanModifiers: keep(),
			},
			"flow_control_tx": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Send pause frames.",
				PlanModifiers: keep(),
			},
			"kind":    schema.StringAttribute{Computed: true, Description: "Kind of port (copper, sfp, sfp-plus, ...)."},
			"link_up": schema.BoolAttribute{Computed: true, Description: "The link is up."},
			"link_speed": schema.StringAttribute{
				Computed: true, Description: "Negotiated speed, when the link is up.",
			},
		},
	}
}

func (r *portResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the port number, e.g. 3.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port"), n)...)
}

func portConfig(m portModel) client.PortConfig {
	return client.PortConfig{
		Name:            optString(m.Name),
		Enabled:         optBool(m.Enabled),
		Speed:           optEnum[client.LinkSpeed](m.Speed),
		Duplex:          optEnum[client.Duplex](m.Duplex),
		AutoNegotiation: optBool(m.AutoNegotiation),
		FlowControlRx:   optBool(m.FlowControlRx),
		FlowControlTx:   optBool(m.FlowControlTx),
	}
}

func portState(n int64, p client.Port) portModel {
	m := portModel{
		Port:            types.Int64Value(n),
		Name:            strValue(p.Name),
		Enabled:         boolValue(p.Enabled),
		Speed:           enumValue(p.Speed),
		Duplex:          enumValue(p.Duplex),
		AutoNegotiation: boolValue(p.AutoNegotiation),
		FlowControlRx:   boolValue(p.FlowControlRx),
		FlowControlTx:   boolValue(p.FlowControlTx),
		Kind:            enumValue(p.Kind),
		LinkUp:          types.BoolNull(),
		LinkSpeed:       types.StringNull(),
	}
	if p.Link != nil {
		m.LinkUp = types.BoolValue(p.Link.Up)
		m.LinkSpeed = enumValue(p.Link.Speed)
	}
	return m
}

func (r *portResource) apply(ctx context.Context, plan portModel, resp *resource.CreateResponse, set func(portModel)) {
	cfg := portConfig(plan)
	res, err := r.sw.C.PatchPortWithResponse(ctx, int(plan.Port.ValueInt64()), cfg)
	if err != nil {
		resp.Diagnostics.AddError("Cannot configure the port", err.Error())
		return
	}
	if err := statusError("configure port "+plan.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot configure the port", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
	if res.JSON200 != nil {
		set(portState(plan.Port.ValueInt64(), *res.JSON200))
	}
}

func (r *portResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan portModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.apply(ctx, plan, resp, func(m portModel) { resp.Diagnostics.Append(resp.State.Set(ctx, &m)...) })
}

func (r *portResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state portModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetPortWithResponse(ctx, int(state.Port.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the port", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read port "+state.Port.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the port", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	next := portState(state.Port.ValueInt64(), *res.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *portResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan portModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	cr := &resource.CreateResponse{State: resp.State, Diagnostics: resp.Diagnostics}
	r.apply(ctx, plan, cr, func(m portModel) { cr.Diagnostics.Append(cr.State.Set(ctx, &m)...) })
	resp.State, resp.Diagnostics = cr.State, cr.Diagnostics
}

// Delete only stops managing the port: a port cannot be removed.
func (r *portResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}
