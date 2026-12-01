// Package provider is the switchkit Terraform provider.
//
// It talks to a switch only through the switchkit common API (package
// client). Which board the switch is, and every difference between boards, is
// the business of the board drivers behind driver.Dial; the provider asks the
// switch what it can do (GET /capabilities) and reports the 501 / 422 answers
// of the driver as they are.
//
// DO NOT add board names, board ids, vendor checks or imports of
// github.com/becloudless/switchkit/boards/... here. guard_test.go enforces it.
package provider

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
	_ "github.com/becloudless/switchkit/driver/all" // registers every board driver
)

// Dialer opens the common API of the switch described by cfg.
type Dialer func(ctx context.Context, cfg driver.Config) (*client.ClientWithResponses, error)

// Switch is what resources get from the provider: the client of one switch and
// what the switch said it can do.
type Switch struct {
	C    *client.ClientWithResponses
	Caps client.Capabilities

	saveMu sync.Mutex
}

// Save persists the running configuration on a switch that needs an explicit
// save, and does nothing on the others.
func (s *Switch) Save(ctx context.Context) error {
	if s.Caps.Persistence != client.ExplicitSave {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	r, err := s.C.SaveConfigWithResponse(ctx)
	if err != nil {
		return err
	}
	return statusError("save the configuration", r.StatusCode(), r.Body)
}

// Has tells if the switch lists the feature.
func (s *Switch) Has(f client.Feature) bool {
	for _, x := range s.Caps.Features {
		if x == f {
			return true
		}
	}
	return false
}

type switchkitProvider struct {
	version string
	dial    Dialer
}

// New returns the provider; version is set by the build.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &switchkitProvider{version: version, dial: driver.Dial}
	}
}

// NewWithDialer is New with another way to reach the switch, for tests.
func NewWithDialer(version string, dial Dialer) func() provider.Provider {
	return func() provider.Provider {
		return &switchkitProvider{version: version, dial: dial}
	}
}

type providerModel struct {
	Address  types.String `tfsdk:"address"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	Board    types.String `tfsdk:"board"`
}

func (p *switchkitProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "switchkit"
	resp.Version = p.version
}

func (p *switchkitProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a network switch through the switchkit common API. The same resources work on every switch the installed drivers know; what a switch cannot do is reported as an error by the resource that needs it.",
		Attributes: map[string]schema.Attribute{
			"address": schema.StringAttribute{
				Optional:    true,
				Description: "Base URL of the switch web interface, e.g. http://192.168.88.1. Defaults to the SWITCHKIT_ADDRESS environment variable.",
			},
			"username": schema.StringAttribute{
				Optional:    true,
				Description: "User name. Defaults to the SWITCHKIT_USERNAME environment variable.",
			},
			"password": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "Password. Defaults to the SWITCHKIT_PASSWORD environment variable.",
			},
			"board": schema.StringAttribute{
				Optional:    true,
				Description: "Driver to use. Normally left empty: the switch is detected. Defaults to the SWITCHKIT_BOARD environment variable.",
			},
		},
	}
}

func fromEnv(v types.String, env string) string {
	if !v.IsNull() && !v.IsUnknown() {
		return v.ValueString()
	}
	return os.Getenv(env)
}

func (p *switchkitProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, v := range map[string]types.String{"address": cfg.Address, "username": cfg.Username, "password": cfg.Password, "board": cfg.Board} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown "+name, "The value must be known when the provider is configured.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	dc := driver.Config{
		Address:  fromEnv(cfg.Address, "SWITCHKIT_ADDRESS"),
		Username: fromEnv(cfg.Username, "SWITCHKIT_USERNAME"),
		Password: fromEnv(cfg.Password, "SWITCHKIT_PASSWORD"),
		Board:    fromEnv(cfg.Board, "SWITCHKIT_BOARD"),
	}
	if dc.Address == "" {
		resp.Diagnostics.AddAttributeError(path.Root("address"), "Missing address", "Set address or SWITCHKIT_ADDRESS.")
		return
	}

	c, err := p.dial(ctx, dc)
	if err != nil {
		resp.Diagnostics.AddError("Cannot reach the switch", err.Error())
		return
	}
	r, err := c.GetCapabilitiesWithResponse(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the capabilities of the switch", err.Error())
		return
	}
	if err := statusError("read the capabilities", r.StatusCode(), r.Body); err != nil {
		resp.Diagnostics.AddError("Cannot read the capabilities of the switch", err.Error())
		return
	}
	if r.JSON200 == nil {
		resp.Diagnostics.AddError("Cannot read the capabilities of the switch", fmt.Sprintf("unexpected answer: %s", r.Body))
		return
	}

	sw := &Switch{C: c, Caps: *r.JSON200}
	resp.ResourceData = sw
	resp.DataSourceData = sw
}

func (p *switchkitProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewPortResource,
		NewPortVlanResource,
		NewVlanResource,
		NewPoeResource,
		NewPortIsolationResource,
		NewManagementResource,
		NewLagResource,
	}
}

func (p *switchkitProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewDeviceDataSource,
		NewCapabilitiesDataSource,
	}
}
