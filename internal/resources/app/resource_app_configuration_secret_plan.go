package app

import (
	"context"

	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var authMethodPath = path.Root("client_auth_config").AtName("token_endpoint_auth_method")

// secretMayChange reports whether an update can change the app's client secrets: the auth method
// changes, or the app has no secret yet while the planned method needs one (the provider then lets
// app-srv generate it, #5744). Otherwise the secrets keep their state value.
func secretMayChange(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, state tfsdk.State, hasSecret bool) bool {
	var configured, planned, current types.String
	if diags := state.GetAttribute(ctx, authMethodPath, &current); diags.HasError() {
		return true
	}
	if diags := config.GetAttribute(ctx, authMethodPath, &configured); diags.HasError() || configured.IsUnknown() {
		return true
	}
	if configured.IsNull() {
		// Unconfigured: the method is Computed and keeps its state value (UseStateForUnknown), but
		// that modifier may not have run yet, so the plan can still say unknown here.
		planned = current
	} else if diags := plan.GetAttribute(ctx, authMethodPath, &planned); diags.HasError() {
		return true
	}
	if planned.IsUnknown() || !planned.Equal(current) {
		return true
	}
	return !hasSecret && client.RequiresClientSecret(planned.ValueString())
}

// clientSecretPlanModifier is UseStateForUnknown for client_secret, except when secretMayChange.
type clientSecretPlanModifier struct{}

func (clientSecretPlanModifier) Description(context.Context) string {
	return "Keeps the client secret from state unless the token endpoint auth method changes."
}

func (m clientSecretPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (clientSecretPlanModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	// Own secret on an existing app: app-srv applies client_secrets only on create (write-once,
	// auth#3809) and PUT ignores it, so the configured value must match the current secret. This also
	// applies when the app has no secret (state null, e.g. a public client being switched): the update
	// can't set the configured value, and a generated one would make the apply result inconsistent.
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && !req.StateValue.IsUnknown() {
		if req.StateValue.IsNull() {
			resp.Diagnostics.AddAttributeError(req.Path, "client_secret can't be set on an existing app",
				"cidaas only accepts your own client_secret when the app is created, and this app has no client secret "+
					"yet. Remove client_secret: when token_endpoint_auth_method needs a secret, cidaas generates one on "+
					"apply. To use your own secret, create the app with it.")
			return
		}
		if !req.ConfigValue.Equal(req.StateValue) {
			resp.Diagnostics.AddAttributeError(req.Path, "client_secret can't be changed on an existing app",
				"cidaas only accepts your own client_secret when the app is created; an update can't set or change it. "+
					"Set client_secret to the app's current secret, or remove it to keep the current secret. To change "+
					"the secret, rotate it in the Admin UI or via the app-srv secrets API (the next refresh picks it up).")
		}
		return
	}
	if !req.PlanValue.IsUnknown() || req.StateValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	if secretMayChange(ctx, req.Config, req.Plan, req.State, !req.StateValue.IsNull() && req.StateValue.ValueString() != "") {
		return
	}
	resp.PlanValue = req.StateValue
}

// clientSecretsPlanModifier is UseStateForUnknown for client_secrets, except when secretMayChange.
type clientSecretsPlanModifier struct{}

func (clientSecretsPlanModifier) Description(context.Context) string {
	return "Keeps the client secrets from state unless the token endpoint auth method changes."
}

func (m clientSecretsPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (clientSecretsPlanModifier) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.State.Raw.IsNull() || !req.PlanValue.IsUnknown() || req.StateValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	if secretMayChange(ctx, req.Config, req.Plan, req.State, len(req.StateValue.Elements()) > 0) {
		return
	}
	resp.PlanValue = req.StateValue
}

// validateClientSecretConfig rejects an own client_secret on auth methods that authenticate
// without one (app-srv returns APP10015 for a public client with a secret), at plan time.
func validateClientSecretConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var secret, method types.String
	if diags := req.Config.GetAttribute(ctx, path.Root("client_secret"), &secret); diags.HasError() || secret.IsNull() || secret.IsUnknown() {
		return
	}
	if diags := req.Config.GetAttribute(ctx, authMethodPath, &method); diags.HasError() || method.IsUnknown() {
		return
	}
	if client.RequiresClientSecret(method.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("client_secret"), "client_secret not allowed",
		"client_secret can only be set when client_auth_config.token_endpoint_auth_method is client_secret_basic, "+
			"client_secret_post or client_secret_jwt (or omitted); "+method.ValueString()+" doesn't use a client secret.")
}
