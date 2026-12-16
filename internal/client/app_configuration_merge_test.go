package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func mustDecodeObject(t *testing.T, s string) map[string]any {
	t.Helper()
	m, err := decodeJSONObject([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMergeAppConfiguration(t *testing.T) {
	t.Parallel()
	// Stored app as returned by GET: managed fields, unmodeled fields at every level and
	// server-owned read-only fields.
	current := mustDecodeObject(t, `{
		"_id": "doc-1",
		"client_id": "c1",
		"client_name": "old",
		"client_type": "SINGLE_PAGE",
		"created_time": "2026-01-01T00:00:00Z",
		"client_secrets": [{"client_secret": "s3cr3t"}],
		"signing_key_config": {"active_kid": "kid-1"},
		"client_display_name": "Shown Name",
		"application_meta_data": {"team": "a", "old": "x", "rfc7591": {"logo_uri": "https://l"}},
		"additional_access_token_payload": ["email"],
		"oidc_client_metadata": {"sector_identifier_uri": "https://s"},
		"par_config": {"require_par": true},
		"token_lifetimes": {"token_lifetime_in_seconds": 9007199254740993, "code_lifetime_in_seconds": 300},
		"redirect_uris": {"redirect_uris": ["https://a"], "allowed_web_origins": ["https://o"]},
		"identity_providers": {
			"providers": [{"provider_id": "google"}],
			"webfinger": "no_redirection",
			"net_id": {"https://crms.netid.de/properties/tapp_id": "tapp"}
		},
		"authentication_setup": {"allow_guest_login": true, "unmodeled_flag": true}
	}`)
	visible := false
	lifetime := int64(600)
	desired := AppConfigurationModel{
		ClientID:            "c1",
		ClientName:          "new",
		ClientType:          "SINGLE_PAGE",
		Owner:               OwnerClient,
		RedirectURIs:        &RedirectURIsConfig{RedirectURIs: []string{"https://b"}},
		TokenLifetimes:      &TokenLifetimesConfig{TokenLifetimeInSeconds: &lifetime},
		AuthenticationSetup: &AuthenticationSetupConfig{IsRememberMeSelected: &visible},
		IdentityProviders: &IdentityProvidersConfig{
			Providers: []IdentityProviderRef{{ProviderID: "custom", IsProviderVisible: &visible}},
			Webfinger: "domain_based_redirection",
		},
		ApplicationMetadata: map[string]any{"team": "b"},
	}

	got, err := mergeAppConfiguration(current, desired)
	if err != nil {
		t.Fatal(err)
	}
	want := mustDecodeObject(t, `{
		"client_id": "c1",
		"client_name": "new",
		"client_type": "SINGLE_PAGE",
		"owner": "client",
		"application_meta_data": {"team": "b", "rfc7591": {"logo_uri": "https://l"}},
		"oidc_client_metadata": {"sector_identifier_uri": "https://s"},
		"par_config": {"require_par": true},
		"token_lifetimes": {"token_lifetime_in_seconds": 600},
		"redirect_uris": {"redirect_uris": ["https://b"]},
		"identity_providers": {
			"providers": [{"provider_id": "custom", "isProviderVisible": false}],
			"webfinger": "domain_based_redirection",
			"net_id": {"https://crms.netid.de/properties/tapp_id": "tapp"}
		},
		"authentication_setup": {"is_remember_me_selected": false, "unmodeled_flag": true}
	}`)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("merged body mismatch:\n%s", gotJSON)
	}
	// The stored document must not be mutated (it may be reused by the caller).
	if current["client_name"] != "old" {
		t.Fatalf("current mutated: client_name=%v", current["client_name"])
	}
	if ip := current["identity_providers"].(map[string]any); ip["webfinger"] != "no_redirection" {
		t.Fatalf("current nested object mutated: %v", ip)
	}
}

func TestMergeAppConfigurationKeepsLargeIntegers(t *testing.T) {
	t.Parallel()
	current := mustDecodeObject(t, `{"client_name":"a","client_type":"SINGLE_PAGE","ciba_config":{"interval":9007199254740993}}`)
	got, err := mergeAppConfiguration(current, AppConfigurationModel{ClientName: "a", ClientType: "SINGLE_PAGE"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got["ciba_config"])
	if string(raw) != `{"interval":9007199254740993}` {
		t.Fatalf("ciba_config=%s", raw)
	}
}

func TestAppConfigurationUpdatePreservesUnmanagedFields(t *testing.T) {
	t.Parallel()
	const clientID = "c1"
	var putBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"success":true,"status":200,"data":{
				"client_id":"c1","client_name":"old","client_type":"SINGLE_PAGE",
				"client_secrets":[{"client_secret":"s3cr3t"}],
				"application_meta_data":{"k":"v"},"client_display_name":"Shown",
				"identity_providers":{"providers":[{"provider_id":"google"}],"webfinger":"no_redirection"}}}`)
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(b, &putBody); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"success":true,"status":200,"data":{"client_id":"c1","client_name":"new","client_type":"SINGLE_PAGE"}}`)
		default:
			http.Error(w, "unexpected", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	svc := NewAppConfigurationService(Config{BaseURL: srv.URL, AccessToken: "tok"})
	// Mirrors a plan where identity_providers, client_display_name and application_meta_data are
	// managed elsewhere: the resource then passes the prior values (UseStateForUnknown); here we
	// check the client keeps fields the model omits entirely.
	if _, err := svc.Update(context.Background(), clientID, AppConfigurationModel{
		ClientName:          "new",
		ClientType:          "SINGLE_PAGE",
		ClientDisplayName:   "Shown",
		ApplicationMetadata: map[string]any{"k": "v"},
		IdentityProviders:   &IdentityProvidersConfig{Providers: []IdentityProviderRef{{ProviderID: "google"}}, Webfinger: "no_redirection"},
	}); err != nil {
		t.Fatal(err)
	}
	if putBody["client_name"] != "new" || putBody["client_display_name"] != "Shown" {
		t.Fatalf("put body=%v", putBody)
	}
	if _, leaked := putBody["client_secrets"]; leaked {
		t.Fatalf("client_secrets must not be sent back: %v", putBody)
	}
	ip, _ := putBody["identity_providers"].(map[string]any)
	if ip["webfinger"] != "no_redirection" {
		t.Fatalf("identity_providers=%v", putBody["identity_providers"])
	}
}

// oauth_standard is settable (#5673) and tagged merge:"keep": an empty value keeps the stored one,
// an explicit value replaces it.
func TestMergeAppConfiguration_KeepsOAuthStandard(t *testing.T) {
	t.Parallel()
	current := mustDecodeObject(t, `{"client_name":"a","client_type":"SINGLE_PAGE","oauth_standard":"OAuth2.0"}`)
	for desired, want := range map[string]string{"": "OAuth2.0", "OAuth2.1": "OAuth2.1"} {
		out, err := mergeAppConfiguration(current, AppConfigurationModel{ClientName: "a", ClientType: "SINGLE_PAGE", OAuthStandard: desired})
		if err != nil {
			t.Fatal(err)
		}
		if out["oauth_standard"] != want {
			t.Fatalf("desired %q: oauth_standard = %v, want %s", desired, out["oauth_standard"], want)
		}
	}
}

// #2654 / #5673: a managed object the provider doesn't send keeps its unmodeled sub-fields
// (identity_providers.net_id), and owner_ship_details.groupIds is never touched.
func TestMergeAppConfiguration_AbsentObjectKeepsUnmodeledSubFields(t *testing.T) {
	t.Parallel()
	current := mustDecodeObject(t, `{"client_name":"a","client_type":"SINGLE_PAGE",
		"identity_providers":{"providers":[{"provider_id":"p1"}],"net_id":{"client_id":"n"}},
		"owner_ship_details":{"company_name":"Old","groupIds":["dev-group"]}}`)
	out, err := mergeAppConfiguration(current, AppConfigurationModel{
		ClientName: "a", ClientType: "SINGLE_PAGE",
		OwnershipDetails: &OwnershipDetailsConfig{CompanyName: "New"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ip, ok := out["identity_providers"].(map[string]any)
	if !ok || ip["net_id"] == nil {
		t.Fatalf("identity_providers = %v, want net_id kept", out["identity_providers"])
	}
	if _, ok := ip["providers"]; ok {
		t.Fatalf("modeled providers must be removed when identity_providers isn't sent: %v", ip)
	}
	osd := out["owner_ship_details"].(map[string]any)
	if osd["company_name"] != "New" || fmt.Sprint(osd["groupIds"]) != "[dev-group]" {
		t.Fatalf("owner_ship_details = %v", osd)
	}
}

// Values unknown in the plan (no state yet, e.g. provider upgrade with -refresh=false) keep the
// stored value instead of being removed by the update.
func TestMergeAppConfigurationKeepsUnknownPaths(t *testing.T) {
	t.Parallel()
	current := map[string]any{
		"client_name":               "app",
		"authorizationDetailsTypes": []any{"payment"},
		"owner_ship_details":        map[string]any{"company_name": "Co", "contacts": []any{"a@example.com"}},
		"client_auth_config":        map[string]any{"token_endpoint_auth_method": "private_key_jwt", "jwks_uri": "https://example.com/jwks"},
		"oidc_client_metadata":      map[string]any{"initiate_login_uri": "https://example.com/login", "client_uri": "https://example.com"},
	}
	body, err := mergeAppConfiguration(current, AppConfigurationModel{
		ClientName:         "app",
		OwnershipDetails:   &OwnershipDetailsConfig{CompanyName: "Co"},
		ClientAuthConfig:   &AuthConfig{TokenEndpointAuthMethod: "private_key_jwt"},
		OIDCClientMetadata: &OIDCClientMetadata{InitiateLoginURI: "https://example.com/new"},
		KeepStored: []string{"authorizationDetailsTypes", "owner_ship_details.contacts", "client_auth_config.jwks_uri",
			"oidc_client_metadata.client_uri"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body["authorizationDetailsTypes"] == nil {
		t.Fatalf("authorizationDetailsTypes removed: %v", body)
	}
	if osd := body["owner_ship_details"].(map[string]any); osd["contacts"] == nil {
		t.Fatalf("contacts removed: %v", osd)
	}
	if cac := body["client_auth_config"].(map[string]any); cac["jwks_uri"] != "https://example.com/jwks" {
		t.Fatalf("jwks_uri removed: %v", cac)
	}
	meta := body["oidc_client_metadata"].(map[string]any)
	if meta["client_uri"] != "https://example.com" || meta["initiate_login_uri"] != "https://example.com/new" {
		t.Fatalf("oidc_client_metadata = %v", meta)
	}
	// Without KeepStored, a managed sub-field missing from the model is removed (clearing works).
	body, _ = mergeAppConfiguration(current, AppConfigurationModel{
		ClientName:       "app",
		OwnershipDetails: &OwnershipDetailsConfig{CompanyName: "Co"},
	})
	if osd := body["owner_ship_details"].(map[string]any); osd["contacts"] != nil {
		t.Fatalf("contacts not cleared: %v", osd)
	}
}

// A map field unknown in the plan (application_meta_data after an upgrade from 4.1.2 with
// -refresh=false) keeps the stored map, string entries included.
func TestMergeAppConfigurationKeepsUnknownMap(t *testing.T) {
	t.Parallel()
	current := map[string]any{
		"client_name":           "app",
		"application_meta_data": map[string]any{"team": "payments", "rfc7591": map[string]any{"x": "y"}},
	}
	body, err := mergeAppConfiguration(current, AppConfigurationModel{ClientName: "app", KeepStored: []string{"application_meta_data"}})
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := body["application_meta_data"].(map[string]any)
	if meta["team"] != "payments" || meta["rfc7591"] == nil {
		t.Fatalf("application_meta_data = %v", body["application_meta_data"])
	}
}

// TestMergeDropsLeftoverCiba: the legacy API gives every app backchannel_token_delivery_mode poll
// (app-model appv1.NewAppAccessor); app-srv rejects any CIBA setting on a public client (#2655).
func TestMergeDropsLeftoverCiba(t *testing.T) {
	t.Parallel()
	legacyDefault := map[string]any{"backchannel_token_delivery_mode": "poll"}
	realCiba := map[string]any{"backchannel_token_delivery_mode": "ping", "backchannel_client_notification_endpoint": "https://app.example.com/ciba"}
	method := func(m string) *AuthConfig { return &AuthConfig{TokenEndpointAuthMethod: m} }
	cases := []struct {
		name     string
		stored   map[string]any
		desired  AppConfigurationModel
		wantCiba bool
	}{
		{"public: leftover default removed", legacyDefault, AppConfigurationModel{ClientAuthConfig: method("none")}, false},
		{"public: any stored CIBA removed", realCiba, AppConfigurationModel{ClientAuthConfig: method("none")}, false},
		{"public via stored method (desired has none)", legacyDefault, AppConfigurationModel{}, false},
		{"confidential, plan has none: legacy default removed", legacyDefault, AppConfigurationModel{ClientAuthConfig: method("client_secret_post")}, false},
		{"confidential, plan has none: real CIBA kept (merge:keep)", realCiba, AppConfigurationModel{ClientAuthConfig: method("client_secret_post")}, true},
		{"confidential, plan has the default: sent", legacyDefault, AppConfigurationModel{
			ClientAuthConfig: method("client_secret_post"), CibaConfig: &CibaConfig{BackchannelTokenDeliveryMode: "poll"},
		}, true},
		{"confidential, ciba not read yet (KeepStored): kept", legacyDefault, AppConfigurationModel{
			ClientAuthConfig: method("client_secret_post"), KeepStored: []string{"ciba_config.backchannel_token_delivery_mode"},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stored := map[string]any{"client_id": "c1", "ciba_config": tc.stored}
			if tc.name == "public via stored method (desired has none)" {
				stored["client_auth_config"] = map[string]any{"token_endpoint_auth_method": "none"}
			}
			out, err := mergeAppConfiguration(stored, tc.desired)
			if err != nil {
				t.Fatal(err)
			}
			if _, has := out["ciba_config"]; has != tc.wantCiba {
				t.Fatalf("ciba_config in PUT body = %v, want present=%v (body %v)", out["ciba_config"], tc.wantCiba, out)
			}
		})
	}
}

func TestIsLegacyCibaDefault(t *testing.T) {
	t.Parallel()
	yes := []any{
		map[string]any{"backchannel_token_delivery_mode": "poll"},
		map[string]any{"backchannel_token_delivery_mode": "poll", "backchannel_client_notification_endpoint": ""},
	}
	no := []any{
		nil, "poll", map[string]any{},
		map[string]any{"backchannel_token_delivery_mode": "ping", "backchannel_client_notification_endpoint": "https://x"},
		map[string]any{"backchannel_token_delivery_mode": "poll", "backchannel_authentication_request_signing_alg": "RS256"},
		map[string]any{"backchannel_token_delivery_mode": "poll", "backchannel_user_code_parameter": false},
	}
	for _, v := range yes {
		if !IsLegacyCibaDefault(v) {
			t.Errorf("IsLegacyCibaDefault(%v) = false, want true", v)
		}
	}
	for _, v := range no {
		if IsLegacyCibaDefault(v) {
			t.Errorf("IsLegacyCibaDefault(%v) = true, want false", v)
		}
	}
}
