package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSource              = &deviceDataSource{}
	_ datasource.DataSourceWithConfigure = &deviceDataSource{}
	_ datasource.DataSource              = &capabilitiesDataSource{}
	_ datasource.DataSourceWithConfigure = &capabilitiesDataSource{}
)

// NewDeviceDataSource is the switchkit_device data source.
func NewDeviceDataSource() datasource.DataSource { return &deviceDataSource{} }

// NewCapabilitiesDataSource is the switchkit_capabilities data source.
func NewCapabilitiesDataSource() datasource.DataSource { return &capabilitiesDataSource{} }

type switchDataSource struct{ sw *Switch }

func (d *switchDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.sw = switchFrom(req.ProviderData, &resp.Diagnostics)
}

type deviceDataSource struct{ switchDataSource }

type deviceModel struct {
	Board           types.String `tfsdk:"board"`
	Vendor          types.String `tfsdk:"vendor"`
	Model           types.String `tfsdk:"model"`
	MacAddress      types.String `tfsdk:"mac_address"`
	SerialNumber    types.String `tfsdk:"serial_number"`
	FirmwareVersion types.String `tfsdk:"firmware_version"`
	HardwareVersion types.String `tfsdk:"hardware_version"`
	UptimeSeconds   types.Int64  `tfsdk:"uptime_seconds"`
}

func (d *deviceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_device"
}

func (d *deviceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	resp.Schema = schema.Schema{
		Description: "Identity of the switch.",
		Attributes: map[string]schema.Attribute{
			"board":            str("Driver that handles the switch."),
			"vendor":           str("Vendor."),
			"model":            str("Model."),
			"mac_address":      str("Management MAC address."),
			"serial_number":    str("Serial number."),
			"firmware_version": str("Firmware version."),
			"hardware_version": str("Hardware revision."),
			"uptime_seconds":   schema.Int64Attribute{Computed: true, Description: "Seconds since boot."},
		},
	}
}

func (d *deviceDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.sw == nil {
		return
	}
	res, err := d.sw.C.GetDeviceWithResponse(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the device", err.Error())
		return
	}
	if err := statusError("read the device", res.StatusCode(), res.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the device", err.Error())
		return
	}
	if res.JSON200 == nil {
		return
	}
	dev := res.JSON200
	m := deviceModel{
		Board:           types.StringValue(dev.Board),
		Vendor:          types.StringValue(dev.Vendor),
		Model:           types.StringValue(dev.Model),
		MacAddress:      strValue(dev.MacAddress),
		SerialNumber:    strValue(dev.SerialNumber),
		FirmwareVersion: strValue(dev.FirmwareVersion),
		HardwareVersion: strValue(dev.HardwareVersion),
		UptimeSeconds:   int64Value(dev.UptimeSeconds),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

type capabilitiesDataSource struct{ switchDataSource }

type capabilitiesModel struct {
	Board         types.String `tfsdk:"board"`
	PortCount     types.Int64  `tfsdk:"port_count"`
	Persistence   types.String `tfsdk:"persistence"`
	Features      types.Set    `tfsdk:"features"`
	VlanTagging   types.String `tfsdk:"vlan_tagging"`
	VlanModes     types.Set    `tfsdk:"vlan_modes"`
	NameMaxLength types.Int64  `tfsdk:"name_max_length"`
	MaxVlans      types.Int64  `tfsdk:"max_vlans"`
}

func (d *capabilitiesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_capabilities"
}

func (d *capabilitiesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "What the switch can do. Resources that need a feature the switch lacks fail with an error that says so.",
		Attributes: map[string]schema.Attribute{
			"board":        schema.StringAttribute{Computed: true, Description: "Driver that handles the switch."},
			"port_count":   schema.Int64Attribute{Computed: true, Description: "Number of ports."},
			"persistence":  schema.StringAttribute{Computed: true, Description: "immediate: a change is kept at once. explicit-save: the provider saves after each change."},
			"features":     schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: "Features of the switch."},
			"vlan_tagging": schema.StringAttribute{Computed: true, Description: "membership-only or per-vlan, see switchkit_vlan."},
			"vlan_modes": schema.SetAttribute{
				Computed: true, ElementType: types.StringType, Description: "Port VLAN modes the switch has.",
			},
			"name_max_length": schema.Int64Attribute{Computed: true, Description: "Longest port or VLAN name, in bytes."},
			"max_vlans":       schema.Int64Attribute{Computed: true, Description: "Most VLANs the switch holds."},
		},
	}
}

func (d *capabilitiesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.sw == nil {
		return
	}
	c := d.sw.Caps
	features := make([]string, len(c.Features))
	for i, f := range c.Features {
		features[i] = string(f)
	}
	m := capabilitiesModel{
		Board:         types.StringValue(c.Board),
		PortCount:     types.Int64Value(int64(c.PortCount)),
		Persistence:   types.StringValue(string(c.Persistence)),
		VlanTagging:   enumValue(c.Limits.VlanTagging),
		VlanModes:     types.SetNull(types.StringType),
		NameMaxLength: intValue(c.Limits.NameMaxLength),
		MaxVlans:      intValue(c.Limits.MaxVlans),
	}
	var diags = &resp.Diagnostics
	set, dd := types.SetValueFrom(ctx, types.StringType, features)
	diags.Append(dd...)
	m.Features = set
	if c.Limits.VlanModes != nil {
		modes := make([]string, len(*c.Limits.VlanModes))
		for i, v := range *c.Limits.VlanModes {
			modes[i] = string(v)
		}
		set, dd := types.SetValueFrom(ctx, types.StringType, modes)
		diags.Append(dd...)
		m.VlanModes = set
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
