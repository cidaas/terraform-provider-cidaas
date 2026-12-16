package app

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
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

// webClientTypes always require initiate_login_uri (app-srv v2.18.0, PnD 2454).
var webClientTypes = []string{"SINGLE_PAGE", "REGULAR_WEB", "THIRD_PARTY"}

// nativeClientTypes require initiate_login_uri when allowed_scopes contains cidaas:invite.
var nativeClientTypes = []string{"NATIVE", "MOBILE", "IOS", "ANDROID", "WINDOWS_MOBILE", "DESKTOP", "HYBRID_APP"}

// appRuleInput holds the configuration values the rules look at. A nil slice / empty string
// means "not set or unknown"; set is true only when the value is known and configured.
type appRuleInput struct {
	clientType string

	grantTypes, responseTypes       []string
	grantTypesSet, responseTypesSet bool

	redirectURIsBlockSet bool
	redirectURIs         []string
	redirectURIsSet      bool
	logoutURLs           []string

	allowedScopes, defaultScopes       []string
	allowedScopesSet, defaultScopesSet bool

	authMethod    string
	authMethodSet bool

	requirePKCE    bool
	requirePKCESet bool

	initiateLoginURISet   bool
	initiateLoginURIBlank bool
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
		clientType                           types.String
		grantTypes, responseTypes            types.List
		redirects, scopes, authCfg, oidcMeta types.Object
		pkce                                 types.Object
	)
	diags.Append(cfg.GetAttribute(ctx, path.Root("client_type"), &clientType)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("grant_types"), &grantTypes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("response_types"), &responseTypes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("redirect_uris"), &redirects)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("scopes"), &scopes)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("client_auth_config"), &authCfg)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("pkce"), &pkce)...)
	diags.Append(cfg.GetAttribute(ctx, path.Root("oidc_client_metadata"), &oidcMeta)...)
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
		if l, ok := redirects.Attributes()["allowed_logout_urls"].(types.List); ok {
			in.logoutURLs, _ = knownStrings(ctx, l, &diags)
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
	switch {
	case oidcMeta.IsUnknown():
		in.initiateLoginURISet = true
	case !oidcMeta.IsNull():
		if s, ok := oidcMeta.Attributes()["initiate_login_uri"].(types.String); ok {
			if s.IsUnknown() {
				in.initiateLoginURISet = true
			} else if !s.IsNull() {
				if strings.TrimSpace(s.ValueString()) != "" {
					in.initiateLoginURISet = true
				} else {
					in.initiateLoginURIBlank = true
				}
			}
		}
	}
	return in, diags
}

func addRuleError(diags *diag.Diagnostics, p path.Path, summary, detail string) {
	diags.AddAttributeError(p, summary, detail+" (app-srv would reject this on apply with APP10015.)")
}

var (
	grantTypesPath       = path.Root("grant_types")
	responseTypesPath    = path.Root("response_types")
	authMethodPath       = path.Root("client_auth_config").AtName("token_endpoint_auth_method")
	redirectURIsPath     = path.Root("redirect_uris").AtName("redirect_uris")
	initiateLoginURIPath = path.Root("oidc_client_metadata").AtName("initiate_login_uri")
)

func (in appRuleInput) hasGrant(g string) bool    { return slices.Contains(in.grantTypes, g) }
func (in appRuleInput) hasResponse(r string) bool { return slices.Contains(in.responseTypes, r) }

// validateAppRules checks configured values against the app-srv rules for their client_type.
func validateAppRules(in appRuleInput) diag.Diagnostics {
	var diags diag.Diagnostics
	if in.clientType == "" {
		return diags
	}
	switch in.clientType {
	case "SINGLE_PAGE":
		validateSinglePageRules(in, &diags)
	case "NON_INTERACTIVE":
		validateNonInteractiveRules(in, &diags)
	case "DEVICE":
		if in.grantTypesSet && !in.hasGrant(grantDeviceCode) {
			addRuleError(&diags, grantTypesPath, "DEVICE requires device_code",
				fmt.Sprintf("`grant_types` must contain %q for client_type DEVICE.", grantDeviceCode))
		}
	case "SAML_SP":
		validateSAMLRules(in, &diags)
	}
	validateFlowRules(in, &diags)
	validateRedirectRules(in, &diags)
	validateScopeRules(in, &diags)
	if in.initiateLoginURIBlank {
		validateInitiateLoginURI(in, true, &diags)
	}
	return diags
}

func validateSinglePageRules(in appRuleInput, diags *diag.Diagnostics) {
	if in.grantTypesSet && !in.hasGrant(grantAuthorizationCode) {
		addRuleError(diags, grantTypesPath, "SINGLE_PAGE requires authorization_code",
			"`grant_types` must contain \"authorization_code\" for client_type SINGLE_PAGE.")
	}
	if in.responseTypesSet && !in.hasResponse(responseCode) {
		addRuleError(diags, responseTypesPath, "SINGLE_PAGE requires response type code",
			"`response_types` must contain \"code\" for client_type SINGLE_PAGE.")
	}
	if !in.requirePKCESet || !in.authMethodSet || in.authMethod == "" {
		return
	}
	if in.requirePKCE && in.authMethod != authMethodNone {
		addRuleError(diags, authMethodPath, "PKCE SINGLE_PAGE app must be a public client",
			"With `pkce.require_pkce = true`, a SINGLE_PAGE app must use `token_endpoint_auth_method = \"none\"`.")
	}
	if !in.requirePKCE && in.authMethod == authMethodNone {
		addRuleError(diags, authMethodPath, "SINGLE_PAGE without PKCE must be confidential",
			"With `pkce.require_pkce = false`, a SINGLE_PAGE app must not use `token_endpoint_auth_method = \"none\"`.")
	}
}

func validateNonInteractiveRules(in appRuleInput, diags *diag.Diagnostics) {
	if in.grantTypesSet && !in.hasGrant(grantClientCredentials) {
		addRuleError(diags, grantTypesPath, "NON_INTERACTIVE requires client_credentials",
			"`grant_types` must contain \"client_credentials\" for client_type NON_INTERACTIVE.")
	}
	if in.responseTypesSet && len(in.responseTypes) > 0 {
		addRuleError(diags, responseTypesPath, "NON_INTERACTIVE cannot have response types",
			"`response_types` must be empty for client_type NON_INTERACTIVE.")
	}
}

func validateSAMLRules(in appRuleInput, diags *diag.Diagnostics) {
	if in.grantTypesSet && !slices.Equal(in.grantTypes, []string{grantImplicit}) {
		addRuleError(diags, grantTypesPath, "SAML_SP requires grant type implicit",
			"`grant_types` must be exactly [\"implicit\"] for client_type SAML_SP.")
	}
	if in.responseTypesSet && !slices.Equal(in.responseTypes, []string{responseToken}) {
		addRuleError(diags, responseTypesPath, "SAML_SP requires response type token",
			"`response_types` must be exactly [\"token\"] for client_type SAML_SP.")
	}
	if in.authMethodSet && in.authMethod != "" && in.authMethod != authMethodNone {
		addRuleError(diags, authMethodPath, "SAML_SP requires token_endpoint_auth_method none",
			"`client_auth_config.token_endpoint_auth_method` must be \"none\" for client_type SAML_SP.")
	}
}

// validateFlowRules: authorization_code needs response type code (interactive types; app-model
// validateClientTypeSpecific), and require_pkce applies to the authorization code flow.
// SINGLE_PAGE is covered by validateSinglePageRules.
func validateFlowRules(in appRuleInput, diags *diag.Diagnostics) {
	if in.clientType == "SINGLE_PAGE" {
		return
	}
	if slices.Contains(clientAuthRequiredClientTypes, in.clientType) &&
		in.grantTypesSet && in.responseTypesSet && len(in.responseTypes) > 0 &&
		in.hasGrant(grantAuthorizationCode) && !in.hasResponse(responseCode) {
		addRuleError(diags, responseTypesPath, "authorization_code requires response type code",
			"`response_types` must contain \"code\" when `grant_types` contains \"authorization_code\".")
	}
	if !in.requirePKCESet || !in.requirePKCE {
		return
	}
	if in.grantTypesSet && !in.hasGrant(grantAuthorizationCode) {
		addRuleError(diags, grantTypesPath, "require_pkce requires authorization_code",
			"With `pkce.require_pkce = true`, `grant_types` must contain \"authorization_code\".")
	}
	if in.responseTypesSet && !in.hasResponse(responseCode) {
		addRuleError(diags, responseTypesPath, "require_pkce requires response type code",
			"With `pkce.require_pkce = true`, `response_types` must contain \"code\".")
	}
}

// validateRedirectRules mirrors app-model RedirectURIsConfig.Validate: no fragments; for the
// redirect-required types at least one redirect_uri, and every redirect_uri and
// allowed_logout_url must parse as a URL with scheme and host (base-lib tools.URLFORMAT).
func validateRedirectRules(in appRuleInput, diags *diag.Diagnostics) {
	for _, u := range in.redirectURIs {
		if strings.Contains(u, "#") {
			addRuleError(diags, redirectURIsPath, "redirect URI must not contain a fragment",
				fmt.Sprintf("%q contains \"#\"; redirect URIs must not have a fragment.", u))
		}
	}
	if !slices.Contains(redirectRequiredClientTypes, in.clientType) {
		return
	}
	if in.redirectURIsSet && len(in.redirectURIs) == 0 {
		addRuleError(diags, redirectURIsPath, "redirect_uris required",
			fmt.Sprintf("`redirect_uris.redirect_uris` needs at least one URI for client_type %s.", in.clientType))
	}
	for _, u := range in.redirectURIs {
		if !isAbsoluteURL(u) {
			addRuleError(diags, redirectURIsPath, "invalid redirect URI",
				fmt.Sprintf("%q is not a valid URL: scheme and host are required.", u))
		}
	}
	for _, u := range in.logoutURLs {
		if !isAbsoluteURL(u) {
			addRuleError(diags, path.Root("redirect_uris").AtName("allowed_logout_urls"), "invalid logout URL",
				fmt.Sprintf("%q is not a valid URL: scheme and host are required.", u))
		}
	}
}

func validateScopeRules(in appRuleInput, diags *diag.Diagnostics) {
	if !in.allowedScopesSet || !in.defaultScopesSet {
		return
	}
	for _, s := range in.defaultScopes {
		if !slices.Contains(in.allowedScopes, s) {
			addRuleError(diags, path.Root("scopes").AtName("default_scopes"), "default scope not allowed",
				fmt.Sprintf("default scope %q must also be in `scopes.allowed_scopes`.", s))
		}
	}
}

// requiredOnCreate reports attributes app-srv requires for the client_type that are missing
// from the configuration of a new app, and rules that only apply to new apps (OAuth 2.1).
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
	validateInitiateLoginURI(in, true, &diags)
	diags.Append(oauth21Violations(in)...)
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

// oauth21Violations reports grant / response types OAuth 2.1 forbids (registry
// oauth.oauth_standard.oauth21.*) for interactive client types. app-srv sets oauth_standard =
// OAuth2.1 on new interactive apps; on update the stored oauth_standard decides (see ModifyPlan).
func oauth21Violations(in appRuleInput) diag.Diagnostics {
	var diags diag.Diagnostics
	ct := in.clientType
	if !slices.Contains(clientAuthRequiredClientTypes, ct) {
		return diags
	}
	for _, g := range []string{"implicit", "password"} {
		if slices.Contains(in.grantTypes, g) {
			addRuleError(&diags, path.Root("grant_types"), "OAuth 2.1 forbids grant type "+g,
				fmt.Sprintf("%s apps using OAuth 2.1 cannot use the %q grant type. Remove it from `grant_types`.", ct, g))
		}
	}
	if slices.Contains(in.responseTypes, responseToken) {
		addRuleError(&diags, path.Root("response_types"), "OAuth 2.1 forbids response type token",
			fmt.Sprintf("%s apps using OAuth 2.1 cannot use response type \"token\". Remove it from `response_types`.", ct))
	}
	return diags
}

// ModifyPlan runs the create-only presence checks, and the OAuth 2.1 rules: on create (new
// interactive apps are OAuth 2.1) and on update when the stored app is OAuth 2.1. On update,
// omitted attributes keep the value stored on the app, so they are not reported as missing.
func (r *appConfigurationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	in, diags := readAppRuleInput(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.State.Raw.IsNull() && isMovedFromLegacyApp(ctx, req.Private) {
		// Read clears the marker, so it is only still set when the plan skipped the refresh
		// (-refresh=false) right after a `moved` block: the state then holds only client_id, and an
		// apply would send a guessed update and fail with "inconsistent result" (#2655).
		resp.Diagnostics.AddError("Refresh required after moving from cidaas_app",
			"This cidaas_app_configuration was just moved from cidaas_app and has not been read from cidaas yet, "+
				"so its state only holds client_id. Run terraform plan / apply without -refresh=false once; "+
				"after that, -refresh=false works as usual.")
		return
	}
	resp.Diagnostics.Append(planNoCibaForPublicClient(ctx, req.Config, &resp.Plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validatePlannedSettings(ctx, req.Config, resp.Plan, req.State.Raw.IsNull())...)
	if req.State.Raw.IsNull() {
		resp.Diagnostics.Append(requiredOnCreate(in)...)
		return
	}
	if !resp.Plan.Raw.Equal(req.State.Raw) {
		// app-srv (v2.18.0, PnD 2454) checks initiate_login_uri on every update it receives, so only a
		// plan that changes the app is checked. An unchanged app (e.g. right after a `moved` block from
		// cidaas_app, or an app without the URI that nobody edits) plans without an error.
		resp.Diagnostics.Append(validateInitiateLoginURIOnUpdate(ctx, resp.Plan, in.clientType)...)
	}
	var standard types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("oauth_standard"), &standard)...)
	if standard.ValueString() == "OAuth2.1" {
		resp.Diagnostics.Append(oauth21Violations(in)...)
	}
}

func validateInitiateLoginURI(in appRuleInput, require bool, diags *diag.Diagnostics) {
	if !require || in.initiateLoginURISet {
		return
	}
	if slices.Contains(webClientTypes, in.clientType) {
		addRuleError(diags, initiateLoginURIPath, "Missing required initiate_login_uri for "+in.clientType,
			fmt.Sprintf("`oidc_client_metadata.initiate_login_uri` is required by cidaas for client_type %s.", in.clientType))
		return
	}
	if slices.Contains(nativeClientTypes, in.clientType) && slices.Contains(in.allowedScopes, "cidaas:invite") {
		addRuleError(diags, initiateLoginURIPath, "Missing required initiate_login_uri for cidaas:invite",
			"`oidc_client_metadata.initiate_login_uri` is required by cidaas when `allowed_scopes` contains \"cidaas:invite\".")
	}
}

func validateInitiateLoginURIOnUpdate(ctx context.Context, plan tfsdk.Plan, clientType string) diag.Diagnostics {
	var diags diag.Diagnostics
	if clientType == "" {
		return diags
	}
	var oidcMeta, scopes types.Object
	diags.Append(plan.GetAttribute(ctx, path.Root("oidc_client_metadata"), &oidcMeta)...)
	diags.Append(plan.GetAttribute(ctx, path.Root("scopes"), &scopes)...)
	if diags.HasError() {
		return diags
	}
	in := appRuleInput{clientType: clientType}
	if !scopes.IsNull() && !scopes.IsUnknown() {
		if l, ok := scopes.Attributes()["allowed_scopes"].(types.List); ok {
			in.allowedScopes, _ = knownStrings(ctx, l, &diags)
		}
	}
	switch {
	case oidcMeta.IsUnknown():
		in.initiateLoginURISet = true
	case !oidcMeta.IsNull():
		if s, ok := oidcMeta.Attributes()["initiate_login_uri"].(types.String); ok {
			if s.IsUnknown() || (!s.IsNull() && strings.TrimSpace(s.ValueString()) != "") {
				in.initiateLoginURISet = true
			}
		}
	}
	validateInitiateLoginURI(in, true, &diags)
	return diags
}

// isAbsoluteURL mirrors cidaas-go-base-lib tools.URLFORMAT: url.Parse succeeds and the URL has
func isAbsoluteURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && u.Scheme != "" && u.Host != ""
}

// planNoCibaForPublicClient plans ciba_config as null for a public client (token_endpoint_auth_method
// none) when the configuration doesn't set it. app-srv never allows CIBA on a public client, so a
// value kept from state can only be the legacy default (poll) that the update removes
// (client.dropLeftoverCiba). A configured ciba_config is left to the plan validation, which rejects it.
func planNoCibaForPublicClient(ctx context.Context, config tfsdk.Config, plan *tfsdk.Plan) diag.Diagnostics {
	var diags diag.Diagnostics
	var method types.String
	diags.Append(plan.GetAttribute(ctx, authMethodPath, &method)...)
	if diags.HasError() || method.IsUnknown() || method.ValueString() != client.AuthMethodNone {
		return diags
	}
	var configured types.Object
	diags.Append(config.GetAttribute(ctx, path.Root("ciba_config"), &configured)...)
	if diags.HasError() || !configured.IsNull() {
		return diags
	}
	diags.Append(plan.SetAttribute(ctx, path.Root("ciba_config"), types.ObjectNull(specAttrTypes(cibaConfigSpec)))...)
	return diags
}
