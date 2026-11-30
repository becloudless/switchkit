package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/becloudless/switchkit/client"
)

// statusError turns the answer of the common API into an error, with what the
// driver said when it said something (client.Problem). A nil error means 2xx.
func statusError(action string, status int, body []byte) error {
	if status >= 200 && status < 300 {
		return nil
	}
	var p client.Problem
	if json.Unmarshal(body, &p) == nil && p.Code != "" {
		field := ""
		if p.Field != nil && *p.Field != "" {
			field = " (" + *p.Field + ")"
		}
		switch p.Code {
		case client.ProblemCodeUnsupportedFeature:
			return fmt.Errorf("cannot %s: this switch does not support it: %s", action, p.Message)
		case client.ProblemCodeUnsupportedValue:
			return fmt.Errorf("cannot %s: this switch does not accept that value%s: %s", action, field, p.Message)
		default:
			return fmt.Errorf("cannot %s: %s%s: %s", action, p.Code, field, p.Message)
		}
	}
	return fmt.Errorf("cannot %s: status %d: %s", action, status, strings.TrimSpace(string(body)))
}

func notFound(status int) bool { return status == http.StatusNotFound }

// switchFrom gets the Switch the provider configured.
func switchFrom(data any, diags *diag.Diagnostics) *Switch {
	if data == nil {
		return nil // the provider is not configured yet
	}
	sw, ok := data.(*Switch)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("got %T, want *provider.Switch", data))
		return nil
	}
	return sw
}

// requireFeature adds an error when the switch does not list the feature, so a
// plan fails before anything is written.
func requireFeature(sw *Switch, f client.Feature, what string, diags *diag.Diagnostics) bool {
	if sw.Has(f) {
		return true
	}
	diags.AddError("Not supported by this switch", fmt.Sprintf("%s needs the %q feature, which this switch does not have (it has: %v).", what, f, sw.Caps.Features))
	return false
}

// persist saves the configuration when the switch needs it.
func persist(ctx context.Context, sw *Switch, diags *diag.Diagnostics) {
	if err := sw.Save(ctx); err != nil {
		diags.AddError("The change is applied but not saved", err.Error())
	}
}

// The helpers below turn plan values into optional API values and back. Null
// and unknown plan values are "not set": the PATCH leaves that setting alone.

func optString(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	s := v.ValueString()
	return &s
}

func optBool(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func optInt(v types.Int64) *int {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	i := int(v.ValueInt64())
	return &i
}

func optEnum[T ~string](v types.String) *T {
	s := optString(v)
	if s == nil {
		return nil
	}
	e := T(*s)
	return &e
}

func strValue(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func enumValue[T ~string](p *T) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(string(*p))
}

func boolValue(p *bool) types.Bool {
	if p == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*p)
}

func intValue(p *int) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*p))
}

func int64Value(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

func float32Value(p *float32) types.Float64 {
	if p == nil {
		return types.Float64Null()
	}
	return types.Float64Value(float64(*p))
}

// configureResource is the Configure of every resource.
type switchResource struct{ sw *Switch }

func (r *switchResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.sw = switchFrom(req.ProviderData, &resp.Diagnostics)
}
