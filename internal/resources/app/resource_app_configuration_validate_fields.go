package app

import (
	"context"

	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Plan-time mirror of the app-srv rules for the settings added in #2610 (app-model
// ClientAuthConfig.Validate, cibavalidation.Validate and the rule registry entries marked
// runtime_enforced). app-srv validates the whole app on every PUT, so a value kept from the app
// (attribute omitted in the configuration, taken from state) is checked too. Unknown values
// (references resolved at apply) are skipped; the provider is never stricter than app-srv.

// effValue is the effective value of an attribute: known (s / b / n set) or unknown.
type effValue struct {
	known bool
	s     string
	b     bool
	n     int
}

// settingsReader resolves attribute values: the configured value when set, otherwise the planned
// value (kept from state). A planned value that is still unknown is empty on create (cidaas
// doesn't set these) but unknown on update (kept from the app, not read yet, e.g. -refresh=false
// after a provider upgrade), so no rule fires on a value that isn't known.
type settingsReader struct {
	ctx      context.Context
	config   tfsdk.Config
	plan     tfsdk.Plan
	isCreate bool
	diags    diag.Diagnostics
}

func (r *settingsReader) value(p path.Path) effValue {
	var cfg, plan attr.Value
	r.diags.Append(r.config.GetAttribute(r.ctx, p, &cfg)...)
	if cfg != nil && !cfg.IsNull() {
		return valueOf(cfg)
	}
	r.diags.Append(r.plan.GetAttribute(r.ctx, p, &plan)...)
	if plan == nil || plan.IsUnknown() {
		return effValue{known: r.isCreate}
	}
	return valueOf(plan)
}

func valueOf(v attr.Value) effValue {
	if v == nil || v.IsNull() {
		return effValue{known: true}
	}
	if v.IsUnknown() {
		return effValue{}
	}
	switch x := v.(type) {
	case types.String:
		return effValue{known: true, s: x.ValueString()}
	case types.Bool:
		return effValue{known: true, b: x.ValueBool()}
	case types.Set:
		for _, e := range x.Elements() {
			if e.IsUnknown() {
				return effValue{}
			}
		}
		return effValue{known: true, n: len(x.Elements())}
	}
	return effValue{known: true}
}

func isHTTPSURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// validatePlannedSettings checks the planned app against the app-srv rules for client keys, mTLS,
// JWE, CIBA, DPoP and rich authorization requests.
func validatePlannedSettings(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, isCreate bool) diag.Diagnostics {
	r := &settingsReader{ctx: ctx, config: config, plan: plan, isCreate: isCreate}
	ctv := r.value(path.Root("client_type"))
	if !ctv.known || r.diags.HasError() {
		return r.diags
	}
	diags := &r.diags
	ct := ctv.s
	keys := validateClientKeys(r)
	method, hasURI, hasJWKS, keysKnown := keys.method, keys.hasURI, keys.hasJWKS, keys.keysKnown
	if jwe := r.value(path.Root("jwe_enabled")); jwe.known && jwe.b {
		if ct == "SAML_SP" {
			addRuleError(diags, path.Root("jwe_enabled"), "jwe_enabled not allowed for SAML_SP",
				"SAML_SP apps don't issue OIDC tokens; remove `jwe_enabled` or set it to false.")
		} else if keysKnown && hasURI == hasJWKS {
			addRuleError(diags, path.Root("jwe_enabled"), "jwe_enabled requires the client's public keys",
				"`jwe_enabled = true` needs exactly one of `client_auth_config.jwks_uri` or `client_auth_config.jwks`.")
		}
	}

	if rar := r.value(path.Root("authorization_details_types")); (ct == "NON_INTERACTIVE" || ct == "SAML_SP") && rar.known && rar.n > 0 {
		addRuleError(diags, path.Root("authorization_details_types"), "authorization_details_types not allowed for "+ct,
			fmt.Sprintf("client_type %s can't request rich authorization details; remove `authorization_details_types` or set it to `[]`.", ct))
	}

	if dpop := r.value(path.Root("dpop_config").AtName("dpop_bound_access_tokens")); ct == "DEVICE" && dpop.known && dpop.b {
		addRuleError(diags, path.Root("dpop_config"), "dpop_config not allowed for DEVICE",
			"DEVICE apps can't use DPoP-bound access tokens.")
	}

	validateCiba(r, ct, method)
	return r.diags
}

// validateClientKeys mirrors app-model ClientAuthConfig.Validate (jwks / jwks_uri / mtls) and
// returns the auth method and which client keys are set.
type clientKeys struct {
	method                     effValue
	hasURI, hasJWKS, keysKnown bool
}

func validateClientKeys(r *settingsReader) clientKeys {
	diags := &r.diags
	cacPath := path.Root("client_auth_config")
	method := r.value(cacPath.AtName("token_endpoint_auth_method"))
	jwksURI := r.value(cacPath.AtName("jwks_uri"))
	jwks := r.value(cacPath.AtName("jwks"))
	keysKnown := jwksURI.known && jwks.known
	hasURI, hasJWKS := jwksURI.s != "", jwks.s != ""

	if hasURI && hasJWKS {
		addRuleError(diags, cacPath.AtName("jwks"), "jwks_uri and jwks are mutually exclusive",
			"Set either `client_auth_config.jwks_uri` or `client_auth_config.jwks`, not both.")
	}
	if hasURI && !isHTTPSURL(jwksURI.s) {
		addRuleError(diags, cacPath.AtName("jwks_uri"), "jwks_uri must be an HTTPS URL",
			fmt.Sprintf("%q is not a valid HTTPS URL.", jwksURI.s))
	}
	if method.known && keysKnown && !hasURI && !hasJWKS &&
		(method.s == "private_key_jwt" || method.s == "self_signed_tls_client_auth") {
		addRuleError(diags, cacPath, method.s+" requires the client's public keys",
			fmt.Sprintf("`token_endpoint_auth_method = %q` needs `client_auth_config.jwks_uri` or `client_auth_config.jwks`.", method.s))
	}
	if method.known && method.s == "tls_client_auth" {
		ident := cacPath.AtName("mtls").AtName("identifier")
		typ, val := r.value(ident.AtName("type")), r.value(ident.AtName("value"))
		if typ.known && val.known && (typ.s == "" || val.s == "") {
			addRuleError(diags, ident, "tls_client_auth requires mtls.identifier",
				"`token_endpoint_auth_method = \"tls_client_auth\"` needs `client_auth_config.mtls.identifier` with `type` and `value`.")
		}
	}

	return clientKeys{method: method, hasURI: hasURI, hasJWKS: hasJWKS, keysKnown: keysKnown}
}

// inConfig reports whether p is set (non-null) in the configuration, as opposed to kept from state.
func (r *settingsReader) inConfig(p path.Path) bool {
	var cfg attr.Value
	r.diags.Append(r.config.GetAttribute(r.ctx, p, &cfg)...)
	return cfg != nil && !cfg.IsNull()
}

// validateCiba mirrors cibavalidation.Validate and the CIBA rules of the rule registry.
func validateCiba(r *settingsReader, ct string, method effValue) {
	p := path.Root("ciba_config")
	mode := r.value(p.AtName("backchannel_token_delivery_mode"))
	endpoint := r.value(p.AtName("backchannel_client_notification_endpoint"))
	alg := r.value(p.AtName("backchannel_authentication_request_signing_alg"))
	userCode := r.value(p.AtName("backchannel_user_code_parameter"))
	// alg / user_code may be unknown (references): app-srv only checks mode and endpoint
	// (cibavalidation.Validate), so the rules below only need those two to be known.
	if !mode.known || !endpoint.known {
		return
	}
	if mode.s == "" && endpoint.s == "" && alg.s == "" && !userCode.b {
		return // no CIBA settings
	}
	diags := &r.diags
	if ct == "SAML_SP" {
		addRuleError(diags, p, "ciba_config not allowed for SAML_SP", "SAML_SP apps don't use CIBA; remove `ciba_config`.")
	}
	if method.known && method.s == authMethodNone {
		detail := "Public clients (`token_endpoint_auth_method = \"none\"`) can't use CIBA; use a confidential auth method or remove `ciba_config`."
		if !r.inConfig(p) {
			// The value comes from the app (e.g. set earlier through the legacy API or the Admin UI),
			// typically on an import or a `moved` block from cidaas_app (#2655).
			detail = "The app in cidaas has a CIBA setting (`ciba_config`) although it is a public client " +
				"(`token_endpoint_auth_method = \"none\"`), and app-srv rejects every update of such an app. " +
				"Remove the CIBA setting from the app in the Admin UI, or use a confidential auth method."
		}
		addRuleError(diags, p, "CIBA requires a confidential client", detail)
	}
	ep := p.AtName("backchannel_client_notification_endpoint")
	switch {
	case mode.s == "" && endpoint.s != "":
		addRuleError(diags, ep, "delivery mode required", "`backchannel_client_notification_endpoint` needs `backchannel_token_delivery_mode = \"ping\"`.")
	case mode.s == "poll" && endpoint.s != "":
		addRuleError(diags, ep, "not allowed for poll", "`backchannel_client_notification_endpoint` can't be set for delivery mode `poll`.")
	case mode.s == "ping" && !isHTTPSURL(endpoint.s):
		addRuleError(diags, ep, "HTTPS endpoint required for ping", "Delivery mode `ping` needs `backchannel_client_notification_endpoint` with an HTTPS URL.")
	}
}
