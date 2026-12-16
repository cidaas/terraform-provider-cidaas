package app_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// setTopField simulates an Admin UI / API change made outside Terraform.
func (m *mockAppConfigurationAPI) setTopField(clientID, key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.apps[clientID][key] = value
}

// expectStoredJSON compares a stored field with the JSON value want ("null" when absent).
func (m *mockAppConfigurationAPI) expectStoredJSON(clientID, key, want string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		m.mu.Lock()
		got, ok := m.apps[clientID][key]
		m.mu.Unlock()
		if !ok {
			got = nil
		}
		// Normalize both sides through encoding/json so key order and number types don't matter.
		gotRaw, _ := json.Marshal(got)
		var gotV, wantV any
		_ = json.Unmarshal(gotRaw, &gotV)
		if err := json.Unmarshal([]byte(want), &wantV); err != nil {
			return fmt.Errorf("bad want JSON %q: %w", want, err)
		}
		if !reflect.DeepEqual(gotV, wantV) {
			return fmt.Errorf("stored %s = %s, want %s", key, gotRaw, want)
		}
		return nil
	}
}

// spaFlowAttrs are the SINGLE_PAGE flow attributes app-srv requires on create.
const spaFlowAttrs = `
  grant_types    = ["authorization_code"]
  response_types = ["code"]
  redirect_uris  = { redirect_uris = ["https://example.com/cb"] }`

func preserveConfig(baseURL, scopes, extra string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_app_configuration" "test" {
  client_name = "preserve-app"
  client_type = "SINGLE_PAGE"
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }
  client_auth_config = { token_endpoint_auth_method = "none" }
  oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }
  scopes = {
    allowed_scopes = %s
  }
  %s
}
`, baseURL, scopes, extra)
}

// TestAppConfigurationMock_PreservesFieldsSetOutsideTerraform reproduces the customer report:
// application_meta_data, client_display_name, identity providers (social/custom), webfinger and
// additional_access_token_payload set in the Admin UI were wiped by an unrelated terraform apply,
// because PUT /app-srv/apps/{id} is a full replace.
func TestAppConfigurationMock_PreservesFieldsSetOutsideTerraform(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	const id = "client-1"
	netID := `{"https://crms.netid.de/properties/tapp_id":"tapp-1"}`
	uiIdentityProviders := `{"providers":[{"provider_id":"google-social"},{"provider_id":"custom-oidc","isProviderVisible":false}],` +
		`"webfinger":"user_and_domain_based_redirection","net_id":` + netID + `}`
	uiMeta := `{"team":"payments","rfc7591":{"logo_uri":"https://example.com/logo.png"}}`
	unmodeled := `{"require_par":true}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: preserveConfig(server.URL, `["openid"]`, spaFlowAttrs),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "client_display_name", ""),
					resource.TestCheckResourceAttr(name, "application_meta_data.%", "0"),
					resource.TestCheckNoResourceAttr(name, "identity_providers"),
				),
			},
			{
				// Admin UI changes, then an unrelated change in Terraform: everything must survive.
				PreConfig: func() {
					var ip, meta, par any
					_ = json.Unmarshal([]byte(uiIdentityProviders), &ip)
					_ = json.Unmarshal([]byte(uiMeta), &meta)
					_ = json.Unmarshal([]byte(unmodeled), &par)
					m.setTopField(id, "client_display_name", "Payments Portal")
					m.setTopField(id, "application_meta_data", meta)
					m.setTopField(id, "identity_providers", ip)
					m.setTopField(id, "additional_access_token_payload", []any{"email"})
					m.setTopField(id, "par_config", par)
				},
				Config: preserveConfig(server.URL, `["openid", "profile"]`, spaFlowAttrs),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "scopes.allowed_scopes.#", "2"),
					m.expectStoredJSON(id, "client_display_name", `"Payments Portal"`),
					m.expectStoredJSON(id, "application_meta_data", uiMeta),
					// is_provider_visible defaults to true, so the implicit "visible" becomes explicit.
					m.expectStoredJSON(id, "identity_providers", `{"providers":[{"provider_id":"google-social","isProviderVisible":true},`+
						`{"provider_id":"custom-oidc","isProviderVisible":false}],"webfinger":"user_and_domain_based_redirection","net_id":`+netID+`}`),
					m.expectStoredJSON(id, "additional_access_token_payload", `["email"]`),
					m.expectStoredJSON(id, "par_config", unmodeled),
					resource.TestCheckResourceAttr(name, "client_display_name", "Payments Portal"),
					resource.TestCheckResourceAttr(name, "application_meta_data.%", "1"),
					resource.TestCheckResourceAttr(name, "application_meta_data.team", "payments"),
					resource.TestCheckResourceAttr(name, "identity_providers.providers.#", "2"),
					resource.TestCheckResourceAttr(name, "identity_providers.providers.1.is_provider_visible", "false"),
					resource.TestCheckResourceAttr(name, "identity_providers.webfinger", "user_and_domain_based_redirection"),
					resource.TestCheckResourceAttr(name, "additional_access_token_payload.#", "1"),
				),
			},
			{
				// Managing the fields in Terraform replaces only the managed parts.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, spaFlowAttrs+`
  client_display_name   = "Payments"
  application_meta_data = { team = "billing", owner = "ops" }
  identity_providers = {
    providers = [{ provider_id = "google-social" }]
    webfinger = "domain_based_redirection"
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "client_display_name", `"Payments"`),
					m.expectStoredJSON(id, "application_meta_data",
						`{"team":"billing","owner":"ops","rfc7591":{"logo_uri":"https://example.com/logo.png"}}`),
					m.expectStoredJSON(id, "identity_providers",
						`{"providers":[{"provider_id":"google-social","isProviderVisible":true}],"webfinger":"domain_based_redirection","net_id":`+netID+`}`),
					m.expectStoredJSON(id, "par_config", unmodeled),
					resource.TestCheckResourceAttr(name, "application_meta_data.%", "2"),
				),
			},
			{
				ResourceName:                         name,
				ImportState:                          true,
				ImportStateId:                        id,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "client_id",
			},
			{
				// Explicit empty values clear what Terraform manages; cidaas-owned parts stay.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, spaFlowAttrs+`
  client_display_name   = ""
  application_meta_data = {}
  identity_providers    = { providers = [], webfinger = "" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "client_display_name", `null`),
					m.expectStoredJSON(id, "application_meta_data", `{"rfc7591":{"logo_uri":"https://example.com/logo.png"}}`),
					m.expectStoredJSON(id, "identity_providers", `{"net_id":`+netID+`}`),
					m.expectStoredJSON(id, "par_config", unmodeled),
					resource.TestCheckResourceAttr(name, "client_display_name", ""),
					resource.TestCheckResourceAttr(name, "application_meta_data.%", "0"),
					resource.TestCheckResourceAttr(name, "identity_providers.providers.#", "0"),
				),
			},
			{
				// No permanent diff after clearing.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, spaFlowAttrs+`
  client_display_name   = ""
  application_meta_data = {}
  identity_providers    = { providers = [], webfinger = "" }`),
				PlanOnly: true,
			},
		},
	})
}

// TestAppConfigurationMock_KeepsManagedSectionsNotInConfig covers the QC finding on #2610: values set in
// the Admin UI for modelled sections (redirect URLs, scopes, grant/response types, token lifetimes,
// authentication setup, hosted page layout, user setup) were wiped when the .tf did not set them.
// Values the .tf does set still win (normal Terraform drift correction).
func TestAppConfigurationMock_KeepsManagedSectionsNotInConfig(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	const id = "client-1"
	managed := `
  grant_types    = ["authorization_code"]
  response_types = ["code"]
  redirect_uris   = { redirect_uris = ["https://app.example.com/cb"] }
  token_lifetimes = { token_lifetime_in_seconds = 3600 }`
	uiRedirects := `{"redirect_uris":["https://app.example.com/cb","https://ui.example.com/cb"],` +
		`"allowed_logout_urls":["https://app.example.com/logout"],"allowed_web_origins":["https://app.example.com"],` +
		`"post_logout_redirect_uris":["https://app.example.com/bye"]}`
	uiLifetimes := `{"token_lifetime_in_seconds":7200,"refresh_token_lifetime_in_seconds":86400,` +
		`"id_token_lifetime_in_seconds":1800,"code_lifetime_in_seconds":300}`
	uiAuthSetup := `{"allow_guest_login":true,"is_remember_me_selected":true,"auto_login_after_register":true,` +
		`"login_spi":{"enable_login_spi":true,"spi_url":"https://spi.example.com"}}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: preserveConfig(server.URL, `["openid"]`, managed)},
			{
				PreConfig: func() {
					var redirects, lifetimes, auth any
					_ = json.Unmarshal([]byte(uiRedirects), &redirects)
					_ = json.Unmarshal([]byte(uiLifetimes), &lifetimes)
					_ = json.Unmarshal([]byte(uiAuthSetup), &auth)
					m.setTopField(id, "redirect_uris", redirects)
					m.setTopField(id, "token_lifetimes", lifetimes)
					m.setTopField(id, "authentication_setup", auth)
					m.setTopField(id, "scopes", map[string]any{"allowed_scopes": []any{"openid"}, "default_scopes": []any{"openid"}})
					m.setTopField(id, "grant_types", []any{"authorization_code", "refresh_token"})
					m.setTopField(id, "hosted_pages_layout_id", "layout-ui")
					m.setTopField(id, "user_setup_id", "setup-ui")
				},
				Config: preserveConfig(server.URL, `["openid", "profile"]`, managed),
				Check: resource.ComposeAggregateTestCheckFunc(
					// .tf values win over the UI edit.
					m.expectStoredJSON(id, "grant_types", `["authorization_code"]`),
					// Sub-fields the .tf does not set keep the UI value.
					m.expectStoredJSON(id, "redirect_uris", `{"redirect_uris":["https://app.example.com/cb"],`+
						`"allowed_logout_urls":["https://app.example.com/logout"],"allowed_web_origins":["https://app.example.com"],`+
						`"post_logout_redirect_uris":["https://app.example.com/bye"]}`),
					m.expectStoredJSON(id, "token_lifetimes", `{"token_lifetime_in_seconds":3600,"refresh_token_lifetime_in_seconds":86400,`+
						`"id_token_lifetime_in_seconds":1800,"code_lifetime_in_seconds":300}`),
					m.expectStoredJSON(id, "scopes", `{"allowed_scopes":["openid","profile"],"default_scopes":["openid"]}`),
					m.expectStoredJSON(id, "authentication_setup", uiAuthSetup),
					m.expectStoredJSON(id, "hosted_pages_layout_id", `"layout-ui"`),
					m.expectStoredJSON(id, "user_setup_id", `"setup-ui"`),
					resource.TestCheckResourceAttr(name, "authentication_setup.login_spi.spi_url", "https://spi.example.com"),
					resource.TestCheckResourceAttr(name, "hosted_pages_layout_id", "layout-ui"),
				),
			},
			// No permanent diff for the kept values.
			{Config: preserveConfig(server.URL, `["openid", "profile"]`, managed), PlanOnly: true},
			{
				// Removing grant_types / response_types from the .tf keeps the stored values.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, `
  redirect_uris   = { redirect_uris = ["https://app.example.com/cb"] }
  token_lifetimes = { token_lifetime_in_seconds = 3600 }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "grant_types", `["authorization_code"]`),
					m.expectStoredJSON(id, "response_types", `["code"]`),
				),
			},
			{
				// Explicit empty values clear them.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, `
  redirect_uris = {
    redirect_uris       = ["https://app.example.com/cb"]
    allowed_logout_urls = []
  }
  hosted_pages_layout_id = ""
  user_setup_id          = ""`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "hosted_pages_layout_id", `null`),
					m.expectStoredJSON(id, "user_setup_id", `null`),
					resource.TestCheckResourceAttr(name, "redirect_uris.allowed_logout_urls.#", "0"),
					resource.TestCheckResourceAttr(name, "redirect_uris.allowed_web_origins.#", "1"),
				),
			},
		},
	})
}

// TestAppConfigurationMock_KeepsEnabledAuthMethodAndWebfinger: enabled, client_auth_config and
// identity_providers.webfinger set in the Admin UI are kept when the .tf does not set them
// (found in the live SPA test of #2610: omitting client_auth_config on update made app-srv reject
// the PUT for a PKCE app, and enabled = false was switched back to true).
func TestAppConfigurationMock_KeepsEnabledAuthMethodAndWebfinger(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	const id = "client-1"
	withProviders := spaFlowAttrs + `
  identity_providers = { providers = [{ provider_id = "google-social" }] }`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: preserveConfig(server.URL, `["openid"]`, withProviders),
				Check:  resource.TestCheckResourceAttr(name, "enabled", "true"), // default on create
			},
			{
				PreConfig: func() {
					m.setTopField(id, "enabled", false)
					m.setTopField(id, "identity_providers", map[string]any{
						"providers": []any{map[string]any{"provider_id": "google-social", "isProviderVisible": true}},
						"webfinger": "no_redirection",
					})
				},
				Config: preserveConfig(server.URL, `["openid", "profile"]`, withProviders),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "enabled", `false`),
					m.expectStoredJSON(id, "identity_providers",
						`{"providers":[{"provider_id":"google-social","isProviderVisible":true}],"webfinger":"no_redirection"}`),
					resource.TestCheckResourceAttr(name, "enabled", "false"),
					resource.TestCheckResourceAttr(name, "identity_providers.webfinger", "no_redirection"),
				),
			},
			{Config: preserveConfig(server.URL, `["openid", "profile"]`, withProviders), PlanOnly: true},
			{
				// client_auth_config omitted on update: the stored auth method is sent back.
				Config: strings.Replace(preserveConfig(server.URL, `["openid", "profile"]`, withProviders),
					`client_auth_config = { token_endpoint_auth_method = "none" }`, "", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "client_auth_config", `{"token_endpoint_auth_method":"none"}`),
					resource.TestCheckResourceAttr(name, "client_auth_config.token_endpoint_auth_method", "none"),
				),
			},
			{
				// Explicit values still win.
				Config: preserveConfig(server.URL, `["openid", "profile"]`, spaFlowAttrs+`
  enabled            = true
  identity_providers = { providers = [{ provider_id = "google-social" }], webfinger = "" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					m.expectStoredJSON(id, "enabled", `true`),
					m.expectStoredJSON(id, "identity_providers", `{"providers":[{"provider_id":"google-social","isProviderVisible":true}]}`),
				),
			},
		},
	})
}

// TestAppConfigurationMock_OAuth21RulesOnUpdate: on update, implicit / password / token are
// rejected at plan when the stored app is OAuth 2.1 (app-srv would return 400), and allowed for
// an app switched to OAuth 2.0 in the Admin UI.
func TestAppConfigurationMock_OAuth21RulesOnUpdate(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	const id = "client-1"
	withImplicit := strings.Replace(spaFlowAttrs, `grant_types    = ["authorization_code"]`,
		`grant_types    = ["authorization_code", "implicit"]`, 1)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: preserveConfig(server.URL, `["openid"]`, spaFlowAttrs),
			},
			{
				PreConfig:   func() { m.setTopField(id, "oauth_standard", "OAuth2.1") },
				Config:      preserveConfig(server.URL, `["openid"]`, withImplicit),
				ExpectError: regexp.MustCompile(`OAuth 2.1 forbids grant type implicit`),
			},
			{
				PreConfig: func() { m.setTopField(id, "oauth_standard", "OAuth2.0") },
				Config:    preserveConfig(server.URL, `["openid"]`, withImplicit),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "oauth_standard", "OAuth2.0"),
					m.expectStoredJSON(id, "grant_types", `["authorization_code","implicit"]`),
					m.expectStoredJSON(id, "oauth_standard", `"OAuth2.0"`),
				),
			},
		},
	})
}
