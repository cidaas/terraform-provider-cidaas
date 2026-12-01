package consent_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/cidaas"
	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const (
	mockConsentID        = "consent-2653"
	mockConsentVersionID = "version-2653"
)

// mockConsentVersionAPI mimics consent-srv: locales are stored lower-cased (de-DE -> de-de) and
// looked up case-insensitively (#2653).
type mockConsentVersionAPI struct {
	mu      sync.Mutex
	version *cidaas.ConsentVersionModel
	locales map[string]cidaas.ConsentLocalModel
	// mixedCaseLookups counts GET locale queries not sent in the stored (lower-case) form.
	mixedCaseLookups int
}

func newMockConsentVersionAPI(t *testing.T) (*mockConsentVersionAPI, *httptest.Server) {
	t.Helper()
	m := &mockConsentVersionAPI{locales: map[string]cidaas.ConsentLocalModel{}}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	return m, srv
}

func (m *mockConsentVersionAPI) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	respond := func(data any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "status": http.StatusOK, "data": data})
	}
	const base = "/consent-management-srv/v2/consent/"
	switch {
	case r.URL.Path == "/token-srv/token":
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "mock-token"})
	case r.Method == http.MethodPost && r.URL.Path == base+"versions":
		var v cidaas.ConsentVersionModel
		_ = json.NewDecoder(r.Body).Decode(&v)
		v.ID = mockConsentVersionID
		m.version = &v
		respond(v)
	case r.Method == http.MethodGet && r.URL.Path == base+"versions/list/"+mockConsentID:
		if m.version == nil {
			respond([]any{})
			return
		}
		respond([]cidaas.ConsentVersionModel{*m.version})
	case r.Method == http.MethodPost && r.URL.Path == base+"locale":
		var l cidaas.ConsentLocalModel
		_ = json.NewDecoder(r.Body).Decode(&l)
		l.Locale = strings.ToLower(l.Locale)
		m.locales[l.Locale] = l
		respond(l)
	case r.Method == http.MethodGet && r.URL.Path == base+"locale/"+mockConsentVersionID:
		q := r.URL.Query().Get("locale")
		if q != strings.ToLower(q) {
			m.mixedCaseLookups++
		}
		l, ok := m.locales[strings.ToLower(q)]
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		respond(l)
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "status": http.StatusNotFound})
	}
}

func consentVersionMockConfig(baseURL string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "3.x"
}

resource "cidaas_consent_version" "v1" {
  version      = 1
  consent_id   = %q
  consent_type = "URL"
  consent_locales = [
    { locale = "de-DE", content = "<a href=\"{{url}}\">Datenschutz</a>", url = "https://example.com/de" },
    { locale = "en", content = "https://example.com/en", url = "https://example.com/en" },
  ]
}
`, baseURL, mockConsentID)
}

// #2653: consent-srv returns de-de for a locale configured as de-DE. The provider must read it
// back as de-DE, so there is no diff after apply, and an import with the stored (lower-case)
// locale must match the configuration too.
func TestConsentVersionMock_LocaleCasingNoDrift(t *testing.T) {
	m, srv := newMockConsentVersionAPI(t)
	cfg := consentVersionMockConfig(srv.URL)
	const name = "cidaas_consent_version.v1"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckTypeSetElemNestedAttrs(name, "consent_locales.*", map[string]string{"locale": "de-DE"}),
					resource.TestCheckTypeSetElemNestedAttrs(name, "consent_locales.*", map[string]string{"locale": "en"}),
				),
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config:            cfg,
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     mockConsentID + ":" + mockConsentVersionID + ":de-de:en",
				ImportStateVerify: true,
				// consent_type, version and the import-only locales are resolved by Read.
				ImportStateVerifyIgnore: []string{"consent_type", "version"},
			},
		},
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mixedCaseLookups != 0 {
		t.Fatalf("%d GET locale lookups were not sent lower-cased", m.mixedCaseLookups)
	}
}
