package webhook_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	mockWebhookResource = "cidaas_webhook.this"
	mockWebhookPath     = "/webhook-srv/webhook"
	// Same rules as webhook-srv WebhookSetup.Validate.
	mockWebhookNameIllegalChars = "/|<>*`´'#,;!?\\${}+"
)

// mockWebhookAPI mimics webhook-srv's webhook setup API. POST upserts with $set semantics: fields
// omitted from the body (omitempty) keep their stored value, so an empty name never clears the
// stored one. supportsName=false behaves like webhook-srv before v1.14.0, which drops the field.
type mockWebhookAPI struct {
	mu           sync.Mutex
	supportsName bool
	setups       map[string]map[string]any
	posts        []map[string]any
	nextID       int
}

func newMockWebhookAPI(t *testing.T, supportsName bool) (*mockWebhookAPI, *httptest.Server) {
	t.Helper()
	m := &mockWebhookAPI{supportsName: supportsName, setups: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(server.Close)
	return m, server
}

func (m *mockWebhookAPI) only(t *testing.T) map[string]any {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.setups) != 1 {
		t.Fatalf("expected exactly 1 webhook setup, got %d", len(m.setups))
	}
	for _, ws := range m.setups {
		return ws
	}
	return nil
}

func (m *mockWebhookAPI) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.setups)
}

func (m *mockWebhookAPI) lastPost() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.posts) == 0 {
		return nil
	}
	return m.posts[len(m.posts)-1]
}

func (m *mockWebhookAPI) setName(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ws := range m.setups {
		ws["name"] = name
	}
}

func (m *mockWebhookAPI) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	respond := func(status int, data any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": status, "data": data})
	}
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "status": status, "error": map[string]any{"error": msg}})
	}

	switch {
	case r.URL.Path == "/token-srv/token":
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "mock-token"})
	case r.URL.Path == "/webhook-srv/eventdescriptions" && r.Method == http.MethodGet:
		respond(http.StatusOK, []any{map[string]any{"_id": "ACCOUNT_MODIFIED", "objectType": "USER", "goodForWebhook": true}})
	case r.URL.Path == mockWebhookPath && r.Method == http.MethodPost:
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(http.StatusBadRequest, "invalid body")
			return
		}
		m.posts = append(m.posts, body)
		if !m.supportsName {
			delete(body, "name")
		}
		if name, ok := body["name"].(string); ok {
			name = strings.TrimSpace(name)
			if len(name) > 100 {
				fail(http.StatusBadRequest, "webhook setup name exceeds maximum length of 100 characters")
				return
			}
			if strings.ContainsAny(name, mockWebhookNameIllegalChars) {
				fail(http.StatusBadRequest, "webhook setup name must not contain any of following chars")
				return
			}
			if name == "" {
				delete(body, "name")
			} else {
				body["name"] = name
			}
		}
		id, _ := body["_id"].(string)
		if id == "" {
			m.nextID++
			id = fmt.Sprintf("wh-%d", m.nextID)
			body["_id"] = id
		}
		stored, ok := m.setups[id]
		if !ok {
			stored = map[string]any{"createdTime": "2026-12-07T10:00:00Z"}
			m.setups[id] = stored
		}
		for k, v := range body { // $set: only fields in the body change
			stored[k] = v
		}
		stored["updatedTime"] = "2026-12-07T10:00:00Z"
		respond(http.StatusOK, stored)
	case r.URL.Path == mockWebhookPath && r.Method == http.MethodGet:
		if ws, ok := m.setups[r.URL.Query().Get("id")]; ok {
			respond(http.StatusOK, ws)
			return
		}
		fail(http.StatusNotFound, "resource not found")
	case strings.HasPrefix(r.URL.Path, mockWebhookPath+"/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, mockWebhookPath+"/")
		ws, ok := m.setups[id]
		if !ok {
			fail(http.StatusNotFound, "resource not found")
			return
		}
		delete(m.setups, id)
		respond(http.StatusOK, ws)
	default:
		fail(http.StatusNotFound, "not found")
	}
}

func mockWebhookConfig(baseURL, nameLine string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_webhook" "this" {
  %s
  auth_type = "APIKEY"
  url       = "https://example.com/webhook"
  events    = ["ACCOUNT_MODIFIED"]
  apikey_config = {
    key         = "api-key"
    placeholder = "key"
    placement   = "header"
  }
}
`, baseURL, nameLine)
}

// webhookErr matches msg in a Terraform error even when the CLI wraps it across lines.
func webhookErr(msg string) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(msg), " ", `\s+`))
}

func remoteName(t *testing.T, m *mockWebhookAPI, want string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		got, _ := m.only(t)["name"].(string)
		if got != want {
			return fmt.Errorf("remote name = %q, want %q", got, want)
		}
		return nil
	}
}

func TestWebhookMock_Name(t *testing.T) {
	m, server := newMockWebhookAPI(t, true)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			if n := m.count(); n != 0 {
				return fmt.Errorf("%d webhook setups left after destroy", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: mockWebhookConfig(server.URL, `name = "CRM sync"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "CRM sync"),
					remoteName(t, m, "CRM sync"),
				),
			},
			{
				Config: mockWebhookConfig(server.URL, `name = "CRM sync (prod)"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "CRM sync (prod)"),
					remoteName(t, m, "CRM sync (prod)"),
				),
			},
			{
				ResourceName:            mockWebhookResource,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"apikey_config"},
			},
			{
				// Removing the attribute keeps the name: webhook-srv can't clear it.
				Config: mockWebhookConfig(server.URL, ``),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "CRM sync (prod)"),
					remoteName(t, m, "CRM sync (prod)"),
				),
			},
			{
				// Renamed in the Admin UI while the configuration has no name: refresh adopts it, no diff.
				PreConfig: func() { m.setName("Renamed in Admin UI") },
				Config:    mockWebhookConfig(server.URL, ``),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(mockWebhookResource, "name", "Renamed in Admin UI"),
			},
			{
				// Another change without a name sends the known name back, so it stays.
				Config: strings.Replace(mockWebhookConfig(server.URL, ``), `placement   = "header"`, `placement   = "query"`, 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "Renamed in Admin UI"),
					remoteName(t, m, "Renamed in Admin UI"),
				),
			},
			{
				// A configured name wins over the Admin UI value.
				PreConfig: func() { m.setName("Changed again in Admin UI") },
				Config:    mockWebhookConfig(server.URL, `name = "CRM sync"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "CRM sync"),
					remoteName(t, m, "CRM sync"),
				),
			},
		},
	})
}

func TestWebhookMock_NoName(t *testing.T) {
	m, server := newMockWebhookAPI(t, true)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mockWebhookConfig(server.URL, ``),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(mockWebhookResource, "name"),
					func(_ *terraform.State) error {
						if _, sent := m.lastPost()["name"]; sent {
							return fmt.Errorf("name must not be sent when it isn't configured: %v", m.lastPost())
						}
						return nil
					},
				),
			},
			{
				// Setting the name later on an existing webhook.
				Config: mockWebhookConfig(server.URL, `name = "Added later"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(mockWebhookResource, "name", "Added later"),
					remoteName(t, m, "Added later"),
				),
			},
		},
	})
}

func TestWebhookMock_NameValidation(t *testing.T) {
	_, server := newMockWebhookAPI(t, true)
	cases := map[string]struct {
		name string
		err  string
	}{
		"empty":            {name: `""`, err: "string length must be between 1 and 100"},
		"too long":         {name: fmt.Sprintf("%q", strings.Repeat("a", 101)), err: "string length must be between 1 and 100"},
		"too long (bytes)": {name: fmt.Sprintf("%q", strings.Repeat("ä", 51)), err: "string length must be between 1 and 100"},
		"leading space":    {name: `" CRM"`, err: "must not start or end with whitespace"},
		"trailing space":   {name: `"CRM "`, err: "must not start or end with whitespace"},
		"slash":            {name: `"CRM/sync"`, err: "must not contain any of these characters"},
		"comma":            {name: `"CRM, sync"`, err: "must not contain any of these characters"},
		"template":         {name: `"$${x}"`, err: "must not contain any of these characters"},
	}
	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      mockWebhookConfig(server.URL, "name = "+tc.name),
					PlanOnly:    true,
					ExpectError: webhookErr(tc.err),
				}},
			})
		})
	}
}

func TestWebhookMock_NameNotSupported(t *testing.T) {
	m, server := newMockWebhookAPI(t, false)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// webhook-srv before v1.14.0 drops the name: clear error, and the created webhook is removed again.
				Config:      mockWebhookConfig(server.URL, `name = "CRM sync"`),
				ExpectError: webhookErr("Webhook names need webhook-srv v1.14.0 or later"),
			},
			{
				PreConfig: func() {
					if n := m.count(); n != 0 {
						t.Fatalf("webhook created without its name must be deleted again, %d left", n)
					}
				},
				// Without a name everything keeps working on older versions.
				Config: mockWebhookConfig(server.URL, ``),
				Check:  resource.TestCheckNoResourceAttr(mockWebhookResource, "name"),
			},
			{
				Config:      mockWebhookConfig(server.URL, `name = "CRM sync"`),
				ExpectError: webhookErr("Webhook names need webhook-srv v1.14.0 or later"),
			},
		},
	})
}
