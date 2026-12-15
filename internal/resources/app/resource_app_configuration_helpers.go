// helpers.go provides Terraform Framework type conversions for cidaas_app_configuration.
package app

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func stringList(values []string) types.List {
	elems := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elems = append(elems, types.StringValue(v))
	}
	return types.ListValueMust(types.StringType, elems)
}

func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func boolPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func boolValueOrNull(v *bool) types.Bool {
	if v == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*v)
}

func int64Ptr(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	i := v.ValueInt64()
	return &i
}

func int64ValueOrNull(v *int64) types.Int64 {
	if v == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*v)
}

func redirectURIsAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"redirect_uris":             types.ListType{ElemType: types.StringType},
		"allowed_logout_urls":       types.ListType{ElemType: types.StringType},
		"post_logout_redirect_uris": types.ListType{ElemType: types.StringType},
		"allowed_web_origins":       types.ListType{ElemType: types.StringType},
	}
}

func scopesAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"allowed_scopes": types.ListType{ElemType: types.StringType},
		"default_scopes": types.ListType{ElemType: types.StringType},
	}
}

func tokenLifetimesAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"token_lifetime_in_seconds":         types.Int64Type,
		"refresh_token_lifetime_in_seconds": types.Int64Type,
		"id_token_lifetime_in_seconds":      types.Int64Type,
		"code_lifetime_in_seconds":          types.Int64Type,
		"default_max_age":                   types.Int64Type,
	}
}

func ownershipDetailsAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"company_name":    types.StringType,
		"company_address": types.StringType,
		"company_website": types.StringType,
		"description":     types.StringType,
		"contacts":        types.ListType{ElemType: types.StringType},
	}
}

func authenticationSetupAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"verification_options_id":          types.StringType,
		"group_selection_id":               types.StringType,
		"group_verification_request_id":    types.StringType,
		"template_group_id":                types.StringType,
		"allow_guest_login":                types.BoolType,
		"is_remember_me_selected":          types.BoolType,
		"admin_client":                     types.BoolType,
		"is_login_success_page_enabled":    types.BoolType,
		"is_register_success_page_enabled": types.BoolType,
		"auto_login_after_register":        types.BoolType,
		"register_with_login_information":  types.BoolType,
		"enable_password_less_auth":        types.BoolType,
		"allow_user_level_multi_provider":  types.BoolType,
		"social_business_ids":              types.BoolType,
		"login_spi":                        types.ObjectType{AttrTypes: loginSpiAttrTypes()},
		"allow_guest_login_groups":         specAttrType(guestLoginGroupsField),
	}
}

func loginSpiAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"enable_login_spi": types.BoolType,
		"oauth_client_id":  types.StringType,
		"spi_url":          types.StringType,
	}
}

func clientAuthConfigAttrTypes() map[string]attr.Type {
	return specAttrTypes(clientAuthConfigSpec())
}

func signingKeyConfigAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"active_kid": types.StringType,
		"next_kid":   types.StringType,
	}
}

// stringListOrNull returns a null string list when values is nil (API omitted the field);
// an empty non-nil slice becomes an empty list value.
func stringListOrNull(values []string) types.List {
	if values == nil {
		return types.ListNull(types.StringType)
	}
	return stringList(values)
}

func identityProviderAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"provider_id":         types.StringType,
		"is_provider_visible": types.BoolType,
	}
}

func identityProvidersAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"providers": types.ListType{ElemType: types.ObjectType{AttrTypes: identityProviderAttrTypes()}},
		"webfinger": types.StringType,
	}
}

// pkceAttrTypes is the Framework attr type map for the nested pkce object.
func pkceAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"require_pkce":          types.BoolType,
		"code_challenge_method": types.ListType{ElemType: types.StringType},
	}
}

// stringEntriesMap returns the string-valued entries of an appv3 application_meta_data map as a
// known Terraform map (empty when there are none). Non-string entries, such as the rfc7591
// object written by dynamic client registration, are not modeled.
func stringEntriesMap(meta map[string]any) types.Map {
	elems := make(map[string]attr.Value, len(meta))
	for k, v := range meta {
		if s, ok := v.(string); ok {
			elems[k] = types.StringValue(s)
		}
	}
	return types.MapValueMust(types.StringType, elems)
}

// keepEmptyIdentityProviders keeps an explicit `identity_providers = { providers = [] }` in state.
// app-srv returns no identity_providers for such an app, which flattens to null and would
// otherwise raise "inconsistent result after apply" and a permanent diff.
func keepEmptyIdentityProviders(prior types.Object, next *appConfigurationConfig) {
	if prior.IsNull() || prior.IsUnknown() || !next.IdentityProviders.IsNull() {
		return
	}
	providers, ok := prior.Attributes()["providers"].(types.List)
	if !ok || providers.IsUnknown() || len(providers.Elements()) > 0 {
		return
	}
	if webfinger, ok := prior.Attributes()["webfinger"].(types.String); ok && webfinger.ValueString() != "" {
		return
	}
	next.IdentityProviders = prior
}

// boolTrueWhenUnknown plans `true` for an unset Optional+Computed bool whose value would
// otherwise be unknown. Unlike a schema Default it leaves values carried over from state alone.
type boolTrueWhenUnknown struct{}

func (boolTrueWhenUnknown) Description(_ context.Context) string {
	return "Defaults to true when not configured."
}

func (m boolTrueWhenUnknown) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (boolTrueWhenUnknown) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.ConfigValue.IsNull() && req.PlanValue.IsUnknown() {
		resp.PlanValue = types.BoolValue(true)
	}
}

// clientSecretAttrTypes is the Framework attr type map for one client_secrets entry.
func clientSecretAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"secret_id":                types.StringType,
		"client_secret":            types.StringType,
		"client_secret_issued_at":  types.StringType,
		"client_secret_expires_at": types.StringType,
	}
}

// uniqueProviderIDsValidator checks that known provider_id values in identity_providers.providers
// are unique, while allowing unknown entries during plan (e.g. references to providers not yet created).
type uniqueProviderIDsValidator struct{}

func (uniqueProviderIDsValidator) Description(_ context.Context) string {
	return "Each provider_id must appear at most once."
}

func (v uniqueProviderIDsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (uniqueProviderIDsValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	seen := make(map[string]int)
	for i, elem := range req.ConfigValue.Elements() {
		obj, ok := elem.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		pid, ok := obj.Attributes()["provider_id"].(types.String)
		if !ok || pid.IsNull() || pid.IsUnknown() {
			continue
		}
		id := pid.ValueString()
		if prev, dup := seen[id]; dup {
			resp.Diagnostics.AddAttributeError(
				req.Path.AtListIndex(i).AtName("provider_id"),
				"Duplicate provider_id",
				fmt.Sprintf("provider_id %q is already configured at index %d; each provider_id may appear only once.", id, prev),
			)
			continue
		}
		seen[id] = i
	}
}
