package app

import (
	"context"
	"maps"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// settingsReadKey marks, in private state, that the state was written by a provider version that
// reads the settings added in #2610 (client_display_name, application_meta_data, oidc_client_metadata,
// jwks, contacts, ...). Released 4.1.2 and earlier don't have these attributes in state.
const settingsReadKey = "app_settings_read"

var settingsReadValue = []byte(`true`)

type privateData interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func markSettingsRead(ctx context.Context, p privateSetter) diag.Diagnostics {
	return p.SetKey(ctx, settingsReadKey, settingsReadValue)
}

// useSettingsState works like UseStateForUnknown for the #2610 settings, with one difference: a
// null state value written by an older provider version (no settingsReadKey yet) is not copied.
// That null only means "not read yet", e.g. on `terraform apply -refresh=false` right after the
// upgrade. The value stays unknown, so the update keeps what is stored on the app
// (client.AppConfigurationModel.KeepStored) and the result is not "inconsistent after apply".
type useSettingsState struct{}

func (useSettingsState) Description(context.Context) string {
	return "Keeps the value on the app when the attribute is not configured."
}

func (m useSettingsState) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

// useState reports whether the planned value should be the state value.
func (useSettingsState) useState(ctx context.Context, state tfsdk.State, private privateData, planUnknown, configUnknown, stateNull bool) bool {
	if state.Raw.IsNull() || !planUnknown || configUnknown {
		return false
	}
	if !stateNull {
		return true
	}
	if private == nil {
		return false
	}
	v, _ := private.GetKey(ctx, settingsReadKey)
	return len(v) > 0
}

func (m useSettingsState) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifyInt64(ctx context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

func (m useSettingsState) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}

// planSkipFill are attributes that may be unknown on purpose in an update plan (a new client secret
// may be generated); they are never filled from the app.
var planSkipFill = map[string]bool{"client_secret": true, "client_secrets": true}

// planHasUnknown reports whether an attribute of the update plan is still unknown. That happens
// for values that aren't in state yet (state from an older provider version, -refresh=false).
func planHasUnknown(plan *appConfigurationConfig) bool {
	found := false
	forEachPlanAttr(plan, func(_ string, v attr.Value) attr.Value {
		if containsUnknown(v) {
			found = true
		}
		return v
	})
	return found
}

// fillUnknownFromApp replaces values that are still unknown in the plan with the values on the app,
// so the update leaves them unchanged and the result matches the plan.
func fillUnknownFromApp(plan *appConfigurationConfig, app appConfigurationConfig) {
	// Look up the app's values by tfsdk name.
	appValues := map[string]attr.Value{}
	av := reflect.ValueOf(app)
	for i := 0; i < av.NumField(); i++ {
		name := av.Type().Field(i).Tag.Get("tfsdk")
		if name == "" {
			continue // unexported helper fields
		}
		if a, ok := av.Field(i).Interface().(attr.Value); ok {
			appValues[name] = a
		}
	}
	forEachPlanAttr(plan, func(name string, v attr.Value) attr.Value {
		if a, ok := appValues[name]; ok {
			return fillValue(v, a)
		}
		return v
	})
}

func forEachPlanAttr(plan *appConfigurationConfig, fn func(name string, v attr.Value) attr.Value) {
	pv := reflect.ValueOf(plan).Elem()
	for i := 0; i < pv.NumField(); i++ {
		name := pv.Type().Field(i).Tag.Get("tfsdk")
		if name == "" || planSkipFill[name] {
			continue
		}
		v, ok := pv.Field(i).Interface().(attr.Value)
		if !ok {
			continue
		}
		pv.Field(i).Set(reflect.ValueOf(fn(name, v)))
	}
}

func containsUnknown(v attr.Value) bool {
	if v == nil {
		return false
	}
	if v.IsUnknown() {
		return true
	}
	if o, ok := v.(types.Object); ok && !o.IsNull() {
		for _, a := range o.Attributes() {
			if containsUnknown(a) {
				return true
			}
		}
	}
	return false
}

func fillValue(p, a attr.Value) attr.Value {
	if p == nil || a == nil {
		return p
	}
	if p.IsUnknown() {
		return a
	}
	po, ok1 := p.(types.Object)
	ao, ok2 := a.(types.Object)
	if !ok1 || !ok2 || po.IsNull() {
		return p
	}
	attrs := maps.Clone(po.Attributes())
	for k, v := range attrs {
		var fromApp attr.Value
		if !ao.IsNull() {
			fromApp = ao.Attributes()[k]
		}
		if fromApp == nil && v.IsUnknown() {
			// Not on the app: use a null value of the same type.
			fromApp = nullOf(po.AttributeTypes(context.Background())[k])
		}
		attrs[k] = fillValue(v, fromApp)
	}
	obj, d := types.ObjectValue(po.AttributeTypes(context.Background()), attrs)
	if d.HasError() {
		return p
	}
	return obj
}

func nullOf(t attr.Type) attr.Value {
	v, err := t.ValueFromTerraform(context.Background(), tftypes.NewValue(t.TerraformType(context.Background()), nil))
	if err != nil {
		return nil
	}
	return v
}
