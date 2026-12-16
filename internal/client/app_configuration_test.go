package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAppConfigurationCreateGetUpdateDelete(t *testing.T) {
	t.Parallel()
	const clientID = "550e8400-e29b-41d4-a716-446655440010"
	var createBody AppConfigurationModel
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app-srv/apps/":
			if err := json.NewDecoder(r.Body).Decode(&createBody); err != nil {
				t.Fatal(err)
			}
			if createBody.ClientName != "tf-app-test" {
				t.Fatalf("client_name=%q", createBody.ClientName)
			}
			if createBody.Owner != OwnerClient {
				t.Fatalf("owner=%q want %q", createBody.Owner, OwnerClient)
			}
			if createBody.Scopes == nil || createBody.Scopes.AllowedScopes[0] != "openid" {
				t.Fatalf("scopes=%v", createBody.Scopes)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(AppConfigurationResponse{
				Success: true,
				Status:  200,
				Data: AppConfigurationModel{
					ID:         "doc-id",
					ClientID:   clientID,
					ClientName: createBody.ClientName,
					ClientType: createBody.ClientType,
					Scopes:     createBody.Scopes,
					SigningKeyConfig: &SigningKeyConfig{
						ActiveKID: "kid-1",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/app-srv/apps/"+clientID:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(AppConfigurationResponse{
				Success: true,
				Status:  200,
				Data: AppConfigurationModel{
					ClientID:   clientID,
					ClientName: "tf-app-test",
					ClientType: "NON_INTERACTIVE",
					Scopes:     &ScopesConfig{AllowedScopes: []string{"openid"}},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/app-srv/apps/"+clientID:
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"client_name":"updated"`) {
				t.Fatalf("body=%s", b)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(AppConfigurationResponse{
				Success: true,
				Status:  200,
				Data: AppConfigurationModel{
					ClientID:   clientID,
					ClientName: "updated",
					ClientType: "NON_INTERACTIVE",
					Scopes:     &ScopesConfig{AllowedScopes: []string{"openid", "profile"}},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/app-srv/apps/"+clientID:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewAppConfigurationService(Config{BaseURL: srv.URL, AccessToken: "tok"})
	enabled := true
	out, err := svc.Create(context.Background(), AppConfigurationModel{
		ClientName: "tf-app-test",
		ClientType: "NON_INTERACTIVE",
		Owner:      OwnerClient,
		Enabled:    &enabled,
		GrantTypes: []string{"client_credentials"},
		Scopes:     &ScopesConfig{AllowedScopes: []string{"openid"}},
		OwnershipDetails: &OwnershipDetailsConfig{
			CompanyName:    "Test Corp",
			CompanyAddress: "1 Test Way",
			CompanyWebsite: "https://example.com",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Data.ClientID != clientID {
		t.Fatalf("client_id=%q", out.Data.ClientID)
	}

	got, err := svc.Get(context.Background(), clientID)
	if err != nil || got.Data.ClientName != "tf-app-test" {
		t.Fatalf("get: err=%v data=%+v", err, got)
	}

	updated, err := svc.Update(context.Background(), clientID, AppConfigurationModel{
		ClientName: "updated",
		ClientType: "NON_INTERACTIVE",
		Scopes:     &ScopesConfig{AllowedScopes: []string{"openid", "profile"}},
		OwnershipDetails: &OwnershipDetailsConfig{
			CompanyName:    "Test Corp",
			CompanyAddress: "1 Test Way",
			CompanyWebsite: "https://example.com",
		},
	})
	if err != nil || updated.Data.ClientName != "updated" {
		t.Fatalf("update: err=%v data=%+v", err, updated)
	}
	if err := svc.Delete(context.Background(), clientID); err != nil {
		t.Fatal(err)
	}
}

func TestAppConfigurationGetNotFound(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := NewAppConfigurationService(Config{BaseURL: srv.URL, AccessToken: "tok"})
	_, err := svc.Get(context.Background(), "missing")
	if err == nil || !strings.Contains(err.Error(), "resource not found") {
		t.Fatalf("err=%v", err)
	}
}

// Merged from #5673 onto the #2610 merge (mergeAppConfiguration): managed fields absent from the
// model are removed, unmanaged top-level and nested fields survive, and secrets are never sent.
func TestMergeAppConfigurationFrom5673Cases(t *testing.T) {
	t.Parallel()
	current := map[string]any{
		"client_name":    "old",
		"oauth_standard": "OAuth2.0",
		"jwe_enabled":    true,
		"par_config":     map[string]any{"require_par": true},
		"redirect_uris":  map[string]any{"redirect_uris": []any{"https://old"}},
		"client_secrets": []any{map[string]any{"client_secret": "s"}},
		"client_auth_config": map[string]any{
			"token_endpoint_auth_method": "client_secret_basic",
			"jwks_uri":                   "https://example.com/jwks",
		},
		"owner_ship_details": map[string]any{"company_name": "Old", "groupIds": []any{"dev-group"}},
	}
	body, err := mergeAppConfiguration(current, AppConfigurationModel{
		ClientName:       "new",
		OAuthStandard:    "OAuth2.0",
		OwnershipDetails: &OwnershipDetailsConfig{CompanyName: "New"},
		// jwks_uri is modeled since #2610: Terraform sends the value from state when it is not configured.
		ClientAuthConfig: &AuthConfig{TokenEndpointAuthMethod: "client_secret_post", JwksURI: "https://example.com/jwks"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body["client_name"] != "new" || body["oauth_standard"] != "OAuth2.0" {
		t.Fatalf("managed values = %v / %v", body["client_name"], body["oauth_standard"])
	}
	for _, k := range []string{"redirect_uris", "client_secrets"} {
		if _, ok := body[k]; ok {
			t.Fatalf("%s must not be sent (absent from the model / server-owned)", k)
		}
	}
	if body["jwe_enabled"] != true || body["par_config"] == nil {
		t.Fatalf("unmanaged keys not preserved: %v", body)
	}
	cac := body["client_auth_config"].(map[string]any)
	if cac["token_endpoint_auth_method"] != "client_secret_post" || cac["jwks_uri"] != "https://example.com/jwks" {
		t.Fatalf("client_auth_config = %v", cac)
	}
	osd := body["owner_ship_details"].(map[string]any)
	if osd["company_name"] != "New" || osd["groupIds"] == nil {
		t.Fatalf("owner_ship_details = %v (groupIds must be kept)", osd)
	}
}

func TestClientSecretsDecodeAndCurrentSecret(t *testing.T) {
	t.Parallel()
	var m AppConfigurationModel
	raw := `{"client_secrets":[
		{"secret_id":"a","client_secret":"old","client_secret_issued_at":1700000000000,"client_secret_expires_at":"2026-12-01T00:00:00Z"},
		{"secret_id":"b","client_secret":"new","client_secret_issued_at":"2026-11-01T00:00:00Z","client_secret_expires_at":null}]}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m.CurrentSecret() != "new" {
		t.Fatalf("CurrentSecret = %q", m.CurrentSecret())
	}
	if m.ClientSecrets[0].ClientSecretIssuedAt != "1700000000000" || m.ClientSecrets[1].ClientSecretExpiresAt != "" {
		t.Fatalf("timestamps = %+v", m.ClientSecrets)
	}
	if (AppConfigurationModel{}).CurrentSecret() != "" {
		t.Fatal("CurrentSecret on empty model must be empty")
	}
}

// TestCurrentSecretRule mirrors app-model migration.legacyClientSecret (the value cidaas_app shows):
// newest live secret by issued_at, later entry on a tie, else the first non-empty one.
func TestCurrentSecretRule(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	past, future := "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z"
	sec := func(value, issued, expires string) SecretData {
		return SecretData{ClientSecret: value, ClientSecretIssuedAt: FlexTimestamp(issued), ClientSecretExpiresAt: FlexTimestamp(expires)}
	}
	cases := []struct {
		name    string
		secrets []SecretData
		want    string
	}{
		{"no secrets", nil, ""},
		{"one secret", []SecretData{sec("A", "2026-01-01T00:00:00Z", "")}, "A"},
		{"rotation: old retiring, new appended", []SecretData{
			sec("old", "2026-01-01T00:00:00Z", future), sec("new", "2026-11-01T00:00:00Z", ""),
		}, "new"},
		// v1 -> v3 migration appends the legacy top-level secret with issued_at = app creation time.
		{"legacy secret appended with an older issued_at", []SecretData{
			sec("x", "2025-06-01T00:00:00Z", ""), sec("y", "2022-01-01T00:00:00Z", ""),
		}, "x"},
		{"last entry expired", []SecretData{
			sec("A", "2026-01-01T00:00:00Z", ""), sec("B", "2026-11-01T00:00:00Z", past),
		}, "A"},
		{"expiry equal to now has passed", []SecretData{
			sec("A", "2026-01-01T00:00:00Z", ""), sec("B", "2026-11-01T00:00:00Z", "2026-12-15T12:00:00Z"),
		}, "A"},
		{"expiry 0 never expires", []SecretData{
			sec("A", "2026-01-01T00:00:00Z", ""), sec("B", "2026-11-01T00:00:00Z", "0"),
		}, "B"},
		{"tie: later entry wins", []SecretData{
			sec("first", "2026-01-01T00:00:00Z", ""), sec("second", "2026-01-01T00:00:00Z", ""),
		}, "second"},
		{"missing issued_at sorts oldest", []SecretData{
			sec("dated", "2020-01-01T00:00:00Z", ""), sec("undated", "", ""),
		}, "dated"},
		{"no issued_at at all: later entry wins", []SecretData{sec("a", "", ""), sec("b", "", "")}, "b"},
		{"legacy unix millis timestamps", []SecretData{
			sec("newer", "1767225600000", ""), sec("older", "1640995200000", ""),
		}, "newer"},
		{"empty secret skipped", []SecretData{
			sec("A", "2026-01-01T00:00:00Z", ""), sec("", "2026-11-01T00:00:00Z", ""),
		}, "A"},
		{"all expired: first non-empty", []SecretData{
			sec("", "2026-01-01T00:00:00Z", past), sec("A", "2026-02-01T00:00:00Z", past), sec("B", "2026-03-01T00:00:00Z", past),
		}, "A"},
		{"unreadable expiry treated as none", []SecretData{
			sec("A", "2026-01-01T00:00:00Z", ""), sec("B", "2026-11-01T00:00:00Z", "not-a-date"),
		}, "B"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := AppConfigurationModel{ClientSecrets: tc.secrets}
			if got := m.currentSecretAt(now); got != tc.want {
				t.Fatalf("currentSecretAt = %q, want %q", got, tc.want)
			}
		})
	}
}
