package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// Mock tests for #2655: `moved` from cidaas_app to cidaas_app_configuration, end to end with the
// Terraform CLI. Step 1 creates a cidaas_app through the legacy v1 API (/apps-srv/clients), step 2
// replaces it with cidaas_app_configuration + a moved block. Like app-srv, the mock keeps one app
// for both APIs, so the v3 Read after the move sees the app cidaas_app created.

// serveLegacy mimics the legacy v1 API used by cidaas_app. Called by serve with m.mu held.
func (m *mockAppConfigurationAPI) serveLegacy(w http.ResponseWriter, r *http.Request, respond func(int, any), fail func(int, string)) {
	if m.legacy == nil {
		m.legacy = map[string]map[string]any{}
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	clientID := strings.Trim(strings.TrimPrefix(r.URL.Path, "/apps-srv/clients"), "/")
	switch r.Method {
	case http.MethodPost:
		id := fmt.Sprintf("legacy-%d", len(m.legacy)+1)
		body["client_id"], body["_id"], body["id"] = id, id, id
		v3 := legacyToV3(id, body)
		// The legacy response carries the app's current secret (app-srv legacyClientSecret).
		if secrets, _ := v3["client_secrets"].([]any); len(secrets) > 0 {
			body["client_secret"] = secrets[0].(map[string]any)["client_secret"]
		} else {
			delete(body, "client_secret")
		}
		m.legacy[id] = body
		m.apps[id] = v3
		respond(http.StatusOK, body)
	case http.MethodGet:
		app, ok := m.legacy[clientID]
		if _, inV3 := m.apps[clientID]; !ok || !inV3 {
			fail(http.StatusNotFound, "app not found")
			return
		}
		respond(http.StatusOK, app)
	case http.MethodPut:
		id, _ := body["client_id"].(string)
		if _, ok := m.legacy[id]; !ok {
			fail(http.StatusNotFound, "app not found")
			return
		}
		body["client_secret"] = m.legacy[id]["client_secret"]
		m.legacy[id] = body
		respond(http.StatusOK, body)
	case http.MethodDelete:
		delete(m.legacy, clientID)
		delete(m.apps, clientID)
		respond(http.StatusOK, true)
	}
}

// legacyToV3 builds the v3 document app-srv stores for a legacy create (migration mapper +
// create defaults): the v1 fields map to their v3 sub-documents, and the legacy secret (supplied
// or generated for client_secret_* methods) becomes the only entry of client_secrets.
func legacyToV3(id string, l map[string]any) map[string]any {
	method, _ := l["token_endpoint_auth_method"].(string)
	if method == "" {
		method = "client_secret_basic" // app-model default for a legacy app without a method
	}
	v3 := map[string]any{
		"_id": id, "client_id": id, "created_time": "2026-01-01T00:00:00Z",
		"client_name":    l["client_name"],
		"client_type":    l["client_type"],
		"grant_types":    l["grant_types"],
		"response_types": l["response_types"],
		"owner_ship_details": map[string]any{
			"company_name": l["company_name"], "company_address": l["company_address"], "company_website": l["company_website"],
		},
		"scopes":             map[string]any{"allowed_scopes": l["allowed_scopes"]},
		"client_auth_config": map[string]any{"token_endpoint_auth_method": method},
		"signing_key_config": map[string]any{"active_kid": "kid-1"},
		// app-model appOwnerToBasetype: every legacy app that isn't an admin app is owner "client".
		"owner": "client",
		// app-model appv1.NewAppAccessor gives every legacy app this CIBA default, public clients
		// included (app-srv app_handler.go builds legacy creates from it).
		"ciba_config": map[string]any{"backchannel_token_delivery_mode": "poll"},
	}
	redirects := map[string]any{}
	for _, k := range []string{"redirect_uris", "allowed_logout_urls"} {
		if v, _ := l[k].([]any); len(v) > 0 {
			redirects[k] = v
		}
	}
	if u, _ := l["initiate_login_uri"].(string); u != "" {
		v3["oidc_client_metadata"] = map[string]any{"initiate_login_uri": u}
	}
	if len(redirects) > 0 {
		v3["redirect_uris"] = redirects
	}
	if strings.HasPrefix(method, "client_secret_") {
		secret, _ := l["client_secret"].(string)
		if secret == "" {
			secret = "legacy-secret-" + id
		}
		v3["client_secrets"] = []any{map[string]any{
			"secret_id": "secret-legacy", "client_secret": secret, "client_secret_issued_at": "2026-01-01T00:00:00Z",
		}}
	}
	applyOAuthStandardDefault(v3)
	applyCreateDefaults(v3)
	return v3
}

const mockProviderBlock = `
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}
`

// legacyAppConfig is the cidaas_app config of step 1. extra is added inside the resource block.
func legacyAppConfig(baseURL, clientType, method, extra string) string {
	grants := `["authorization_code"]`
	if clientType == "REGULAR_WEB" {
		grants = `["authorization_code", "refresh_token"]`
	}
	return fmt.Sprintf(mockProviderBlock+`
resource "cidaas_app" "test" {
  client_name                = "moved-app"
  client_type                = %q
  company_name               = "Co"
  company_address            = "Addr"
  company_website            = "https://example.com"
  redirect_uris              = ["https://example.com/cb"]
  allowed_logout_urls        = ["https://example.com"]
  allowed_scopes             = ["openid"]
  response_types             = ["code"]
  grant_types                = %s
  token_endpoint_auth_method = %q
  initiate_login_uri         = "https://example.com/login"
  %s
}
`, baseURL, clientType, grants, method, extra)
}

// movedAppConfig is the matching cidaas_app_configuration (step 2) plus the moved block.
func movedAppConfig(baseURL, clientType, method, extra string) string {
	grants := `["authorization_code"]`
	if clientType == "REGULAR_WEB" {
		grants = `["authorization_code", "refresh_token"]`
	}
	return fmt.Sprintf(mockProviderBlock+`
resource "cidaas_app_configuration" "test" {
  client_name    = "moved-app"
  client_type    = %q
  grant_types    = %s
  response_types = ["code"]

  client_auth_config = { token_endpoint_auth_method = %q }
  redirect_uris = {
    redirect_uris       = ["https://example.com/cb"]
    allowed_logout_urls = ["https://example.com"]
  }
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }
  scopes = { allowed_scopes = ["openid"] }
  oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }
  %s
}

moved {
  from = cidaas_app.test
  to   = cidaas_app_configuration.test
}
`, baseURL, clientType, grants, method, extra)
}

var moveVersionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)}

// noNewApp checks that the move created no v3 app (no duplicate) and sent no PUT.
func noNewApp(m *mockAppConfigurationAPI) resource.TestCheckFunc {
	return func(*terraform.State) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.creates != 0 {
			return fmt.Errorf("the move must not create an app, got %d creates", m.creates)
		}
		if len(m.puts) != 0 {
			return fmt.Errorf("an empty move must not update the app, got %d PUTs", len(m.puts))
		}
		return nil
	}
}

// captureAttr stores attribute key of resource name into *dst.
func captureAttr(name, key string, dst *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		*dst = rs.Primary.Attributes[key]
		return nil
	}
}

func attrEquals(name, key string, want *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		if got := rs.Primary.Attributes[key]; got != *want {
			return fmt.Errorf("%s.%s = %q, want %q (unchanged by the move)", name, key, got, *want)
		}
		return nil
	}
}

var movedEmptyPlan = resource.ConfigPlanChecks{
	PreApply: []plancheck.PlanCheck{
		plancheck.ExpectEmptyPlan(),
		plancheck.ExpectResourceAction("cidaas_app_configuration.test", plancheck.ResourceActionNoop),
	},
}

// TestAppConfigurationMock_MoveFromLegacyApp_PublicClient: ticket test cases 1, 2, 7. A public SPA
// moves with an empty plan, keeps its client_id and has no client_secret.
func TestAppConfigurationMock_MoveFromLegacyApp_PublicClient(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				Check:  captureAttr("cidaas_app.test", "client_id", &clientID),
			},
			{
				Config:           movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					attrEquals("cidaas_app_configuration.test", "client_id", &clientID),
					resource.TestCheckNoResourceAttr("cidaas_app_configuration.test", "client_secret"),
					noNewApp(m),
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_GeneratedSecretKept: ticket test case 3. A confidential
// app keeps client_id and its app-srv generated client_secret; nothing is rotated.
func TestAppConfigurationMock_MoveFromLegacyApp_GeneratedSecretKept(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID, secret string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureAttr("cidaas_app.test", "client_id", &clientID),
					captureAttr("cidaas_app.test", "client_secret", &secret),
					resource.TestCheckResourceAttrSet("cidaas_app.test", "client_secret"),
				),
			},
			{
				Config:           movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					attrEquals("cidaas_app_configuration.test", "client_id", &clientID),
					attrEquals("cidaas_app_configuration.test", "client_secret", &secret),
					resource.TestCheckResourceAttr("cidaas_app_configuration.test", "client_secrets.#", "1"),
					noNewApp(m),
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_CustomSecretKept: ticket test case 8. A legacy app with
// its own client_secret keeps it after the move (the HCL leaves client_secret out).
func TestAppConfigurationMock_MoveFromLegacyApp_CustomSecretKept(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	const own = "own-legacy-secret-0123456789abcdef"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", fmt.Sprintf("client_secret = %q", own)),
				Check:  resource.TestCheckResourceAttr("cidaas_app.test", "client_secret", own),
			},
			{
				Config:           movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("cidaas_app_configuration.test", "client_secret", own),
					noNewApp(m),
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_MissingApp: ticket test cases 2 and 5. The app was
// deleted before the move: the plan fails with a clear error and no app is created.
func TestAppConfigurationMock_MoveFromLegacyApp_MissingApp(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				Check:  captureAttr("cidaas_app.test", "client_id", &clientID),
			},
			{
				// Deleted in app-srv only (Admin UI / API); the legacy state still has it.
				PreConfig:   func() { m.removeApp(clientID) },
				Config:      movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				ExpectError: regexp.MustCompile(`App moved from cidaas_app not found`),
			},
			{
				// Same move again: still an error, still no create (the state was not changed).
				Config:      movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				ExpectError: regexp.MustCompile(`App moved from cidaas_app not found`),
			},
			{
				// Cleanup as in the acceptance test: drop the leftover cidaas_app without an API call.
				Config: fmt.Sprintf(mockProviderBlock, server.URL) + `
removed {
  from = cidaas_app.test
  lifecycle {
    destroy = false
  }
}
`,
				Check: noNewApp(m),
			},
		},
		CheckDestroy: noNewApp(m),
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_MultipleInstances: every instance of a resource with
// count moves (for_each works the same; the test harness's state shim can't address string keys).
func TestAppConfigurationMock_MoveFromLegacyApp_MultipleInstances(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	legacy := strings.Replace(legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`resource "cidaas_app" "test" {
  client_name                = "moved-app"`,
		`resource "cidaas_app" "test" {
  count                      = 2
  client_name                = "moved-app-${count.index}"`, 1)
	moved := strings.Replace(movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`resource "cidaas_app_configuration" "test" {
  client_name    = "moved-app"`,
		`resource "cidaas_app_configuration" "test" {
  count          = 2
  client_name    = "moved-app-${count.index}"`, 1)
	var id0, id1 string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacy,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureAttr("cidaas_app.test.0", "client_id", &id0),
					captureAttr("cidaas_app.test.1", "client_id", &id1),
				),
			},
			{
				Config: moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction("cidaas_app_configuration.test[0]", plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction("cidaas_app_configuration.test[1]", plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					attrEquals("cidaas_app_configuration.test.0", "client_id", &id0),
					attrEquals("cidaas_app_configuration.test.1", "client_id", &id1),
					noNewApp(m),
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_ReferencesAndUIFields: ticket test cases 1 and 4.
//   - hosted_pages_layout_id comes from app-srv and the HCL sets it as a reference to another
//     resource (resolved by Terraform Core): empty plan.
//   - Fields set in the Admin UI (display name, metadata) stay unchanged by the move, and by a later
//     in-place update (never a replace), which also keeps the secret.
func TestAppConfigurationMock_MoveFromLegacyApp_ReferencesAndUIFields(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	const layout = `
resource "terraform_data" "layout" {
  input = "layout-123"
}
`
	ref := `hosted_pages_layout_id = terraform_data.layout.output`
	var clientID, secret string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", "") + layout,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureAttr("cidaas_app.test", "client_id", &clientID),
					captureAttr("cidaas_app.test", "client_secret", &secret),
				),
			},
			{
				PreConfig: func() {
					// app-srv stores the layout id for the app; the Admin UI set more fields.
					m.setField(clientID, []string{"hosted_pages_layout_id"}, "layout-123")
					m.setField(clientID, []string{"client_display_name"}, "Display From UI")
					m.setField(clientID, []string{"application_meta_data"}, map[string]any{"team": "ui"})
					m.setField(clientID, []string{"webfinger"}, "no_redirection")
				},
				Config:           movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ref) + layout,
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("cidaas_app_configuration.test", "hosted_pages_layout_id", "layout-123"),
					resource.TestCheckResourceAttrPair("cidaas_app_configuration.test", "hosted_pages_layout_id", "terraform_data.layout", "output"),
					attrEquals("cidaas_app_configuration.test", "client_secret", &secret),
					noNewApp(m),
				),
			},
			{
				// A real change after the move is an in-place update of the same app.
				Config: strings.Replace(movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ref),
					`client_name    = "moved-app"`, `client_name    = "renamed-app"`, 1) + layout,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("cidaas_app_configuration.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					attrEquals("cidaas_app_configuration.test", "client_id", &clientID),
					attrEquals("cidaas_app_configuration.test", "client_secret", &secret),
					func(*terraform.State) error {
						if got := m.field(clientID, "client_name"); got != "renamed-app" {
							return fmt.Errorf("client_name = %v, want renamed-app", got)
						}
						for path, want := range map[string]any{
							"client_display_name": "Display From UI",
							"webfinger":           "no_redirection",
						} {
							if got := m.field(clientID, path); got != want {
								return fmt.Errorf("%s = %v after update, want %v (Admin UI value kept)", path, got, want)
							}
						}
						if md, _ := m.field(clientID, "application_meta_data").(map[string]any); md["team"] != "ui" {
							return fmt.Errorf("application_meta_data = %v after update, want team=ui", md)
						}
						m.mu.Lock()
						defer m.mu.Unlock()
						if m.creates != 0 {
							return fmt.Errorf("update must not create an app, got %d creates", m.creates)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_PublicClientLegacyCIBA: the legacy API gives every app
// backchannel_token_delivery_mode poll (app-model appv1.NewAppAccessor), public SPAs included, and
// app-srv rejects any CIBA setting on a public client on every v3 update. The move gives an empty
// plan (the leftover isn't shown), and the first later update succeeds and removes it.
func TestAppConfigurationMock_MoveFromLegacyApp_PublicClientLegacyCIBA(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureAttr("cidaas_app.test", "client_id", &clientID),
					func(*terraform.State) error {
						if got := m.field(clientID, "ciba_config", "backchannel_token_delivery_mode"); got != "poll" {
							return fmt.Errorf("mock must give the legacy app the CIBA default like app-srv, got %v", got)
						}
						return nil
					},
				),
			},
			{
				Config:           movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("cidaas_app_configuration.test", "ciba_config.backchannel_token_delivery_mode"),
					noNewApp(m),
				),
			},
			{
				// The first real change: app-srv would reject the PUT if the leftover were sent back.
				Config: strings.Replace(movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
					`client_name    = "moved-app"`, `client_name    = "renamed-app"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("cidaas_app_configuration.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: func(*terraform.State) error {
					if got := m.field(clientID, "client_name"); got != "renamed-app" {
						return fmt.Errorf("client_name = %v, want renamed-app", got)
					}
					if got := m.field(clientID, "ciba_config"); got != nil {
						return fmt.Errorf("the update must remove the leftover CIBA default, app has %v", got)
					}
					if put := m.lastPut(); put["ciba_config"] != nil {
						return fmt.Errorf("PUT must not send ciba_config for a public client, sent %v", put["ciba_config"])
					}
					return nil
				},
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_PublicToConfidential: a moved public SPA (leftover CIBA
// default not shown) switched to a confidential auth method: the leftover is removed, so the result
// matches the plan, and a secret is generated.
func TestAppConfigurationMock_MoveFromLegacyApp_PublicToConfidential(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID string
	confidential := strings.Replace(movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`client_auth_config = { token_endpoint_auth_method = "none" }`,
		`client_auth_config = { token_endpoint_auth_method = "client_secret_post" }`, 1)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				Check:  captureAttr("cidaas_app.test", "client_id", &clientID),
			},
			{
				Config:           movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
				ConfigPlanChecks: movedEmptyPlan,
			},
			{
				Config: confidential,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("cidaas_app_configuration.test", "client_auth_config.token_endpoint_auth_method", "client_secret_post"),
					resource.TestCheckResourceAttrSet("cidaas_app_configuration.test", "client_secret"),
					resource.TestCheckNoResourceAttr("cidaas_app_configuration.test", "ciba_config.backchannel_token_delivery_mode"),
					func(*terraform.State) error {
						if got := m.field(clientID, "ciba_config"); got != nil {
							return fmt.Errorf("leftover CIBA default must be removed, app has %v", got)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAppConfigurationMock_MoveFromLegacyApp_ConfidentialClientWithCIBA: CIBA is allowed for a
// confidential client, so such an app moves with an empty plan and keeps its CIBA setting.
func TestAppConfigurationMock_MoveFromLegacyApp_ConfidentialClientWithCIBA(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	var clientID string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{
				Config: legacyAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
				Check:  captureAttr("cidaas_app.test", "client_id", &clientID),
			},
			{
				PreConfig: func() {
					m.setField(clientID, []string{"ciba_config"}, map[string]any{"backchannel_token_delivery_mode": "poll"})
				},
				Config:           movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
				ConfigPlanChecks: movedEmptyPlan,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("cidaas_app_configuration.test", "ciba_config.backchannel_token_delivery_mode", "poll"),
					noNewApp(m),
				),
			},
		},
	})
}

// setSecrets replaces the app's v3 client_secrets and sets the value the legacy API shows as
// client_secret (app-srv computes it with legacyClientSecret), e.g. after a rotation in the Admin UI.
func (m *mockAppConfigurationAPI) setSecrets(clientID, legacyCurrent string, secrets ...map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]any, 0, len(secrets))
	for _, s := range secrets {
		list = append(list, s)
	}
	m.apps[clientID]["client_secrets"] = list
	m.legacy[clientID]["client_secret"] = legacyCurrent
}

// TestAppConfigurationMock_MoveFromLegacyApp_SecretRuleMatchesLegacy: with more than one secret on
// the app, client_secret after the move is the value cidaas_app showed (app-srv's current secret:
// newest live by issued_at), not simply the last list entry.
func TestAppConfigurationMock_MoveFromLegacyApp_SecretRuleMatchesLegacy(t *testing.T) {
	cases := []struct {
		name    string
		current string
		secrets []map[string]any
	}{
		{
			// v1 -> v3 migration appended the legacy secret with the app's creation time as issued_at.
			name:    "legacy secret appended with an older issued_at",
			current: "rotated-secret",
			secrets: []map[string]any{
				{"secret_id": "s1", "client_secret": "rotated-secret", "client_secret_issued_at": "2026-06-01T00:00:00Z"},
				{"secret_id": "s2", "client_secret": "legacy-secret", "client_secret_issued_at": "2022-01-01T00:00:00Z"},
			},
		},
		{
			name:    "last entry expired",
			current: "live-secret",
			secrets: []map[string]any{
				{"secret_id": "s1", "client_secret": "live-secret", "client_secret_issued_at": "2026-01-01T00:00:00Z"},
				{"secret_id": "s2", "client_secret": "expired-secret", "client_secret_issued_at": "2026-06-01T00:00:00Z", "client_secret_expires_at": "2026-07-01T00:00:00Z"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, server := newMockAppConfigurationAPI(t)
			var clientID, legacySecret string
			legacy := legacyAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", "")
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
				TerraformVersionChecks:   moveVersionChecks,
				Steps: []resource.TestStep{
					{
						Config: legacy,
						Check:  captureAttr("cidaas_app.test", "client_id", &clientID),
					},
					{
						// Secrets changed outside Terraform; the refresh shows app-srv's current one.
						PreConfig: func() { m.setSecrets(clientID, tc.current, tc.secrets...) },
						Config:    legacy,
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("cidaas_app.test", "client_secret", tc.current),
							captureAttr("cidaas_app.test", "client_secret", &legacySecret),
						),
					},
					{
						Config:           movedAppConfig(server.URL, "REGULAR_WEB", "client_secret_post", ""),
						ConfigPlanChecks: movedEmptyPlan,
						Check: resource.ComposeAggregateTestCheckFunc(
							attrEquals("cidaas_app_configuration.test", "client_secret", &legacySecret),
							resource.TestCheckResourceAttr("cidaas_app_configuration.test", "client_secrets.#", "2"),
							noNewApp(m),
						),
					},
				},
			})
		})
	}
}

// TestAppConfigurationMock_MoveWithoutInitiateLoginURI verifies that moving a legacy web/SPA app
// that has no initiate_login_uri still produces an empty plan, while a real update without it fails
// at plan time.
func TestAppConfigurationMock_MoveWithoutInitiateLoginURI(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	legacyNoURI := strings.Replace(legacyAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`  initiate_login_uri         = "https://example.com/login"`+"\n", "", 1)
	movedNoURI := strings.Replace(movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`  oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }`+"\n", "", 1)
	updatedNoURI := strings.Replace(movedNoURI, `client_name    = "moved-app"`, `client_name    = "moved-app-updated"`, 1)

	updatedWithURI := strings.Replace(movedAppConfig(server.URL, "SINGLE_PAGE", "none", ""),
		`client_name    = "moved-app"`, `client_name    = "moved-app-updated"`, 1)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		TerraformVersionChecks:   moveVersionChecks,
		Steps: []resource.TestStep{
			{Config: legacyNoURI},
			{
				Config:           movedNoURI,
				ConfigPlanChecks: movedEmptyPlan,
				Check:            noNewApp(m),
			},
			{
				Config:      updatedNoURI,
				ExpectError: regexp.MustCompile(`Missing required initiate_login_uri for SINGLE_PAGE`),
			},
			{
				// With the URI the same change works.
				Config: updatedWithURI,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("cidaas_app_configuration.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr("cidaas_app_configuration.test", "oidc_client_metadata.initiate_login_uri", "https://example.com/login"),
			},
		},
	})
}
