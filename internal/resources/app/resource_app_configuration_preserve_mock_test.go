package app_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// setField simulates an Admin UI / API change made outside Terraform.
func (m *mockAppConfigurationAPI) setField(clientID, key string, value any) {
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
				Config: preserveConfig(server.URL, `["openid"]`, ""),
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
					m.setField(id, "client_display_name", "Payments Portal")
					m.setField(id, "application_meta_data", meta)
					m.setField(id, "identity_providers", ip)
					m.setField(id, "additional_access_token_payload", []any{"email"})
					m.setField(id, "par_config", par)
				},
				Config: preserveConfig(server.URL, `["openid", "profile"]`, ""),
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
				Config: preserveConfig(server.URL, `["openid", "profile"]`, `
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
				Config: preserveConfig(server.URL, `["openid", "profile"]`, `
  client_display_name   = ""
  application_meta_data = {}
  identity_providers    = { providers = [] }`),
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
				Config: preserveConfig(server.URL, `["openid", "profile"]`, `
  client_display_name   = ""
  application_meta_data = {}
  identity_providers    = { providers = [] }`),
				PlanOnly: true,
			},
		},
	})
}
