package provider

import (
	"context"
	"sort"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

var (
	_ resource.Resource                = &vlanResource{}
	_ resource.ResourceWithConfigure   = &vlanResource{}
	_ resource.ResourceWithImportState = &vlanResource{}
)

// NewVlanResource is the switchkit_vlan resource.
func NewVlanResource() resource.Resource { return &vlanResource{} }

type vlanResource struct{ switchResource }

type vlanModel struct {
	VlanID        types.Int64  `tfsdk:"vlan_id"`
	Name          types.String `tfsdk:"name"`
	Ports         types.Set    `tfsdk:"ports"`
	TaggedPorts   types.Set    `tfsdk:"tagged_ports"`
	UntaggedPorts types.Set    `tfsdk:"untagged_ports"`
}

func (r *vlanResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vlan"
}

func (r *vlanResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	ints := types.Int64Type
	resp.Schema = schema.Schema{
		Description: "A VLAN and its member ports. How membership is described depends on the switch, " +
			"see limits.vlanTagging in the switchkit_capabilities data source: " +
			"`membership-only` switches know which ports are members (`ports`), " +
			"`per-vlan` switches also know whether each member tags (`tagged_ports`, `untagged_ports`).",
		Attributes: map[string]schema.Attribute{
			"vlan_id": schema.Int64Attribute{
				Required: true, Description: "VLAN id, 1 to 4094.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true, Description: "VLAN name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ports": schema.SetAttribute{
				Optional: true, ElementType: ints,
				Description: "Member ports, on a switch that does not track tagging per VLAN.",
				Validators:  []validator.Set{setvalidator.ConflictsWith(path.MatchRoot("tagged_ports"), path.MatchRoot("untagged_ports"))},
			},
			"tagged_ports": schema.SetAttribute{
				Optional: true, ElementType: ints,
				Description: "Member ports that send the VLAN tagged, on a switch that tracks tagging per VLAN.",
			},
			"untagged_ports": schema.SetAttribute{
				Optional: true, ElementType: ints,
				Description: "Member ports that send the VLAN untagged, on a switch that tracks tagging per VLAN.",
			},
		},
	}
}

func (r *vlanResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	n, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the VLAN id, e.g. 10.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vlan_id"), n)...)
}

// perVlan tells if the switch tracks tagging per VLAN; a switch that does not
// say is treated as membership-only, the weaker contract.
func perVlan(sw *Switch) bool {
	return sw.Caps.Limits.VlanTagging != nil && *sw.Caps.Limits.VlanTagging == client.PerVlan
}

func portsOf(ctx context.Context, s types.Set, diags *diag.Diagnostics) []int {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	var v []int64
	diags.Append(s.ElementsAs(ctx, &v, false)...)
	out := make([]int, len(v))
	for i, p := range v {
		out[i] = int(p)
	}
	sort.Ints(out)
	return out
}

func portSet(prior types.Set, ports []int) types.Set {
	if len(ports) == 0 && prior.IsNull() {
		return types.SetNull(types.Int64Type)
	}
	vals := make([]int64, len(ports))
	for i, p := range ports {
		vals[i] = int64(p)
	}
	s, _ := types.SetValueFrom(context.Background(), types.Int64Type, vals)
	return s
}

func (r *vlanResource) body(ctx context.Context, m vlanModel, diags *diag.Diagnostics) client.Vlan {
	v := client.Vlan{Id: int(m.VlanID.ValueInt64()), Name: optString(m.Name), Members: []client.VlanMember{}}
	ports, tagged, untagged := portsOf(ctx, m.Ports, diags), portsOf(ctx, m.TaggedPorts, diags), portsOf(ctx, m.UntaggedPorts, diags)

	if perVlan(r.sw) {
		if len(ports) > 0 {
			diags.AddAttributeError(path.Root("ports"), "Use tagged_ports and untagged_ports",
				"This switch tracks tagging per VLAN: say which member ports tag with tagged_ports and untagged_ports.")
		}
		for _, p := range tagged {
			t := client.TaggingTagged
			v.Members = append(v.Members, client.VlanMember{Port: p, Tagging: &t})
		}
		for _, p := range untagged {
			t := client.TaggingUntagged
			v.Members = append(v.Members, client.VlanMember{Port: p, Tagging: &t})
		}
		return v
	}

	if len(tagged) > 0 || len(untagged) > 0 {
		diags.AddError("Tagging is not per VLAN on this switch",
			"This switch only knows which ports are members of a VLAN; use ports. Tagging is set per port with switchkit_port_vlan where the switch supports it.")
	}
	for _, p := range ports {
		v.Members = append(v.Members, client.VlanMember{Port: p})
	}
	return v
}

func (r *vlanResource) state(prior vlanModel, v client.Vlan) vlanModel {
	m := vlanModel{VlanID: types.Int64Value(int64(v.Id)), Name: strValue(v.Name)}
	var all, tagged, untagged []int
	for _, mem := range v.Members {
		all = append(all, mem.Port)
		if mem.Tagging != nil && *mem.Tagging == client.TaggingTagged {
			tagged = append(tagged, mem.Port)
		} else {
			untagged = append(untagged, mem.Port)
		}
	}
	sort.Ints(all)
	sort.Ints(tagged)
	sort.Ints(untagged)
	if perVlan(r.sw) {
		m.Ports = types.SetNull(types.Int64Type)
		m.TaggedPorts = portSet(prior.TaggedPorts, tagged)
		m.UntaggedPorts = portSet(prior.UntaggedPorts, untagged)
	} else {
		m.Ports = portSet(prior.Ports, all)
		m.TaggedPorts = types.SetNull(types.Int64Type)
		m.UntaggedPorts = types.SetNull(types.Int64Type)
	}
	return m
}

func (r *vlanResource) write(ctx context.Context, plan vlanModel, diags *diag.Diagnostics) (vlanModel, bool) {
	body := r.body(ctx, plan, diags)
	if diags.HasError() {
		return plan, false
	}
	res, err := r.sw.C.PutVlanWithResponse(ctx, body.Id, body)
	if err != nil {
		diags.AddError("Cannot write the VLAN", err.Error())
		return plan, false
	}
	if err := statusError("write VLAN "+plan.VlanID.String(), res.StatusCode(), res.Body); err != nil {
		diags.AddError("Cannot write the VLAN", err.Error())
		return plan, false
	}
	persist(ctx, r.sw, diags)
	if res.JSON200 != nil {
		return r.state(plan, *res.JSON200), true
	}
	return plan, true
}

func (r *vlanResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	if m, ok := r.write(ctx, plan, &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *vlanResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	if m, ok := r.write(ctx, plan, &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *vlanResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vlanModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.GetVlanWithResponse(ctx, int(state.VlanID.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the VLAN", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err := statusError("read VLAN "+state.VlanID.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the VLAN", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	next := r.state(state, *res.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *vlanResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vlanModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || r.sw == nil {
		return
	}
	res, err := r.sw.C.DeleteVlanWithResponse(ctx, int(state.VlanID.ValueInt64()))
	if err != nil {
		resp.Diagnostics.AddError("Cannot delete the VLAN", err.Error())
		return
	}
	if notFound(res.StatusCode()) {
		return
	}
	if err := statusError("delete VLAN "+state.VlanID.String(), res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot delete the VLAN", err.Error())
		return
	}
	persist(ctx, r.sw, &resp.Diagnostics)
}
