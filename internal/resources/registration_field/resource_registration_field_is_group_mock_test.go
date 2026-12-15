package registrationfield_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const fieldsPath = "/fieldsetup-srv/fields"

// mockFieldSetupAPI mimics fieldsetup-srv StoreField: an update is a $set of the whole payload, and
// is_group has no omitempty in the service model, so a payload without is_group stores null and
// "is_group": false stores false. That is what made Terraform updates reset group flags.
type mockFieldSetupAPI struct {
	mu     sync.Mutex
	fields map[string]map[string]any
	posts  []map[string]any
	nextID int
}

func newMockFieldSetupAPI(t *testing.T) (*mockFieldSetupAPI, *httptest.Server) {
	t.Helper()
	m := &mockFieldSetupAPI{fields: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(server.Close)
	return m, server
}

func (m *mockFieldSetupAPI) seed(field map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	field["_id"] = fmt.Sprintf("id-%d", m.nextID)
	m.fields[field["fieldKey"].(string)] = field
}

func (m *mockFieldSetupAPI) set(key, attr string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fields[key][attr] = value
}

func (m *mockFieldSetupAPI) isGroup(key string) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fields[key]["is_group"]
}

func (m *mockFieldSetupAPI) postsFor(key string) []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []map[string]any
	for _, p := range m.posts {
		if p["fieldKey"] == key {
			out = append(out, p)
		}
	}
	return out
}

func (m *mockFieldSetupAPI) serve(w http.ResponseWriter, r *http.Request) {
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
	case r.URL.Path == fieldsPath && r.Method == http.MethodPost:
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(http.StatusBadRequest, "invalid body")
			return
		}
		sent := make(map[string]any, len(body))
		for k, v := range body {
			sent[k] = v
		}
		m.posts = append(m.posts, sent)
		key, _ := body["fieldKey"].(string)
		if _, sent := body["is_group"]; !sent {
			body["is_group"] = nil // no omitempty in fieldsetup-srv: $set stores null
		}
		if body["dataType"] == "GROUPING" {
			body["baseDataType"] = ""
		} else if body["baseDataType"] == nil {
			body["baseDataType"] = "string"
		}
		existing, ok := m.fields[key]
		if !ok {
			m.nextID++
			body["_id"] = fmt.Sprintf("id-%d", m.nextID)
			if o, _ := body["order"].(float64); o == 0 {
				body["order"] = float64(m.nextID)
			}
			m.fields[key] = body
			respond(http.StatusCreated, body)
			return
		}
		body["_id"] = existing["_id"]
		body["fieldType"] = existing["fieldType"]
		if o, _ := body["order"].(float64); o == 0 {
			body["order"] = existing["order"]
		}
		for k, v := range body { // $set of the whole payload
			existing[k] = v
		}
		respond(http.StatusOK, existing)
	case strings.HasPrefix(r.URL.Path, fieldsPath+"/") && r.Method == http.MethodGet:
		if f, ok := m.fields[strings.TrimPrefix(r.URL.Path, fieldsPath+"/")]; ok {
			respond(http.StatusOK, f)
			return
		}
		fail(http.StatusNotFound, "resource not found")
	case strings.HasPrefix(r.URL.Path, fieldsPath+"/") && r.Method == http.MethodDelete:
		key := strings.TrimPrefix(r.URL.Path, fieldsPath+"/")
		if _, ok := m.fields[key]; !ok {
			fail(http.StatusNotFound, "resource not found")
			return
		}
		delete(m.fields, key)
		respond(http.StatusOK, true)
	default:
		fail(http.StatusNotFound, "not found")
	}
}

func groupFieldConfig(baseURL, fieldType, key, name string) string {
	return fmt.Sprintf(`
provider "cidaas" {
  base_url       = %q
  client_id      = "mock"
  client_secret  = "mock"
  cidaas_version = "4.x"
}

resource "cidaas_registration_field" "group" {
  data_type  = "GROUPING"
  field_key  = %q
  field_type = %q
  order      = 1
  local_texts = [
    {
      locale = "en-US"
      name   = %q
    }
  ]
}
`, baseURL, key, fieldType, name)
}

func expectIsGroup(m *mockFieldSetupAPI, key string, want any) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if got := m.isGroup(key); got != want {
			return fmt.Errorf("stored is_group of %s = %v, want %v", key, got, want)
		}
		return nil
	}
}

func TestRegistrationFieldMock_KeepsIsGroup(t *testing.T) {
	m, server := newMockFieldSetupAPI(t)
	const key = "tf_group"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// New field: is_group is not sent at all.
				Config: groupFieldConfig(server.URL, "CUSTOM", key, "Group"),
				Check: func(_ *terraform.State) error {
					posts := m.postsFor(key)
					if _, sent := posts[len(posts)-1]["is_group"]; sent {
						return fmt.Errorf("is_group must not be sent for a new field: %v", posts[len(posts)-1])
					}
					return nil
				},
			},
			{
				// Marked as group outside Terraform (Admin UI), then a Terraform update must keep it.
				PreConfig: func() { m.set(key, "is_group", true) },
				Config:    groupFieldConfig(server.URL, "CUSTOM", key, "Group renamed"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("cidaas_registration_field.group", "local_texts.0.name", "Group renamed"),
					expectIsGroup(m, key, true),
				),
			},
			{
				// false set outside Terraform is kept as well (no forced value either way).
				PreConfig: func() { m.set(key, "is_group", false) },
				Config:    groupFieldConfig(server.URL, "CUSTOM", key, "Group renamed again"),
				Check:     expectIsGroup(m, key, false),
			},
		},
	})
}

func TestRegistrationFieldMock_SystemGroupKeepsIsGroup(t *testing.T) {
	m, server := newMockFieldSetupAPI(t)
	const key = "address"
	// SYSTEM group seeded by cidaas. "Creating" it in Terraform updates the existing field.
	m.seed(map[string]any{
		"fieldKey": key, "fieldType": "SYSTEM", "dataType": "GROUPING", "baseDataType": "",
		"is_group": true, "enabled": true, "order": float64(7), "parent_group_id": "DEFAULT",
		"localeTexts": []any{map[string]any{"locale": "en-US", "name": "Address"}},
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: groupFieldConfig(server.URL, "SYSTEM", key, "Address"),
				Check:  expectIsGroup(m, key, true),
			},
			{
				Config: groupFieldConfig(server.URL, "SYSTEM", key, "Postal address"),
				Check:  expectIsGroup(m, key, true),
			},
		},
	})
}
