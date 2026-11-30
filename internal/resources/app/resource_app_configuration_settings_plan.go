package app

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

// settingsReadKey marks, in private state, that the state was written by a provider version that
// reads the settings added in #2610 (oidc_client_metadata, jwks, contacts, ...).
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

func (m useSettingsState) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if m.useState(ctx, req.State, req.Private, req.PlanValue.IsUnknown(), req.ConfigValue.IsUnknown(), req.StateValue.IsNull()) {
		resp.PlanValue = req.StateValue
	}
}
