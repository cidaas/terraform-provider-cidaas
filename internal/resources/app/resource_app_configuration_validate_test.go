package app

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
)

func TestValidateAppRules(t *testing.T) {
	spa := func(mod func(*appRuleInput)) appRuleInput {
		in := appRuleInput{
			clientType: "SINGLE_PAGE",
			grantTypes: []string{"authorization_code"}, grantTypesSet: true,
			responseTypes: []string{"code"}, responseTypesSet: true,
			redirectURIsBlockSet: true, redirectURIs: []string{"https://a.example/cb"}, redirectURIsSet: true,
			authMethod: "none", authMethodSet: true,
		}
		if mod != nil {
			mod(&in)
		}
		return in
	}
	tests := []struct {
		name    string
		in      appRuleInput
		wantErr string // "" = valid
	}{
		{"spa valid", spa(nil), ""},
		{"spa without authorization_code", spa(func(i *appRuleInput) { i.grantTypes = []string{"refresh_token"} }), "SINGLE_PAGE requires authorization_code"},
		{"spa without code", spa(func(i *appRuleInput) { i.responseTypes = []string{"id_token"} }), "SINGLE_PAGE requires response type code"},
		{"spa pkce confidential", spa(func(i *appRuleInput) {
			i.requirePKCE, i.requirePKCESet, i.authMethod = true, true, "client_secret_basic"
		}), "must be a public client"},
		{"spa no pkce public", spa(func(i *appRuleInput) { i.requirePKCE, i.requirePKCESet = false, true }), "must be confidential"},
		{"spa empty redirect list", spa(func(i *appRuleInput) { i.redirectURIs = []string{} }), "redirect_uris required"},
		{"redirect fragment", spa(func(i *appRuleInput) { i.redirectURIs = []string{"https://a.example/cb#x"} }), "fragment"},
		{"default scope not allowed", spa(func(i *appRuleInput) {
			i.allowedScopes, i.allowedScopesSet = []string{"openid"}, true
			i.defaultScopes, i.defaultScopesSet = []string{"profile"}, true
		}), "default scope not allowed"},
		{"spa unknown grant types skipped", spa(func(i *appRuleInput) { i.grantTypes, i.grantTypesSet = nil, false }), ""},
		{"m2m valid", appRuleInput{clientType: "NON_INTERACTIVE", grantTypes: []string{"client_credentials"}, grantTypesSet: true}, ""},
		{"m2m without client_credentials", appRuleInput{clientType: "NON_INTERACTIVE", grantTypes: []string{"password"}, grantTypesSet: true}, "client_credentials"},
		{"m2m with response types", appRuleInput{clientType: "NON_INTERACTIVE", responseTypes: []string{"code"}, responseTypesSet: true}, "cannot have response types"},
		{"device without device_code", appRuleInput{clientType: "DEVICE", grantTypes: []string{"refresh_token"}, grantTypesSet: true}, "device_code"},
		{"saml wrong grant", appRuleInput{clientType: "SAML_SP", grantTypes: []string{"authorization_code"}, grantTypesSet: true}, "implicit"},
		{"saml secret auth", appRuleInput{clientType: "SAML_SP", authMethod: "client_secret_basic", authMethodSet: true}, "must be \"none\""},
		{"web auth code without code", appRuleInput{clientType: "REGULAR_WEB",
			grantTypes: []string{"authorization_code"}, grantTypesSet: true, responseTypes: []string{"id_token"}, responseTypesSet: true}, "requires response type code"},
		{"web pkce without auth code", appRuleInput{clientType: "REGULAR_WEB", requirePKCE: true, requirePKCESet: true,
			grantTypes: []string{"client_credentials"}, grantTypesSet: true}, "require_pkce requires authorization_code"},
		{"redirect not a url", spa(func(i *appRuleInput) { i.redirectURIs = []string{"not a url"} }), "invalid redirect URI"},
		{"redirect without host", spa(func(i *appRuleInput) { i.redirectURIs = []string{"myapp:/cb"} }), "invalid redirect URI"},
		{"custom scheme with host ok", spa(func(i *appRuleInput) { i.redirectURIs = []string{"com.example.app://callback"} }), ""},
		{"logout not a url", spa(func(i *appRuleInput) { i.logoutURLs = []string{"not a url"} }), "invalid logout URL"},
		{"m2m urls not checked", appRuleInput{clientType: "NON_INTERACTIVE", logoutURLs: []string{"x"}}, ""},
		{"web client credentials only is fine", appRuleInput{clientType: "REGULAR_WEB", grantTypes: []string{"client_credentials"}, grantTypesSet: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := validateAppRules(tt.in)
			assertDiag(t, diags.Errors(), tt.wantErr)
		})
	}
}

func TestRequiredOnCreate(t *testing.T) {
	tests := []struct {
		name string
		in   appRuleInput
		want []string // substrings of expected errors; nil = valid
	}{
		{"spa complete", appRuleInput{clientType: "SINGLE_PAGE", grantTypesSet: true, responseTypesSet: true,
			redirectURIsBlockSet: true, redirectURIsSet: true, authMethodSet: true, initiateLoginURISet: true}, nil},
		{"spa nothing", appRuleInput{clientType: "SINGLE_PAGE"},
			[]string{"redirect_uris.redirect_uris", "client_auth_config", "initiate_login_uri", "grant_types", "response_types"}},
		{"spa redirect block without list", appRuleInput{clientType: "SINGLE_PAGE", grantTypesSet: true, responseTypesSet: true,
			redirectURIsBlockSet: true, authMethodSet: true, initiateLoginURISet: true}, []string{"redirect_uris.redirect_uris"}},
		{"web needs redirect, auth, and initiate_login_uri", appRuleInput{clientType: "REGULAR_WEB"}, []string{"redirect_uris", "client_auth_config", "initiate_login_uri"}},
		{"third_party needs initiate_login_uri", appRuleInput{clientType: "THIRD_PARTY", redirectURIsBlockSet: true, redirectURIsSet: true, authMethodSet: true}, []string{"initiate_login_uri"}},
		{"native with cidaas:invite needs initiate_login_uri", appRuleInput{clientType: "NATIVE", allowedScopes: []string{"openid", "cidaas:invite"}, allowedScopesSet: true, authMethodSet: true}, []string{"initiate_login_uri"}},
		{"native without cidaas:invite does not need initiate_login_uri", appRuleInput{clientType: "NATIVE", allowedScopes: []string{"openid"}, allowedScopesSet: true, authMethodSet: true}, nil},
		{"hybrid needs auth only", appRuleInput{clientType: "HYBRID_APP"}, []string{"client_auth_config"}},
		{"m2m needs grant types", appRuleInput{clientType: "NON_INTERACTIVE"}, []string{"client_credentials"}},
		{"device needs grant types", appRuleInput{clientType: "DEVICE"}, []string{"device_code"}},
		{"saml needs all three", appRuleInput{clientType: "SAML_SP"}, []string{"implicit", "token", "none"}},
		{"spa implicit on create", appRuleInput{clientType: "SINGLE_PAGE", grantTypes: []string{"authorization_code", "implicit"}, grantTypesSet: true,
			responseTypes: []string{"code", "token"}, responseTypesSet: true, redirectURIsBlockSet: true, redirectURIsSet: true, authMethodSet: true, initiateLoginURISet: true},
			[]string{"\"implicit\"", "response type \"token\""}},
		{"web password on create", appRuleInput{clientType: "REGULAR_WEB", grantTypes: []string{"password"}, grantTypesSet: true,
			redirectURIsBlockSet: true, redirectURIsSet: true, authMethodSet: true, initiateLoginURISet: true}, []string{"\"password\""}},
		{"saml implicit allowed", appRuleInput{clientType: "SAML_SP", grantTypes: []string{"implicit"}, grantTypesSet: true,
			responseTypes: []string{"token"}, responseTypesSet: true, authMethodSet: true}, nil},
		{"unknown client type skipped", appRuleInput{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := requiredOnCreate(tt.in).Errors()
			if len(errs) != len(tt.want) {
				t.Fatalf("got %d errors, want %d: %v", len(errs), len(tt.want), errs)
			}
			for i, w := range tt.want {
				if !strings.Contains(errs[i].Detail(), w) {
					t.Errorf("error %d = %q, want it to contain %q", i, errs[i].Detail(), w)
				}
			}
		})
	}
}

func assertDiag(t *testing.T, errs diag.Diagnostics, want string) {
	t.Helper()
	if want == "" {
		if len(errs) > 0 {
			t.Fatalf("unexpected errors: %v", errs)
		}
		return
	}
	for _, e := range errs {
		if strings.Contains(e.Summary()+" "+e.Detail(), want) {
			return
		}
	}
	t.Fatalf("want error containing %q, got %v", want, errs)
}
