package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

var (
	_ resource.Resource                = &managementResource{}
	_ resource.ResourceWithConfigure   = &managementResource{}
	_ resource.ResourceWithImportState = &managementResource{}
)

// NewManagementResource is the switchkit_management resource.
func NewManagementResource() resource.Resource { return &managementResource{} }

type managementResource struct{ switchResource }

type managementModel struct {
	ID                    types.String `tfsdk:"id"`
	Identity              types.String `tfsdk:"identity"`
	Acquisition           types.String `tfsdk:"acquisition"`
	Address               types.String `tfsdk:"address"`
	Netmask               types.String `tfsdk:"netmask"`
	Gateway               types.String `tfsdk:"gateway"`
	AllowFromVlan         types.Int64  `tfsdk:"allow_from_vlan"`
	AllowFromAddress      types.String `tfsdk:"allow_from_address"`
	AllowFromPrefixLength types.Int64  `tfsdk:"allow_from_prefix_length"`
}

func (r *managementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_management"
}

func optionalString(desc string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, Description: desc,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func optionalInt(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional: true, Computed: true, Description: desc,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
	}
}

func (r *managementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The management settings of the switch: its name and how it gets its IPv4 address. There is one per switch; destroying the resource stops managing the settings and leaves them as they are. Settings that are not set are left alone, and a setting the switch does not have is refused. DANGEROUS: changing the address or the acquisition makes the switch leave the address the provider is connected to.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, Description: "Always `management`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"identity":                 optionalString("The device name."),
			"acquisition":              optionalString("static, dhcp or dhcp-with-fallback."),
			"address":                  optionalString("The static IPv4 address."),
			"netmask":                  optionalString("The IPv4 netmask, on a switch that has one."),
			"gateway":                  optionalString("The IPv4 gateway, on a switch that has one."),
			"allow_from_vlan":          optionalInt("Only accept management from this VLAN, 0 for any, on a switch that can restrict it."),
			"allow_from_address":       optionalString("Only accept management from this network address, on a switch that can restrict it."),
			"allow_from_prefix_length": optionalInt("The prefix length of allow_from_address."),
		},
	}
}

func (r *managementResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "management")...)
}

func managementState(m client.Management) managementModel {
	out := managementModel{
		ID: types.StringValue("management"), Identity: strValue(m.Identity), Acquisition: enumValue(m.Acquisition),
		Address: strValue(m.Address), Netmask: strValue(m.Netmask), Gateway: strValue(m.Gateway),
		AllowFromVlan: types.Int64Null(), AllowFromAddress: types.StringNull(), AllowFromPrefixLength: types.Int64Null(),
	}
	if a := m.AllowFrom; a != nil {
		out.AllowFromVlan, out.AllowFromAddress, out.AllowFromPrefixLength = intValue(a.Vlan), strValue(a.Address), intValue(a.PrefixLength)
	}
	return out
}

func (r *managementResource) write(ctx context.Context, plan managementModel, state *tfsdk.State, diags *diag.Diagnostics) {
	body := client.PutManagementJSONRequestBody{
		Identity:    optString(plan.Identity),
		Acquisition: optEnum[client.ManagementAcquisition](plan.Acquisition),
		Address:     optString(plan.Address),
		Netmask:     optString(plan.Netmask),
		Gateway:     optString(plan.Gateway),
	}
	if vlan, addr, prefix := optInt(plan.AllowFromVlan), optString(plan.AllowFromAddress), optInt(plan.AllowFromPrefixLength); vlan != nil || addr != nil || prefix != nil {
		body.AllowFrom = &struct {
			Address      *string `json:"address,omitempty"`
			Ports        *[]int  `json:"ports,omitempty"`
			PrefixLength *int    `json:"prefixLength,omitempty"`
			Vlan         *int    `json:"vlan,omitempty"`
		}{Address: addr, PrefixLength: prefix, Vlan: vlan}
	}
	res, err := r.sw.C.PutManagementWithResponse(ctx, body)
	if err != nil {
		diags.AddError("Cannot configure the management settings", err.Error())
		return
	}
	if err := statusError("configure the management settings", res.StatusCode(), res.Body); err != nil {
		diags.AddError("Cannot configure the management settings", err.Error())
		return
	}
	persist(ctx, r.sw, diags)
	if res.JSON200 != nil {
		diags.Append(state.Set(ctx, managementState(*res.JSON200))...)
	}
}

func (r *managementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan managementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *managementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan managementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	r.write(ctx, plan, &resp.State, &resp.Diagnostics)
}

func (r *managementResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	if r.sw == nil {
		return
	}
	res, err := r.sw.C.GetManagementWithResponse(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the management settings", err.Error())
		return
	}
	if err := statusError("read the management settings", res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the management settings", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, managementState(*res.JSON200))...)
}

// Delete only stops managing the settings: a switch always has them.
func (r *managementResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}
