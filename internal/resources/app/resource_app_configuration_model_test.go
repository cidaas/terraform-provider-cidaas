package app

import (
	"context"
	"slices"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/util"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

func TestToModelSetsOwnerClient(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientName: types.StringValue("app-1"),
		ClientType: types.StringValue("NON_INTERACTIVE"),
		Enabled:    types.BoolValue(true),
		Scopes: types.ObjectValueMust(scopesAttrTypes(), map[string]attr.Value{
			"allowed_scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringValue("openid")}),
			"default_scopes": types.ListValueMust(types.StringType, []attr.Value{}),
		}),
		OwnershipDetails: types.ObjectValueMust(ownershipDetailsAttrTypes(), map[string]attr.Value{
			"company_name":    types.StringValue("Co"),
			"company_address": types.StringValue("Addr"),
			"company_website": types.StringValue("https://example.com"),
			"description":     types.StringNull(),
			"contacts":        types.ListNull(types.StringType),
		}),
	}
	diags := cfg.extract(context.Background())
	if diags.HasError() {
		t.Fatalf("extract: %v", diags)
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	if model.Owner != client.OwnerClient {
		t.Fatalf("owner=%q want %q", model.Owner, client.OwnerClient)
	}
}

func TestFlattenAppConfigurationPreservesOwner(t *testing.T) {
	t.Parallel()
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID:   "id-1",
		ClientName: "app-1",
		ClientType: "NON_INTERACTIVE",
		Owner:      client.OwnerClient,
		Scopes:     &client.ScopesConfig{AllowedScopes: []string{"openid"}},
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if cfg.Owner.ValueString() != client.OwnerClient {
		t.Fatalf("owner=%q", cfg.Owner.ValueString())
	}
}

func TestToModelSendsPKCECodeChallengeMethod(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientName: types.StringValue("app-pkce"),
		ClientType: types.StringValue("SINGLE_PAGE"),
		Enabled:    types.BoolValue(true),
		PKCE: types.ObjectValueMust(pkceAttrTypes(), map[string]attr.Value{
			"require_pkce":          types.BoolValue(true),
			"code_challenge_method": types.ListValueMust(types.StringType, []attr.Value{types.StringValue("S256")}),
		}),
		Scopes: types.ObjectValueMust(scopesAttrTypes(), map[string]attr.Value{
			"allowed_scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringValue("openid")}),
			"default_scopes": types.ListValueMust(types.StringType, []attr.Value{}),
		}),
		OwnershipDetails: types.ObjectValueMust(ownershipDetailsAttrTypes(), map[string]attr.Value{
			"company_name":    types.StringValue("Co"),
			"company_address": types.StringValue("Addr"),
			"company_website": types.StringValue("https://example.com"),
			"description":     types.StringNull(),
			"contacts":        types.ListNull(types.StringType),
		}),
	}
	diags := cfg.extract(context.Background())
	if diags.HasError() {
		t.Fatalf("extract: %v", diags)
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	if model.PKCE == nil || model.PKCE.RequirePKCE == nil || !*model.PKCE.RequirePKCE {
		t.Fatalf("PKCE.RequirePKCE=%v", model.PKCE)
	}
	if len(model.PKCE.CodeChallengeMethod) != 1 || model.PKCE.CodeChallengeMethod[0] != "S256" {
		t.Fatalf("PKCE.CodeChallengeMethod=%v", model.PKCE.CodeChallengeMethod)
	}
}

func TestFlattenAppConfigurationReadsPKCEFromAPI(t *testing.T) {
	t.Parallel()
	reqPKCE := true
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID:   "id-1",
		ClientName: "app-1",
		ClientType: "SINGLE_PAGE",
		PKCE: &client.PKCEConfig{
			RequirePKCE:         &reqPKCE,
			CodeChallengeMethod: []string{"S256"},
		},
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if cfg.PKCE.IsNull() {
		t.Fatal("expected pkce from API")
	}
	var pkce pkceConfig
	if d := cfg.PKCE.As(context.Background(), &pkce, basetypes.ObjectAsOptions{}); d.HasError() {
		t.Fatalf("pkce.As: %v", d)
	}
	if pkce.RequirePKCE.IsNull() || !pkce.RequirePKCE.ValueBool() {
		t.Fatalf("require_pkce=%v", pkce.RequirePKCE)
	}
	methods := util.ListToStrings(pkce.CodeChallengeMethod)
	if len(methods) != 1 || methods[0] != "S256" {
		t.Fatalf("code_challenge_method=%v", methods)
	}
}

func TestToModelPreservesExplicitClientID(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientID:   types.StringValue("custom-client-id"),
		ClientName: types.StringValue("app-1"),
		ClientType: types.StringValue("NON_INTERACTIVE"),
		Enabled:    types.BoolValue(true),
		Scopes: types.ObjectValueMust(scopesAttrTypes(), map[string]attr.Value{
			"allowed_scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringValue("openid")}),
			"default_scopes": types.ListValueMust(types.StringType, []attr.Value{}),
		}),
		OwnershipDetails: types.ObjectValueMust(ownershipDetailsAttrTypes(), map[string]attr.Value{
			"company_name":    types.StringValue("Co"),
			"company_address": types.StringValue("Addr"),
			"company_website": types.StringValue("https://example.com"),
			"description":     types.StringNull(),
			"contacts":        types.ListNull(types.StringType),
		}),
	}
	diags := cfg.extract(context.Background())
	if diags.HasError() {
		t.Fatalf("extract: %v", diags)
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	if model.ClientID != "custom-client-id" {
		t.Fatalf("ClientID=%q", model.ClientID)
	}
}

func TestListToStringsSkipsUnknownElements(t *testing.T) {
	t.Parallel()
	l := types.ListValueMust(types.StringType, []attr.Value{
		types.StringValue("openid"),
		types.StringUnknown(),
		types.StringValue("profile"),
		types.StringNull(),
	})
	got := util.ListToStrings(l)
	if len(got) != 2 || got[0] != "openid" || got[1] != "profile" {
		t.Fatalf("got %v", got)
	}
}

func TestToModelSendsIdentityProviders(t *testing.T) {
	t.Parallel()
	providerType := types.ObjectType{AttrTypes: identityProviderAttrTypes()}
	cfg := appConfigurationConfig{
		ClientName: types.StringValue("app-idp"),
		ClientType: types.StringValue("SINGLE_PAGE"),
		Enabled:    types.BoolValue(true),
		Scopes: types.ObjectValueMust(scopesAttrTypes(), map[string]attr.Value{
			"allowed_scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringValue("openid")}),
			"default_scopes": types.ListValueMust(types.StringType, []attr.Value{}),
		}),
		OwnershipDetails: types.ObjectValueMust(ownershipDetailsAttrTypes(), map[string]attr.Value{
			"company_name":    types.StringValue("Co"),
			"company_address": types.StringValue("Addr"),
			"company_website": types.StringValue("https://example.com"),
			"description":     types.StringNull(),
			"contacts":        types.ListNull(types.StringType),
		}),
		IdentityProviders: types.ObjectValueMust(identityProvidersAttrTypes(), map[string]attr.Value{
			"providers": types.ListValueMust(providerType, []attr.Value{
				types.ObjectValueMust(identityProviderAttrTypes(), map[string]attr.Value{
					"provider_id":         types.StringValue("idp-1"),
					"is_provider_visible": types.BoolValue(true),
				}),
				types.ObjectValueMust(identityProviderAttrTypes(), map[string]attr.Value{
					"provider_id":         types.StringValue("idp-2"),
					"is_provider_visible": types.BoolValue(false),
				}),
			}),
			"webfinger": types.StringValue("no_redirection"),
		}),
	}
	diags := cfg.extract(context.Background())
	if diags.HasError() {
		t.Fatalf("extract: %v", diags)
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	ip := model.IdentityProviders
	if ip == nil || len(ip.Providers) != 2 {
		t.Fatalf("IdentityProviders=%+v", ip)
	}
	if ip.Providers[0].ProviderID != "idp-1" || ip.Providers[0].IsProviderVisible == nil || !*ip.Providers[0].IsProviderVisible {
		t.Fatalf("providers[0]=%+v", ip.Providers[0])
	}
	if ip.Providers[1].ProviderID != "idp-2" || ip.Providers[1].IsProviderVisible == nil || *ip.Providers[1].IsProviderVisible {
		t.Fatalf("providers[1]=%+v", ip.Providers[1])
	}
	if ip.Webfinger != "no_redirection" {
		t.Fatalf("webfinger=%q", ip.Webfinger)
	}
}

func TestToModelOmitsIdentityProvidersWhenUnset(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientName:        types.StringValue("app-1"),
		ClientType:        types.StringValue("NON_INTERACTIVE"),
		IdentityProviders: types.ObjectNull(identityProvidersAttrTypes()),
	}
	if diags := cfg.extract(context.Background()); diags.HasError() {
		t.Fatalf("extract: %v", diags)
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	if model.IdentityProviders != nil {
		t.Fatalf("IdentityProviders=%+v want nil", model.IdentityProviders)
	}
}

func TestFlattenAppConfigurationReadsIdentityProviders(t *testing.T) {
	t.Parallel()
	hidden := false
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID:   "id-1",
		ClientName: "app-1",
		ClientType: "SINGLE_PAGE",
		IdentityProviders: &client.IdentityProvidersConfig{
			Providers: []client.IdentityProviderRef{
				{ProviderID: "idp-1"},
				{ProviderID: "idp-2", IsProviderVisible: &hidden},
			},
			Webfinger: "domain_based_redirection",
		},
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	var ip identityProvidersConfig
	if d := cfg.IdentityProviders.As(context.Background(), &ip, basetypes.ObjectAsOptions{}); d.HasError() {
		t.Fatalf("identity_providers.As: %v", d)
	}
	var providers []identityProviderRef
	if d := ip.Providers.ElementsAs(context.Background(), &providers, false); d.HasError() {
		t.Fatalf("providers.ElementsAs: %v", d)
	}
	if len(providers) != 2 {
		t.Fatalf("providers=%v", providers)
	}
	// Omitted isProviderVisible reads back as visible.
	if providers[0].ProviderID.ValueString() != "idp-1" || !providers[0].IsProviderVisible.ValueBool() {
		t.Fatalf("providers[0]=%+v", providers[0])
	}
	if providers[1].ProviderID.ValueString() != "idp-2" || providers[1].IsProviderVisible.ValueBool() {
		t.Fatalf("providers[1]=%+v", providers[1])
	}
	if ip.Webfinger.ValueString() != "domain_based_redirection" {
		t.Fatalf("webfinger=%v", ip.Webfinger)
	}
}

func TestFlattenAppConfigurationIdentityProvidersNullWhenEmpty(t *testing.T) {
	t.Parallel()
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID:          "id-1",
		ClientName:        "app-1",
		ClientType:        "SINGLE_PAGE",
		IdentityProviders: &client.IdentityProvidersConfig{},
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if !cfg.IdentityProviders.IsNull() {
		t.Fatalf("identity_providers=%v want null", cfg.IdentityProviders)
	}
}

func TestToModelSendsAdditionalAccessTokenPayload(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientName:                   types.StringValue("app-1"),
		ClientType:                   types.StringValue("SINGLE_PAGE"),
		AdditionalAccessTokenPayload: util.SetValueOrEmpty([]string{"email", "roles"}),
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	got := model.AdditionalAccessTokenPayload
	slices.Sort(got)
	if !slices.Equal(got, []string{"email", "roles"}) {
		t.Fatalf("additional_access_token_payload=%v", got)
	}
}

func TestToModelOmitsAdditionalAccessTokenPayloadWhenUnknown(t *testing.T) {
	t.Parallel()
	cfg := appConfigurationConfig{
		ClientName:                   types.StringValue("app-1"),
		ClientType:                   types.StringValue("SINGLE_PAGE"),
		AdditionalAccessTokenPayload: types.SetUnknown(types.StringType),
	}
	model, diags := cfg.toModel(context.Background())
	if diags.HasError() {
		t.Fatalf("toModel: %v", diags)
	}
	if model.AdditionalAccessTokenPayload != nil {
		t.Fatalf("additional_access_token_payload=%v want nil", model.AdditionalAccessTokenPayload)
	}
}

func TestFlattenAppConfigurationAdditionalAccessTokenPayload(t *testing.T) {
	t.Parallel()
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID:                     "id-1",
		ClientName:                   "app-1",
		ClientType:                   "SINGLE_PAGE",
		AdditionalAccessTokenPayload: []string{"email"},
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if got := util.SetToStrings(cfg.AdditionalAccessTokenPayload); !slices.Equal(got, []string{"email"}) {
		t.Fatalf("additional_access_token_payload=%v", got)
	}

	// Unset on the API reads back as an empty (known) set, not null.
	cfg, diags = flattenAppConfiguration(client.AppConfigurationModel{ClientID: "id-2", ClientName: "app-2", ClientType: "SINGLE_PAGE"})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if cfg.AdditionalAccessTokenPayload.IsNull() || len(cfg.AdditionalAccessTokenPayload.Elements()) != 0 {
		t.Fatalf("additional_access_token_payload=%v want empty set", cfg.AdditionalAccessTokenPayload)
	}
}

// Values unknown in an update plan (state from an older provider, -refresh=false) are taken from
// the app; known values and the client secret stay as planned.
func TestFillUnknownFromApp(t *testing.T) {
	t.Parallel()
	app, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID: "id-1", ClientName: "app", ClientType: "NON_INTERACTIVE", ClientDisplayName: "From UI",
		HostedPagesLayoutID: "layout-1",
		OwnershipDetails:    &client.OwnershipDetailsConfig{CompanyName: "Co", Description: "UI desc"},
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	plan := app
	plan.ClientName = types.StringValue("renamed")
	plan.ClientDisplayName = types.StringUnknown()
	plan.HostedPagesLayoutID = types.StringUnknown()
	plan.ClientSecret = types.StringUnknown()
	attrs := plan.OwnershipDetails.Attributes()
	attrs["description"] = types.StringUnknown()
	plan.OwnershipDetails = types.ObjectValueMust(ownershipDetailsAttrTypes(), attrs)
	if !planHasUnknown(&plan) {
		t.Fatal("planHasUnknown = false")
	}
	fillUnknownFromApp(&plan, app)
	if plan.ClientDisplayName.ValueString() != "From UI" || plan.HostedPagesLayoutID.ValueString() != "layout-1" ||
		plan.ClientName.ValueString() != "renamed" || !plan.ClientSecret.IsUnknown() ||
		plan.OwnershipDetails.Attributes()["description"].(types.String).ValueString() != "UI desc" {
		t.Fatalf("plan after fill: %+v", plan)
	}
}

// TestFlattenWithoutOwnershipDetails: an app without owner_ship_details (e.g. created outside
// Terraform) flattens to a typed null, so the state can be set (Read / import work).
func TestFlattenWithoutOwnershipDetails(t *testing.T) {
	cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
		ClientID: "app-1", ClientName: "No Owner", ClientType: "NON_INTERACTIVE",
	})
	if diags.HasError() {
		t.Fatalf("flatten: %v", diags)
	}
	if !cfg.OwnershipDetails.IsNull() {
		t.Fatalf("ownership_details = %v, want null", cfg.OwnershipDetails)
	}
	// An untyped empty object is also "null", but has no attribute types and can't be set in state.
	got := cfg.OwnershipDetails.AttributeTypes(context.Background())
	if len(got) != len(ownershipDetailsAttrTypes()) {
		t.Fatalf("ownership_details must be a typed null, attribute types = %v", got)
	}
}

// TestFlattenHidesCibaForPublicClient: a public client can't have CIBA in app-srv; a stored value is
// the legacy default and is not shown. Confidential clients keep it (#2655).
func TestFlattenHidesCibaForPublicClient(t *testing.T) {
	poll := &client.CibaConfig{BackchannelTokenDeliveryMode: "poll"}
	for _, tc := range []struct {
		method   string
		wantNull bool
	}{{"none", true}, {"client_secret_post", false}} {
		cfg, diags := flattenAppConfiguration(client.AppConfigurationModel{
			ClientID: "c1", ClientName: "n", ClientType: "SINGLE_PAGE",
			ClientAuthConfig: &client.AuthConfig{TokenEndpointAuthMethod: tc.method},
			CibaConfig:       poll,
		})
		if diags.HasError() {
			t.Fatalf("%s: flatten: %v", tc.method, diags)
		}
		if cfg.CibaConfig.IsNull() != tc.wantNull {
			t.Fatalf("%s: ciba_config null = %v, want %v", tc.method, cfg.CibaConfig.IsNull(), tc.wantNull)
		}
		if len(cfg.CibaConfig.AttributeTypes(context.Background())) == 0 {
			t.Fatalf("%s: ciba_config must be typed", tc.method)
		}
	}
}
