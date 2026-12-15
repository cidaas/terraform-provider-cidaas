package app_test

import (
	"fmt"
	"regexp"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// settingsConfig is a REGULAR_WEB app with base attributes plus extra. extra always carries
// ownership_details, and client_auth_config on create (plan-time validation requires it); update
// steps leave client_auth_config out on purpose to check that the value on the app is kept.
func settingsConfig(baseURL, extra string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_app_configuration" "test" {
  client_name    = "settings-app"
  client_type    = "REGULAR_WEB"
  grant_types    = ["authorization_code"]
  response_types = ["code"]
  redirect_uris  = { redirect_uris = ["https://app.example.com/cb"] }
  scopes         = { allowed_scopes = ["openid"] }
  %s
}
`, baseURL, extra)
}

const settingsOwnership = `
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
    contacts        = ["owner@example.com"]
  }`

// settingsKeyAuth uses private_key_jwt with inline keys written as formatted JSON (not
// jsonencode), so the compact JSON app-srv returns must not show as a diff.
const settingsKeyAuth = `
  client_auth_config = {
    token_endpoint_auth_method      = "private_key_jwt"
    token_endpoint_auth_signing_alg = "RS256"
    jwks = <<-EOT
      {
        "keys": [ { "kty": "RSA", "kid": "k1", "use": "sig", "n": "abc", "e": "AQAB" } ]
      }
    EOT
  }`

const settingsAll = settingsOwnership + settingsKeyAuth + `
  application_type            = "WEB"
  jwe_enabled                 = true
  authorization_details_types = ["payment_initiation"]
  oidc_client_metadata = {
    initiate_login_uri                  = "https://app.example.com/login"
    client_uri                          = "https://app.example.com"
    backchannel_logout_uri              = "https://app.example.com/bc-logout"
    backchannel_logout_session_required = true
  }
  opt_client_settings = {
    subject_type                 = "pairwise"
    sector_identifier_uri        = "https://app.example.com/sector.json"
    id_token_signed_response_alg = "RS256"
    require_auth_time            = true
  }
  par_config = {
    enabled                               = true
    require_pushed_authorization_requests = false
    par_lifetime_in_seconds               = 600
  }
  dpop_config = { dpop_bound_access_tokens = false }
  ciba_config = {
    backchannel_token_delivery_mode          = "ping"
    backchannel_client_notification_endpoint = "https://app.example.com/ciba"
  }
  native_to_web_sso_settings = { allowed_native_clients = ["native-1"] }
  authentication_setup = {
    allow_guest_login        = true
    allow_guest_login_groups = [{ group_id = "guests", roles = ["viewer"], default_roles = ["viewer"] }]
  }`

// appSrvOmitEmpty drops what app-srv can't store (non-pointer omitempty fields).
func appSrvOmitEmpty(app map[string]any) {
	if par, ok := app["par_config"].(map[string]any); ok && par["require_pushed_authorization_requests"] == false {
		delete(par, "require_pushed_authorization_requests")
	}
	if dpop, ok := app["dpop_config"].(map[string]any); ok && dpop["dpop_bound_access_tokens"] == false {
		delete(dpop, "dpop_bound_access_tokens")
	}
}

// TestAppConfigurationMock_ManagesAdditionalSettings covers #2610: the app settings that were
// only kept on update (OIDC client metadata, client keys, JWE, PAR, DPoP, CIBA, native-to-web SSO,
// contacts, guest login groups, ...) can be set with Terraform, show Admin UI changes as drift,
// and keep their value when removed from the configuration.
func TestAppConfigurationMock_ManagesAdditionalSettings(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	m.normalize = appSrvOmitEmpty
	name := "cidaas_app_configuration.test"
	const id = "client-1"
	cfg := settingsConfig(server.URL, settingsAll)
	stored := func() resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			m.expectStoredJSON(id, "application_type", `"WEB"`),
			m.expectStoredJSON(id, "jwe_enabled", `true`),
			m.expectStoredJSON(id, "authorizationDetailsTypes", `["payment_initiation"]`),
			m.expectStoredJSON(id, "oidc_client_metadata", `{"initiate_login_uri":"https://app.example.com/login",`+
				`"client_uri":"https://app.example.com","backchannel_logout_uri":"https://app.example.com/bc-logout",`+
				`"backchannel_logout_session_required":true}`),
			m.expectStoredJSON(id, "par_config", `{"enabled":true,"par_lifetime_in_seconds":600}`),
			m.expectStoredJSON(id, "dpop_config", `{}`),
			m.expectStoredJSON(id, "ciba_config", `{"backchannel_token_delivery_mode":"ping",`+
				`"backchannel_client_notification_endpoint":"https://app.example.com/ciba"}`),
			m.expectStoredJSON(id, "native_to_web_sso_settings", `{"allowed_native_clients":["native-1"]}`),
			m.expectStoredJSON(id, "client_auth_config", `{"token_endpoint_auth_method":"private_key_jwt",`+
				`"token_endpoint_auth_signing_alg":"RS256","jwks":{"keys":[{"kty":"RSA","kid":"k1","use":"sig","n":"abc","e":"AQAB"}]}}`),
		)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					stored(),
					resource.TestCheckResourceAttr(name, "oidc_client_metadata.initiate_login_uri", "https://app.example.com/login"),
					resource.TestCheckResourceAttr(name, "par_config.require_pushed_authorization_requests", "false"),
					resource.TestCheckResourceAttr(name, "dpop_config.dpop_bound_access_tokens", "false"),
					resource.TestCheckResourceAttr(name, "ownership_details.contacts.0", "owner@example.com"),
					resource.TestCheckResourceAttr(name, "authentication_setup.allow_guest_login_groups.0.group_id", "guests"),
					resource.TestCheckResourceAttr(name, "client_auth_config.token_endpoint_auth_signing_alg", "RS256"),
				),
			},
			// No drift: app-srv drops false / 0 and returns compact JSON for jwks.
			{Config: cfg, PlanOnly: true},
			{
				// An Admin UI change of a managed value shows as a diff and apply sets it back.
				PreConfig: func() {
					m.setField(id, []string{"oidc_client_metadata", "initiate_login_uri"}, "https://ui.example.com/login")
					m.setField(id, []string{"opt_client_settings", "registration_access_token"}, "dcr-token")
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					stored(),
					// Dynamic client registration values are not modelled and stay.
					m.expectStoredJSON(id, "opt_client_settings", `{"subject_type":"pairwise",`+
						`"sector_identifier_uri":"https://app.example.com/sector.json","id_token_signed_response_alg":"RS256",`+
						`"require_auth_time":true,"registration_access_token":"dcr-token"}`),
				),
			},
			{
				// Removed from the configuration: the values on the app are kept, no diff.
				Config: settingsConfig(server.URL, `
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// An unrelated change keeps them on the app too.
				Config: settingsConfig(server.URL, `
  client_display_name = "Renamed"
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					stored(),
					m.expectStoredJSON(id, "client_display_name", `"Renamed"`),
					resource.TestCheckResourceAttr(name, "ownership_details.contacts.0", "owner@example.com"),
				),
			},
			{
				ResourceName:                         name,
				ImportState:                          true,
				ImportStateId:                        id,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "client_id",
				// jwks is re-encoded on import (no prior formatting to keep).
				ImportStateVerifyIgnore: []string{"client_auth_config.jwks"},
			},
			{
				// Explicit values clear what Terraform manages.
				Config: settingsConfig(server.URL, settingsOwnership+`
  client_auth_config = {
    token_endpoint_auth_method      = "client_secret_basic"
    token_endpoint_auth_signing_alg = ""
    jwks                            = ""
  }
  jwe_enabled                 = false
  authorization_details_types = []
  oidc_client_metadata        = { initiate_login_uri = "", client_uri = "", backchannel_logout_uri = "" }
  ciba_config                 = { backchannel_token_delivery_mode = "", backchannel_client_notification_endpoint = "" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "jwe_enabled", `false`),
					m.expectStoredJSON(id, "authorizationDetailsTypes", `null`),
					m.expectStoredJSON(id, "oidc_client_metadata", `{"backchannel_logout_session_required":true}`),
					m.expectStoredJSON(id, "ciba_config", `{}`),
					m.expectStoredJSON(id, "client_auth_config", `{"token_endpoint_auth_method":"client_secret_basic"}`),
				),
			},
		},
	})
}

// TestAppConfigurationMock_SettingsRulesAtPlan checks the app-srv rules for the new settings at
// plan time.
func TestAppConfigurationMock_SettingsRulesAtPlan(t *testing.T) {
	_, server := newMockAppConfigurationAPI(t)
	cases := []struct {
		name, extra string
		want        *regexp.Regexp
	}{
		{"private_key_jwt without keys", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "private_key_jwt" }`, regexp.MustCompile(`requires the client's public keys`)},
		{"jwks and jwks_uri", settingsOwnership + `
  client_auth_config = {
    token_endpoint_auth_method = "private_key_jwt"
    jwks_uri                   = "https://app.example.com/jwks"
    jwks                       = jsonencode({ keys = [{ kty = "RSA", n = "a", e = "AQAB" }] })
  }`, regexp.MustCompile(`mutually exclusive`)},
		{"jwks_uri not https", settingsOwnership + `
  client_auth_config = {
    token_endpoint_auth_method = "private_key_jwt"
    jwks_uri                   = "http://app.example.com/jwks"
  }`, regexp.MustCompile(`must be an HTTPS URL`)},
		{"invalid jwks", settingsOwnership + `
  client_auth_config = {
    token_endpoint_auth_method = "private_key_jwt"
    jwks                       = jsonencode({ abc = "name" })
  }`, regexp.MustCompile(`Invalid jwks`)},
		{"tls_client_auth without mtls", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "tls_client_auth" }`, regexp.MustCompile(`requires mtls.identifier`)},
		{"jwe without keys", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "client_secret_basic" }
  jwe_enabled        = true`, regexp.MustCompile(`jwe_enabled requires the client's public keys`)},
		{"ciba for public client", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "none" }
  pkce               = { require_pkce = true }
  ciba_config        = { backchannel_token_delivery_mode = "poll" }`, regexp.MustCompile(`CIBA requires a confidential client`)},
		{"ciba poll with endpoint", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "client_secret_basic" }
  ciba_config = {
    backchannel_token_delivery_mode          = "poll"
    backchannel_client_notification_endpoint = "https://app.example.com/ciba"
  }`, regexp.MustCompile(`not allowed for poll`)},
		{"ciba ping without endpoint", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "client_secret_basic" }
  ciba_config        = { backchannel_token_delivery_mode = "ping" }`, regexp.MustCompile(`HTTPS endpoint required for ping`)},
		{"par lifetime out of range", settingsOwnership + `
  client_auth_config = { token_endpoint_auth_method = "client_secret_basic" }
  par_config         = { par_lifetime_in_seconds = 30 }`, regexp.MustCompile(`(?s)between\s+60\s+and\s+3600`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      settingsConfig(server.URL, tc.extra),
					PlanOnly:    true,
					ExpectError: tc.want,
				}},
			})
		})
	}
}

// TestAppConfigurationMock_KeptCibaDoesNotBlockPublicPlan: leftover ciba on a public app
// (apps-srv / Admin UI defaults) must not fail plan when ciba_config is omitted — required for
// empty plan after moved block (#2655). Explicit ciba_config in HCL still errors (cases above).
func TestAppConfigurationMock_KeptCibaDoesNotBlockPublicPlan(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	const id = "client-1"
	cfg := preserveConfig(server.URL, `["openid"]`, spaFlowAttrs)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() {
					m.setTopField(id, "ciba_config", map[string]any{
						"backchannel_token_delivery_mode": "poll",
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
