package app_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// mockAppConfigurationAPI mimics app-srv /app-srv/apps: PUT is a full replace (writable fields absent
// from the body are reset, like apikit.ApplyReplace) and additional_access_token_payload is rejected
// for SAML_SP (app.additional_access_token_payload.allowed).
type mockAppConfigurationAPI struct {
	mu   sync.Mutex
	apps map[string]map[string]any
	puts []map[string]any
	// ignoreSuppliedSecret simulates app-srv before v2.14.0, which generates a secret on create
	// even when the request carries client_secrets (v2.14.0+ keeps them, auth#3809).
	ignoreSuppliedSecret bool
	deletes              int
	// creates counts POST /app-srv/apps (new v3 apps), so tests can assert no second app is made.
	creates int
	// legacy holds the v1 view (/apps-srv/clients, used by cidaas_app) of apps created through
	// the legacy API. Like app-srv, v1 and v3 share one app: the v3 document lives in apps.
	legacy map[string]map[string]any
	// normalize, when set, rewrites a created / updated app the way app-srv stores it
	// (e.g. omitempty fields drop false / 0 / "").
	normalize func(app map[string]any)
}

// serverOwnedKeys survive a PUT regardless of the request body (read-only on app-srv).
var serverOwnedKeys = []string{"_id", "client_id", "created_time", "signing_key_config", "client_secrets"}

// applyCreateDefaults mirrors app-srv v2.14.0 create (auth#3809, f6617a47, app-model ApplyDefaults):
// unset auth method, grant / response types, PKCE for public clients, token lifetimes and
// authentication setup flags are filled from app-model / tenant defaults.
func authMethod(app map[string]any) string {
	cac, _ := app["client_auth_config"].(map[string]any)
	m, _ := cac["token_endpoint_auth_method"].(string)
	return m
}

func applyCreateDefaults(app map[string]any) {
	fill := func(key string, defaults map[string]any) {
		obj, _ := app[key].(map[string]any)
		if obj == nil {
			obj = map[string]any{}
		}
		for k, v := range defaults {
			if _, ok := obj[k]; !ok {
				obj[k] = v
			}
		}
		app[key] = obj
	}
	fill("token_lifetimes", map[string]any{
		"token_lifetime_in_seconds": 86400, "refresh_token_lifetime_in_seconds": 15780000,
		"id_token_lifetime_in_seconds": 86400, "code_lifetime_in_seconds": 300, "default_max_age": 86400,
	})
	if _, ok := app["client_auth_config"]; !ok {
		app["client_auth_config"] = map[string]any{"token_endpoint_auth_method": "client_secret_basic"}
	}
	if gt, _ := app["grant_types"].([]any); len(gt) == 0 {
		if app["client_type"] == "NON_INTERACTIVE" {
			app["grant_types"] = []any{"client_credentials"}
		} else {
			app["grant_types"] = []any{"authorization_code"}
		}
	}
	if rt, _ := app["response_types"].([]any); len(rt) == 0 && app["client_type"] != "NON_INTERACTIVE" {
		app["response_types"] = []any{"code"}
	}
	if authMethod(app) == "none" && app["client_type"] != "NON_INTERACTIVE" {
		if _, ok := app["pkce"]; !ok {
			app["pkce"] = map[string]any{"require_pkce": true, "code_challenge_method": []any{"S256"}}
		}
	}
	fill("authentication_setup", map[string]any{
		"allow_user_level_multi_provider": true, "auto_login_after_register": false, "enable_password_less_auth": true,
		"register_with_login_information": false, "social_business_ids": false,
	})
}

// applyOAuthStandardDefault mirrors app-srv helpers.ApplyOAuthStandardDefault (create and PUT):
// interactive apps without oauth_standard become OAuth2.1.
func applyOAuthStandardDefault(app map[string]any) {
	if app["client_type"] == "NON_INTERACTIVE" || app["client_type"] == "SAML_SP" || app["client_type"] == "DEVICE" {
		return
	}
	if v, _ := app["oauth_standard"].(string); v == "" {
		app["oauth_standard"] = "OAuth2.1"
	}
}

// setField simulates an Admin UI change made outside Terraform.
func (m *mockAppConfigurationAPI) setField(clientID string, path []string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	obj := m.apps[clientID]
	for _, p := range path[:len(path)-1] {
		next, ok := obj[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			obj[p] = next
		}
		obj = next
	}
	obj[path[len(path)-1]] = value
}

func (m *mockAppConfigurationAPI) field(clientID string, path ...string) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	var cur any = m.apps[clientID]
	for _, p := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[p]
	}
	return cur
}

func (m *mockAppConfigurationAPI) lastPut() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) == 0 {
		return nil
	}
	return m.puts[len(m.puts)-1]
}

// removeApp deletes an app the way an Admin UI / API delete would (next Read sees 404).
func (m *mockAppConfigurationAPI) removeApp(clientID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.apps, clientID)
}

func newMockAppConfigurationAPI(t *testing.T) (*mockAppConfigurationAPI, *httptest.Server) {
	t.Helper()
	m := &mockAppConfigurationAPI{apps: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(server.Close)
	return m, server
}

// setPayload simulates an Admin UI change made outside Terraform.
func (m *mockAppConfigurationAPI) setPayload(clientID string, payload ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	values := make([]any, 0, len(payload))
	for _, p := range payload {
		values = append(values, p)
	}
	m.apps[clientID]["additional_access_token_payload"] = values
}

func (m *mockAppConfigurationAPI) storedPayload(clientID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := m.apps[clientID]["additional_access_token_payload"].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		out = append(out, v.(string))
	}
	slices.Sort(out)
	return out
}

func (m *mockAppConfigurationAPI) putCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.puts)
}

func (m *mockAppConfigurationAPI) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	respond := func(status int, data any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": status < 300, "status": status, "data": data})
	}
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "status": status, "error": map[string]any{"error": msg}})
	}
	if r.URL.Path == "/token-srv/token" {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "mock-token"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/apps-srv/clients") {
		m.serveLegacy(w, r, respond, fail)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/app-srv/apps") {
		fail(http.StatusNotFound, "not found")
		return
	}
	clientID := strings.Trim(strings.TrimPrefix(r.URL.Path, "/app-srv/apps"), "/")
	// POST /app-srv/apps/{id}/secrets generates the first secret (like app-srv CreateSecret).
	if id, ok := strings.CutSuffix(clientID, "/secrets"); ok && r.Method == http.MethodPost {
		app, found := m.apps[id]
		if !found {
			fail(http.StatusNotFound, "app not found")
			return
		}
		if secrets, _ := app["client_secrets"].([]any); len(secrets) > 0 {
			fail(http.StatusConflict, "app already has client secrets")
			return
		}
		secret := map[string]any{"secret_id": "secret-api", "client_secret": "api-secret-" + id, "client_secret_issued_at": "2026-01-02T00:00:00Z"}
		app["client_secrets"] = []any{secret}
		respond(http.StatusCreated, map[string]any{"secret_id": "secret-api", "client_secret": "api-secret-" + id})
		return
	}
	var body map[string]any
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	validate := func(app map[string]any) bool {
		// app-srv rule oauth.public_client.ciba_config.must_be_empty (runtime enforced on create
		// and on every update): any CIBA setting on a public client fails.
		if ciba, _ := app["ciba_config"].(map[string]any); len(ciba) > 0 && authMethod(app) == "none" {
			fail(http.StatusBadRequest, "public clients cannot authenticate at the backchannel authentication endpoint; "+
				"CIBA requires a confidential client - set a token_endpoint_auth_method or remove ciba_config")
			return false
		}
		if payload, _ := app["additional_access_token_payload"].([]any); len(payload) > 0 {
			if ct := app["client_type"]; ct == "SAML_SP" {
				fail(http.StatusBadRequest, "additional_access_token_payload is not allowed for client_type "+ct.(string))
				return false
			}
		}
		return true
	}

	switch r.Method {
	case http.MethodPost:
		if !validate(body) {
			return
		}
		m.creates++
		id := fmt.Sprintf("client-%d", len(m.apps)+1)
		body["_id"], body["client_id"], body["created_time"] = id, id, "2026-01-01T00:00:00Z"
		body["signing_key_config"] = map[string]any{"active_kid": "kid-1"}
		// app-srv generates a secret unless token_endpoint_auth_method is none / private_key_jwt.
		method := "client_secret_post"
		if cac, ok := body["client_auth_config"].(map[string]any); ok {
			if v, _ := cac["token_endpoint_auth_method"].(string); v != "" {
				method = v
			}
		}
		if supplied, _ := body["client_secrets"].([]any); len(supplied) > 0 && !m.ignoreSuppliedSecret {
			if method == "none" || method == "private_key_jwt" {
				fail(http.StatusBadRequest, "client_secrets are not allowed for token_endpoint_auth_method "+method)
				return
			}
			for _, s := range supplied {
				s.(map[string]any)["secret_id"] = "secret-own"
				s.(map[string]any)["client_secret_issued_at"] = "2026-01-01T00:00:00Z"
			}
		} else if strings.HasPrefix(method, "client_secret_") {
			body["client_secrets"] = []any{map[string]any{
				"secret_id": "secret-1", "client_secret": "generated-secret-" + id,
				"client_secret_issued_at": "2026-01-01T00:00:00Z",
			}}
		}
		applyOAuthStandardDefault(body)
		applyCreateDefaults(body)
		if m.normalize != nil {
			m.normalize(body)
		}
		m.apps[id] = body
		respond(http.StatusOK, body)
	case http.MethodGet:
		app, ok := m.apps[clientID]
		if !ok {
			fail(http.StatusNotFound, "app not found")
			return
		}
		respond(http.StatusOK, app)
	case http.MethodPut:
		saved, ok := m.apps[clientID]
		if !ok {
			fail(http.StatusNotFound, "app not found")
			return
		}
		m.puts = append(m.puts, body)
		// Copy the request before server-side changes so tests can inspect what the provider sent.
		sent, _ := json.Marshal(body)
		var sentCopy map[string]any
		_ = json.Unmarshal(sent, &sentCopy)
		m.puts[len(m.puts)-1] = sentCopy
		for _, key := range serverOwnedKeys {
			if v, ok := saved[key]; ok {
				body[key] = v
			} else {
				delete(body, key)
			}
		}
		applyOAuthStandardDefault(body)
		if !validate(body) {
			return
		}
		// app-srv PUT never generates a secret (app-model ValidateClientSecrets).
		if cac, _ := body["client_auth_config"].(map[string]any); cac != nil {
			method, _ := cac["token_endpoint_auth_method"].(string)
			if secrets, _ := body["client_secrets"].([]any); strings.HasPrefix(method, "client_secret_") && len(secrets) == 0 {
				// app-srv v2.14.0: the rule registry (interactive types) rejects before the oauth validator.
				fail(http.StatusBadRequest, "rule registry required sub-document missing: app.client_secrets")
				return
			}
		}
		if m.normalize != nil {
			m.normalize(body)
		}
		m.apps[clientID] = body
		respond(http.StatusOK, body)
	case http.MethodDelete:
		m.deletes++
		delete(m.apps, clientID)
		respond(http.StatusOK, true)
	}
}

// requiredAttrsFor returns the attributes app-srv requires on create for clientType (#2610 plan-time
// validation), so test configs pass it. Attributes the test sets itself in extra are left out.
func requiredAttrsFor(clientType, extra string) string {
	var attrs [][2]string
	switch clientType {
	case "NON_INTERACTIVE":
		attrs = [][2]string{{"grant_types", `grant_types = ["client_credentials"]`}}
	case "SAML_SP":
		attrs = [][2]string{
			{"grant_types", `grant_types = ["implicit"]`},
			{"response_types", `response_types = ["token"]`},
			{"client_auth_config", `client_auth_config = { token_endpoint_auth_method = "none" }`},
		}
	case "REGULAR_WEB":
		attrs = [][2]string{
			{"grant_types", `grant_types = ["authorization_code"]`},
			{"response_types", `response_types = ["code"]`},
			{"redirect_uris", `redirect_uris = { redirect_uris = ["https://example.com/cb"] }`},
			{"client_auth_config", `client_auth_config = { token_endpoint_auth_method = "client_secret_post" }`},
			{"oidc_client_metadata", `oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }`},
		}
	default:
		attrs = [][2]string{
			{"grant_types", `grant_types = ["authorization_code"]`},
			{"response_types", `response_types = ["code"]`},
			{"redirect_uris", `redirect_uris = { redirect_uris = ["https://example.com/cb"] }`},
			{"client_auth_config", `client_auth_config = { token_endpoint_auth_method = "none" }`},
			{"oidc_client_metadata", `oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }`},
		}
	}
	var out []string
	for _, a := range attrs {
		if !regexp.MustCompile(`(?m)^\s*` + a[0] + `\s*=`).MatchString(extra) {
			out = append(out, a[1])
		}
	}
	return strings.Join(out, "\n  ")
}

// spaRequiredAttrs are the attributes app-srv requires for a new SINGLE_PAGE app.
const spaRequiredAttrs = `grant_types          = ["authorization_code"]
  response_types       = ["code"]
  redirect_uris        = { redirect_uris = ["https://example.com/cb"] }
  client_auth_config   = { token_endpoint_auth_method = "none" }
  oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }`

func mockAppConfigurationConfig(baseURL, clientType, scopes, payload string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_app_configuration" "test" {
  client_name = "payload-app"
  client_type = %q
  %s
  %s
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }
  scopes = {
    allowed_scopes = %s
  }
}
`, baseURL, clientType, requiredAttrsFor(clientType, payload), payload, scopes)
}

func TestAppConfigurationMock_AdditionalAccessTokenPayload(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	config := func(scopes, payload string) string {
		return mockAppConfigurationConfig(server.URL, "SINGLE_PAGE", scopes, payload)
	}
	expectStored := func(want ...string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			if got := m.storedPayload("client-1"); !slices.Equal(got, want) {
				return fmt.Errorf("stored additional_access_token_payload = %v, want %v", got, want)
			}
			return nil
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`["openid"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "additional_access_token_payload.#", "0"),
					expectStored(),
				),
			},
			{
				// Value set in the Admin UI is kept by an unrelated update when the attribute is omitted.
				PreConfig: func() { m.setPayload("client-1", "email") },
				Config:    config(`["openid", "profile"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "scopes.allowed_scopes.#", "2"),
					resource.TestCheckResourceAttr(name, "additional_access_token_payload.#", "1"),
					resource.TestCheckTypeSetElemAttr(name, "additional_access_token_payload.*", "email"),
					expectStored("email"),
					func(_ *terraform.State) error {
						if m.putCount() != 1 {
							return fmt.Errorf("expected exactly one PUT, got %d", m.putCount())
						}
						return nil
					},
				),
			},
			{
				Config: config(`["openid", "profile"]`, `additional_access_token_payload = ["roles", "email"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "additional_access_token_payload.#", "2"),
					resource.TestCheckTypeSetElemAttr(name, "additional_access_token_payload.*", "roles"),
					resource.TestCheckTypeSetElemAttr(name, "additional_access_token_payload.*", "email"),
					expectStored("email", "roles"),
				),
			},
			{
				ResourceName:                         name,
				ImportState:                          true,
				ImportStateId:                        "client-1",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "client_id",
			},
			{
				Config: config(`["openid", "profile"]`, `additional_access_token_payload = []`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "additional_access_token_payload.#", "0"),
					expectStored(),
				),
			},
		},
	})
}

func TestAppConfigurationMock_AdditionalAccessTokenPayloadRejectedAtPlan(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	for _, clientType := range []string{"SAML_SP"} {
		t.Run(clientType, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config:      mockAppConfigurationConfig(server.URL, clientType, `["openid"]`, `additional_access_token_payload = ["email"]`),
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(`additional_access_token_payload\s+not\s+allowed`),
					},
					{
						// An explicit empty set is the documented way to clear the value, so it stays valid.
						Config:   mockAppConfigurationConfig(server.URL, clientType, `["openid"]`, `additional_access_token_payload = []`),
						PlanOnly: true,
						// PlanOnly with a new resource always shows a diff.
						ExpectNonEmptyPlan: true,
					},
				},
			})
		})
	}
	if len(m.apps) != 0 {
		t.Fatalf("plan-time validation must not reach the API, apps created: %d", len(m.apps))
	}
}

// TestAppConfigurationMock_PreservesUnmanagedFieldsAndExposesSecret covers #5673: app-srv PUT is a
// full replace, so fields set in the Admin UI (oauth_standard, client_display_name, jwe_enabled,
// client_auth_config.jwks_uri, …) must survive terraform apply, and the generated client secret must be readable.
func TestAppConfigurationMock_PreservesUnmanagedFieldsAndExposesSecret(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	config := func(scopes, extra string) string {
		return mockAppConfigurationConfig(server.URL, "REGULAR_WEB", scopes, extra)
	}
	expectField := func(want any, path ...string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			if got := m.field("client-1", path...); fmt.Sprint(got) != fmt.Sprint(want) {
				return fmt.Errorf("stored %s = %v, want %v", strings.Join(path, "."), got, want)
			}
			return nil
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`["openid"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "oauth_standard", "OAuth2.1"),
					resource.TestCheckResourceAttr(name, "client_display_name", ""), // always known (#2610)
					resource.TestCheckResourceAttr(name, "client_secret", "generated-secret-client-1"),
					resource.TestCheckResourceAttr(name, "client_secrets.#", "1"),
					resource.TestCheckResourceAttr(name, "client_secrets.0.secret_id", "secret-1"),
					resource.TestCheckResourceAttr(name, "client_secrets.0.client_secret_issued_at", "2026-01-01T00:00:00Z"),
				),
			},
			{
				// Admin UI changes, then an unrelated Terraform change.
				PreConfig: func() {
					m.setField("client-1", []string{"oauth_standard"}, "OAuth2.0")
					m.setField("client-1", []string{"client_display_name"}, "Shop")
					m.setField("client-1", []string{"jwe_enabled"}, true)
					m.setField("client-1", []string{"client_auth_config", "jwks_uri"}, "https://example.com/jwks")
					m.setField("client-1", []string{"identity_providers", "net_id"}, map[string]any{"client_id": "netid"})
				},
				Config: config(`["openid", "profile"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "scopes.allowed_scopes.#", "2"),
					resource.TestCheckResourceAttr(name, "oauth_standard", "OAuth2.0"),
					resource.TestCheckResourceAttr(name, "client_display_name", "Shop"),
					resource.TestCheckResourceAttr(name, "client_secret", "generated-secret-client-1"),
					expectField("OAuth2.0", "oauth_standard"),
					expectField("Shop", "client_display_name"),
					expectField(true, "jwe_enabled"),
					expectField("https://example.com/jwks", "client_auth_config", "jwks_uri"),
					expectField("netid", "identity_providers", "net_id", "client_id"),
					func(_ *terraform.State) error {
						if _, sent := m.lastPut()["client_secrets"]; sent {
							return fmt.Errorf("client_secrets must not be sent in the PUT body")
						}
						return nil
					},
				),
			},
			{
				Config: config(`["openid", "profile"]`, `client_display_name = "Shop TF"
  oauth_standard      = "OAuth2.1"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "oauth_standard", "OAuth2.1"),
					resource.TestCheckResourceAttr(name, "client_display_name", "Shop TF"),
					expectField("OAuth2.1", "oauth_standard"),
					expectField("Shop TF", "client_display_name"),
					expectField(true, "jwe_enabled"),
				),
			},
			{
				ResourceName:                         name,
				ImportState:                          true,
				ImportStateId:                        "client-1",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "client_id",
			},
		},
	})
}

func TestAppConfigurationMock_OAuthStandardRejectsInvalidValue(t *testing.T) {
	_, server := newMockAppConfigurationAPI(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      mockAppConfigurationConfig(server.URL, "SINGLE_PAGE", `["openid"]`, `oauth_standard = "OAuth3"`),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`OAuth2\.0`),
		}},
	})
}

// TestAppConfigurationMock_OwnershipDescription covers #5673: the legacy cidaas_app `description`
// maps to owner_ship_details.description, a value set in the Admin UI survives when it is omitted
// from HCL, and the unmodelled owner_ship_details.contacts / groupIds are not wiped by the PUT.
func TestAppConfigurationMock_OwnershipDescription(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	config := func(description string) string {
		return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_app_configuration" "test" {
  client_name = "description-app"
  client_type = "REGULAR_WEB"
  %s
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
    %s
  }
  scopes = {
    allowed_scopes = ["openid"]
  }
}
`, server.URL, requiredAttrsFor("REGULAR_WEB", ""), description)
	}
	expectField := func(want any, path ...string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			if got := m.field("client-1", path...); fmt.Sprint(got) != fmt.Sprint(want) {
				return fmt.Errorf("stored %s = %v, want %v", strings.Join(path, "."), got, want)
			}
			return nil
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`description = "Shop backend"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "ownership_details.description", "Shop backend"),
					expectField("Shop backend", "owner_ship_details", "description"),
				),
			},
			{
				// Admin UI changes the description and sets contacts / groupIds; HCL no longer sets description.
				PreConfig: func() {
					m.setField("client-1", []string{"owner_ship_details", "description"}, "Set in UI")
					m.setField("client-1", []string{"owner_ship_details", "contacts"}, []any{"ops@example.com"})
					m.setField("client-1", []string{"owner_ship_details", "groupIds"}, []any{"dev-group"})
				},
				Config: config(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "ownership_details.description", "Set in UI"),
					expectField("Set in UI", "owner_ship_details", "description"),
					expectField("[ops@example.com]", "owner_ship_details", "contacts"),
					expectField("[dev-group]", "owner_ship_details", "groupIds"),
				),
			},
			{
				Config: config(`description = "Shop backend v2"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "ownership_details.description", "Shop backend v2"),
					expectField("Shop backend v2", "owner_ship_details", "description"),
					expectField("[ops@example.com]", "owner_ship_details", "contacts"),
					expectField("[dev-group]", "owner_ship_details", "groupIds"),
				),
			},
		},
	})
}

// #5744: switching an existing public client to client_secret_post must not fail with APP10015.
// app-srv doesn't generate a secret on PUT, so the provider generates one via POST /secrets.
func TestAppConfigurationMock_SwitchToConfidentialGeneratesSecret(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	config := func(method string) string {
		return mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`,
			fmt.Sprintf("client_auth_config = { token_endpoint_auth_method = %q }", method))
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("none"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(name, "client_secret"),
					resource.TestCheckResourceAttr(name, "client_secrets.#", "0"),
				),
			},
			{
				Config: config("client_secret_post"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "client_auth_config.token_endpoint_auth_method", "client_secret_post"),
					resource.TestCheckResourceAttr(name, "client_secret", "api-secret-client-1"),
					resource.TestCheckResourceAttr(name, "client_secrets.#", "1"),
					func(_ *terraform.State) error {
						if got := m.field("client-1", "client_auth_config", "token_endpoint_auth_method"); got != "client_secret_post" {
							return fmt.Errorf("stored auth method = %v", got)
						}
						return nil
					},
				),
			},
			{
				// Re-apply: no new secret, no diff.
				Config:   config("client_secret_post"),
				PlanOnly: true,
			},
		},
	})
}

func TestAppConfigurationMock_OwnClientSecret(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	name := "cidaas_app_configuration.test"
	config := func(secret string) string {
		return mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`,
			fmt.Sprintf("client_auth_config = { token_endpoint_auth_method = \"client_secret_post\" }\n  client_secret = %q", secret))
	}
	noSecret := mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`,
		`client_auth_config = { token_endpoint_auth_method = "client_secret_post" }`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("my-own-secret"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "client_secret", "my-own-secret"),
					resource.TestCheckResourceAttr(name, "client_secrets.#", "1"),
					resource.TestCheckResourceAttr(name, "client_secrets.0.secret_id", "secret-own"),
					func(_ *terraform.State) error {
						secrets, _ := m.field("client-1", "client_secrets").([]any)
						if len(secrets) != 1 || secrets[0].(map[string]any)["client_secret"] != "my-own-secret" {
							return fmt.Errorf("stored client_secrets = %v", secrets)
						}
						return nil
					},
				),
			},
			// Same value again: no diff.
			{Config: config("my-own-secret"), PlanOnly: true},
			// A different value can't be applied by PUT: plan-time error, no API change.
			{
				Config:      config("another-secret"),
				ExpectError: regexp.MustCompile(`client_secret can't be changed on an existing app`),
			},
			// Removing the attribute keeps the current secret (no diff, nothing sent).
			{
				Config: noSecret,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "client_secret", "my-own-secret"),
					func(_ *terraform.State) error {
						for _, put := range m.puts {
							if _, ok := put["client_secrets"]; ok {
								return fmt.Errorf("PUT must not send client_secrets: %v", put)
							}
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAppConfigurationMock_OwnClientSecretIgnoredByOldAppSrv(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	m.ignoreSuppliedSecret = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`,
					`client_auth_config = { token_endpoint_auth_method = "client_secret_post" }
  client_secret = "my-own-secret"`),
				ExpectError: regexp.MustCompile(`did not keep the supplied client_secret`),
			},
		},
		CheckDestroy: func(_ *terraform.State) error {
			if len(m.apps) != 0 || m.deletes != 1 {
				return fmt.Errorf("the app with the unknown secret must be deleted: apps=%v deletes=%d", m.apps, m.deletes)
			}
			return nil
		},
	})
}

func TestAppConfigurationMock_OwnClientSecretRejectedForPublicClient(t *testing.T) {
	_, server := newMockAppConfigurationAPI(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mockAppConfigurationConfig(server.URL, "SINGLE_PAGE", `["openid"]`,
					`client_auth_config = { token_endpoint_auth_method = "none" }
  client_secret = "my-own-secret"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`client_secret not allowed`),
			},
			{
				Config: mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`,
					`client_secret = ""`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)string length must be at least 1`),
			},
		},
	})
}

// An own client_secret on an existing app without a secret (public client switched to a secret
// method) can't be applied by the update: plan-time error instead of an inconsistent apply result.
func TestAppConfigurationMock_OwnClientSecretOnAppWithoutSecret(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	cfg := func(method, secret string) string {
		extra := fmt.Sprintf("client_auth_config = { token_endpoint_auth_method = %q }", method)
		if secret != "" {
			extra += fmt.Sprintf("\n  client_secret = %q", secret)
		}
		return mockAppConfigurationConfig(server.URL, "REGULAR_WEB", `["openid"]`, extra)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("none", "")},
			{
				Config:      cfg("client_secret_post", "my-own-secret"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`client_secret can't be set on an existing app`),
			},
			{
				Config: cfg("client_secret_post", ""),
				Check: func(_ *terraform.State) error {
					if secrets, _ := m.field("client-1", "client_secrets").([]any); len(secrets) != 1 {
						return fmt.Errorf("want one generated secret, got %v", secrets)
					}
					return nil
				},
			},
		},
	})
}

// TestAppConfigurationMock_RequiredAttributesCheckedAtPlan: attributes app-srv requires for the
// client_type fail at plan on create (no API call), and invalid values fail at plan always.
func TestAppConfigurationMock_RequiredAttributesCheckedAtPlan(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	bare := func(extra string) string {
		return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_app_configuration" "test" {
  client_name = "required-app"
  client_type = "SINGLE_PAGE"
  ownership_details = {
    company_name    = "Co"
    company_address = "Addr"
    company_website = "https://example.com"
  }
  scopes = { allowed_scopes = ["openid"] }
  %s
}
`, server.URL, extra)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      bare(""),
				ExpectError: regexp.MustCompile(`(?s)redirect_uris\.redirect_uris.*client_auth_config.*initiate_login_uri.*grant_types.*response_types`),
			},
			{
				Config:      bare(`grant_types = ["refresh_token"]`),
				ExpectError: regexp.MustCompile(`SINGLE_PAGE requires authorization_code`),
			},
			{
				Config: bare(spaRequiredAttrs),
			},
			{
				// Update: omitted attributes keep the stored value, so they are not required here.
				Config: bare(`client_auth_config = { token_endpoint_auth_method = "none" }`),
				Check: func(_ *terraform.State) error {
					m.mu.Lock()
					defer m.mu.Unlock()
					if gt := m.apps["client-1"]["grant_types"]; fmt.Sprint(gt) != "[authorization_code]" {
						return fmt.Errorf("stored grant_types = %v, want [authorization_code]", gt)
					}
					return nil
				},
			},
		},
	})
}

// TestAppConfigurationMock_ReadNotFoundRecreatesWithoutMove: an app_configuration that was never
// moved keeps the normal behaviour on 404 (removed from state, recreated). The #2655 404 error is
// limited to the first read after a moved block.
func TestAppConfigurationMock_ReadNotFoundRecreatesWithoutMove(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	cfg := mockAppConfigurationConfig(server.URL, "NON_INTERACTIVE", `["openid"]`, "")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { m.removeApp("client-1") },
				Config:    cfg,
				Check: func(*terraform.State) error {
					m.mu.Lock()
					defer m.mu.Unlock()
					if m.creates != 2 {
						return fmt.Errorf("expected the deleted app to be recreated (2 creates), got %d", m.creates)
					}
					return nil
				},
			},
		},
	})
}

// TestAppConfigurationMock_AppWithoutOwnershipDetails: an app without owner_ship_details (e.g.
// created outside Terraform) can be imported and refreshed. ownership_details is required in the
// configuration, so the plan is a normal in-place update that sets it, not a provider error.
func TestAppConfigurationMock_AppWithoutOwnershipDetails(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	cfg := mockAppConfigurationConfig(server.URL, "NON_INTERACTIVE", `["openid"]`, "")
	dropOwnership := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.apps["client-1"], "owner_ship_details")
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				// Import reads the app: it used to fail with a value conversion error.
				PreConfig:     dropOwnership,
				Config:        cfg,
				ResourceName:  "cidaas_app_configuration.test",
				ImportState:   true,
				ImportStateId: "client-1",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].Attributes["client_id"] != "client-1" {
						return fmt.Errorf("unexpected import result: %v", states)
					}
					if v, ok := states[0].Attributes["ownership_details.%"]; ok && v != "0" {
						return fmt.Errorf("ownership_details must be null after import, got %q", v)
					}
					return nil
				},
			},
			{
				// Refresh + plan: in-place update that sets the configured ownership details again.
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("cidaas_app_configuration.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: func(*terraform.State) error {
					if got := m.field("client-1", "owner_ship_details", "company_name"); got != "Co" {
						return fmt.Errorf("owner_ship_details.company_name = %v after apply, want Co", got)
					}
					return nil
				},
			},
		},
	})
}

// TestAppConfigurationMock_ExistingAppWithoutInitiateLoginURI: an existing web app without
// initiate_login_uri (e.g. created before app-srv v2.18.0) keeps planning cleanly while nothing
// changes; only a plan that changes the app requires the URI (PnD 2454).
func TestAppConfigurationMock_ExistingAppWithoutInitiateLoginURI(t *testing.T) {
	m, server := newMockAppConfigurationAPI(t)
	cfg := mockAppConfigurationConfig(server.URL, "SINGLE_PAGE", `["openid"]`, "")
	withoutURI := strings.Replace(cfg, `oidc_client_metadata = { initiate_login_uri = "https://example.com/login" }`, "", 1)
	if withoutURI == cfg {
		t.Fatal("test config is expected to set initiate_login_uri")
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				// The URI is removed outside Terraform; the config no longer sets it either.
				PreConfig: func() {
					m.mu.Lock()
					delete(m.apps["client-1"], "oidc_client_metadata")
					m.mu.Unlock()
				},
				Config:   withoutURI,
				PlanOnly: true, // no change: no error, empty plan
			},
			{
				Config:      strings.Replace(withoutURI, `client_name = "payload-app"`, `client_name = "payload-app-2"`, 1),
				ExpectError: regexp.MustCompile(`Missing required initiate_login_uri for SINGLE_PAGE`),
			},
		},
	})
}
