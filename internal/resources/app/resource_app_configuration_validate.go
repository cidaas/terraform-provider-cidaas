package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Plan-time mirror of the app-srv (app-model appv3) validation, so a config app-srv would reject
// with 400 APP10015 fails at plan instead of apply. Only rules that app-srv enforces are checked
// here; the provider must never be stricter than the API.
//
// Two kinds of checks:
//   - value checks (validateAppRules, from ValidateConfig): run whenever an attribute is set and
//     known, e.g. SINGLE_PAGE grant_types must contain authorization_code.
//   - presence checks (requiredOnCreate, from ModifyPlan on create only): an attribute app-srv
//     requires must be in the configuration. On update an omitted attribute keeps the value
//     stored on the app (Optional+Computed), so it is not missing there.

const (
	grantAuthorizationCode = "authorization_code"
	grantClientCredentials = "client_credentials"
	grantDeviceCode        = "urn:ietf:params:oauth:grant-type:device_code"
	grantImplicit          = "implicit"
	responseCode           = "code"
	responseToken          = "token"
	authMethodNone         = "none"
)

// redirectRequiredClientTypes need at least one redirect_uris.redirect_uris entry
// (app-model RedirectURIsConfig.Validate and the rule registry).
var redirectRequiredClientTypes = []string{
	"SINGLE_PAGE", "REGULAR_WEB", "THIRD_PARTY", "DESKTOP", "ANDROID", "IOS", "WINDOWS_MOBILE",
}

// clientAuthRequiredClientTypes need client_auth_config (rule registry
// oauth.client_type.*.required.client_auth_config). app-srv only runs the registry for these
// interactive types.
var clientAuthRequiredClientTypes = []string{
	"SINGLE_PAGE", "REGULAR_WEB", "THIRD_PARTY", "DESKTOP", "ANDROID", "IOS", "WINDOWS_MOBILE", "HYBRID_APP", "MOBILE",
}

// appRuleInput holds the configuration values the rules look at. A nil slice / empty string
// means "not set or unknown"; set is true only when the value is known and configured.
type appRuleInput struct {
	clientType string

	grantTypes, responseTypes       []string
	grantTypesSet, responseTypesSet bool

	redirectURIsBlockSet bool
	redirectURIs         []string
	redirectURIsSet      bool

	allowedScopes, defaultScopes       []string
	allowedScopesSet, defaultScopesSet bool

	authMethod    string
	authMethodSet bool

	requirePKCE    bool
	requirePKCESet bool
}

// knownStrings returns the elements of a known, non-null list and true; otherwise nil, false.
func knownStrings(ctx context.Context, l types.List, diags *diag.Diagnostics) ([]string, bool) {
	if l.IsNull() || l.IsUnknown() {
		return nil, false
	}
	for _, e := range l.Elements() {
		if e.IsUnknown() {
			return nil, false
		}
	}
	var out []string
	diags.Append(l.ElementsAs(ctx, &out, false)...)
	return out, true
}

func readAppRuleInput(ctx context.Context, cfg tfsdk.Config) (appRuleInput, diag.Diagnostics) {
	var diags diag.Diagnostics
	var in appRuleInput
	var (
		clientType                 types.String
		grantTypes, responseTypes  types.List
		redirects, scopes, authCfg types.Object
		pkce                       types.Object
	)
	diags.Append(cfg.GetAttribute(ctx, path.Root("client_type"), &clientType)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("grant_types"), &grantTypes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("response_types"), &responseTypes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("redirect_uris"), &redirects)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("scopes"), &scopes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("client_auth_config"), &authCfg)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("pkce"), &pkce)...)
	if diags.HasError() || clientType.IsNull() || clientType.IsUnknown() {
		return in, diags
	}
	in.clientType = clientType.ValueString()
	in.grantTypes, in.grantTypesSet = knownStrings(ctx, grantTypes, &diags)
	in.responseTypes, in.responseTypesSet = knownStrings(ctx, responseTypes, &diags)

	if !redirects.IsUnknown() && !redirects.IsNull() {
		in.redirectURIsBlockSet = true
		if l, ok := redirects.Attributes()["redirect_uris"].(types.List); ok {
			in.redirectURIs, in.redirectURIsSet = knownStrings(ctx, l, &diags)
		}
	} else if redirects.IsUnknown() {
		// A reference not known yet: treat the whole block as set so presence checks don't fire.
		in.redirectURIsBlockSet, in.redirectURIsSet = true, false
	}
	if !scopes.IsUnknown() && !scopes.IsNull() {
		if l, ok := scopes.Attributes()["allowed_scopes"].(types.List); ok {
			in.allowedScopes, in.allowedScopesSet = knownStrings(ctx, l, &diags)
		}
		if l, ok := scopes.Attributes()["default_scopes"].(types.List); ok {
			in.defaultScopes, in.defaultScopesSet = knownStrings(ctx, l, &diags)
		}
	}
	switch {
	case authCfg.IsUnknown():
		in.authMethodSet = true // unknown reference: don't report it as missing
	case !authCfg.IsNull():
		if s, ok := authCfg.Attributes()["token_endpoint_auth_method"].(types.String); ok {
			if s.IsUnknown() {
				in.authMethodSet = true
			} else if !s.IsNull() {
				in.authMethod, in.authMethodSet = s.ValueString(), true
			}
		}
	}
	if !pkce.IsNull() && !pkce.IsUnknown() {
		if b, ok := pkce.Attributes()["require_pkce"].(types.Bool); ok && !b.IsNull() && !b.IsUnknown() {
			in.requirePKCE, in.requirePKCESet = b.ValueBool(), true
		}
	}
	return in, diags
}

func addRuleError(diags *diag.Diagnostics, p path.Path, summary, detail string) {
	diags.AddAttributeError(p, summary, detail+" (app-srv would reject this on apply with APP10015.)")
}

// validateAppRules checks configured values against the app-srv rules for their client_type.
func validateAppRules(in appRuleInput) diag.Diagnostics {
	var diags diag.Diagnostics
	ct := in.clientType
	if ct == "" {
		return diags
	}
	grantP, respP := path.Root("grant_types"), path.Root("response_types")
	authP := path.Root("client_auth_config").AtName("token_endpoint_auth_method")
	hasGrant := func(g string) bool { return slices.Contains(in.grantTypes, g) }
	hasResp := func(r string) bool { return slices.Contains(in.responseTypes, r) }

	switch ct {
	case "SINGLE_PAGE":
		if in.grantTypesSet && !hasGrant(grantAuthorizationCode) {
			addRuleError(&diags, grantP, "SINGLE_PAGE requires authorization_code",
				"`grant_types` must contain \"authorization_code\" for client_type SINGLE_PAGE.")
		}
		if in.responseTypesSet && !hasResp(responseCode) {
			addRuleError(&diags, respP, "SINGLE_PAGE requires response type code",
				"`response_types` must contain \"code\" for client_type SINGLE_PAGE.")
		}
		if in.requirePKCESet && in.authMethodSet && in.authMethod != "" {
			if in.requirePKCE && in.authMethod != authMethodNone {
				addRuleError(&diags, authP, "PKCE SINGLE_PAGE app must be a public client",
					"With `pkce.require_pkce = true`, a SINGLE_PAGE app must use `token_endpoint_auth_method = \"none\"`.")
			}
			if !in.requirePKCE && in.authMethod == authMethodNone {
				addRuleError(&diags, authP, "SINGLE_PAGE without PKCE must be confidential",
					"With `pkce.require_pkce = false`, a SINGLE_PAGE app must not use `token_endpoint_auth_method = \"none\"`.")
			}
		}
	case "NON_INTERACTIVE":
		if in.grantTypesSet && !hasGrant(grantClientCredentials) {
			addRuleError(&diags, grantP, "NON_INTERACTIVE requires client_credentials",
				"`grant_types` must contain \"client_credentials\" for client_type NON_INTERACTIVE.")
		}
		if in.responseTypesSet && len(in.responseTypes) > 0 {
			addRuleError(&diags, respP, "NON_INTERACTIVE cannot have response types",
				"`response_types` must be empty for client_type NON_INTERACTIVE.")
		}
	case "DEVICE":
		if in.grantTypesSet && !hasGrant(grantDeviceCode) {
			addRuleError(&diags, grantP, "DEVICE requires device_code",
				fmt.Sprintf("`grant_types` must contain %q for client_type DEVICE.", grantDeviceCode))
		}
	case "SAML_SP":
		if in.grantTypesSet && !slices.Equal(in.grantTypes, []string{grantImplicit}) {
			addRuleError(&diags, grantP, "SAML_SP requires grant type implicit", "`grant_types` must be exactly [\"implicit\"] for client_type SAML_SP.")
		}
		if in.responseTypesSet && !slices.Equal(in.responseTypes, []string{responseToken}) {
			addRuleError(&diags, respP, "SAML_SP requires response type token", "`response_types` must be exactly [\"token\"] for client_type SAML_SP.")
		}
		if in.authMethodSet && in.authMethod != "" && in.authMethod != authMethodNone {
			addRuleError(&diags, authP, "SAML_SP requires token_endpoint_auth_method none",
				"`client_auth_config.token_endpoint_auth_method` must be \"none\" for client_type SAML_SP.")
		}
	}

	// authorization_code needs response type code (interactive types; app-model validateClientTypeSpecific).
	if slices.Contains(clientAuthRequiredClientTypes, ct) && ct != "SINGLE_PAGE" &&
		in.grantTypesSet && in.responseTypesSet && len(in.responseTypes) > 0 &&
		hasGrant(grantAuthorizationCode) && !hasResp(responseCode) {
		addRuleError(&diags, respP, "authorization_code requires response type code",
			"`response_types` must contain \"code\" when `grant_types` contains \"authorization_code\".")
	}
	// require_pkce applies to the authorization code flow.
	if in.requirePKCESet && in.requirePKCE {
		if in.grantTypesSet && !hasGrant(grantAuthorizationCode) && ct != "SINGLE_PAGE" {
			addRuleError(&diags, grantP, "require_pkce requires authorization_code",
				"With `pkce.require_pkce = true`, `grant_types` must contain \"authorization_code\".")
		}
		if in.responseTypesSet && !hasResp(responseCode) && ct != "SINGLE_PAGE" {
			addRuleError(&diags, respP, "require_pkce requires response type code",
				"With `pkce.require_pkce = true`, `response_types` must contain \"code\".")
		}
	}
	if in.redirectURIsSet {
		for _, u := range in.redirectURIs {
			if strings.Contains(u, "#") {
				addRuleError(&diags, path.Root("redirect_uris").AtName("redirect_uris"), "redirect URI must not contain a fragment",
					fmt.Sprintf("%q contains \"#\"; redirect URIs must not have a fragment.", u))
			}
		}
		if len(in.redirectURIs) == 0 && slices.Contains(redirectRequiredClientTypes, ct) {
			addRuleError(&diags, path.Root("redirect_uris").AtName("redirect_uris"), "redirect_uris required",
				fmt.Sprintf("`redirect_uris.redirect_uris` needs at least one URI for client_type %s.", ct))
		}
	}
	if in.allowedScopesSet && in.defaultScopesSet {
		for _, s := range in.defaultScopes {
			if !slices.Contains(in.allowedScopes, s) {
				addRuleError(&diags, path.Root("scopes").AtName("default_scopes"), "default scope not allowed",
					fmt.Sprintf("default scope %q must also be in `scopes.allowed_scopes`.", s))
			}
		}
	}
	return diags
}

// requiredOnCreate reports attributes app-srv requires for the client_type that are missing
// from the configuration of a new app.
func requiredOnCreate(in appRuleInput) diag.Diagnostics {
	var diags diag.Diagnostics
	ct := in.clientType
	if ct == "" {
		return diags
	}
	missing := func(p path.Path, what string) {
		addRuleError(&diags, p, "Missing required attribute for "+ct,
			fmt.Sprintf("%s is required by cidaas for client_type %s when creating the app.", what, ct))
	}
	if slices.Contains(redirectRequiredClientTypes, ct) && !in.redirectURIsBlockSet {
		missing(path.Root("redirect_uris"), "`redirect_uris.redirect_uris` (at least one URI)")
	}
	if slices.Contains(redirectRequiredClientTypes, ct) && in.redirectURIsBlockSet && !in.redirectURIsSet {
		// Block given but the list omitted or null; unknown references are reported as set.
		missing(path.Root("redirect_uris").AtName("redirect_uris"), "`redirect_uris.redirect_uris` (at least one URI)")
	}
	if slices.Contains(clientAuthRequiredClientTypes, ct) && !in.authMethodSet {
		missing(path.Root("client_auth_config"), "`client_auth_config.token_endpoint_auth_method`")
	}
	switch ct {
	case "SINGLE_PAGE":
		if !in.grantTypesSet {
			missing(path.Root("grant_types"), "`grant_types` (containing \"authorization_code\")")
		}
		if !in.responseTypesSet {
			missing(path.Root("response_types"), "`response_types` (containing \"code\")")
		}
	case "NON_INTERACTIVE":
		if !in.grantTypesSet {
			missing(path.Root("grant_types"), "`grant_types` (containing \"client_credentials\")")
		}
	case "DEVICE":
		if !in.grantTypesSet {
			missing(path.Root("grant_types"), fmt.Sprintf("`grant_types` (containing %q)", grantDeviceCode))
		}
	case "SAML_SP":
		if !in.grantTypesSet {
			missing(path.Root("grant_types"), "`grant_types = [\"implicit\"]`")
		}
		if !in.responseTypesSet {
			missing(path.Root("response_types"), "`response_types = [\"token\"]`")
		}
		if !in.authMethodSet {
			missing(path.Root("client_auth_config"), "`client_auth_config.token_endpoint_auth_method = \"none\"`")
		}
	}
	return diags
}

// ModifyPlan runs the create-only presence checks. On update, omitted attributes keep the
// value stored on the app, so they are not reported.
func (r *appConfigurationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	in, diags := readAppRuleInput(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(requiredOnCreate(in)...)
}
