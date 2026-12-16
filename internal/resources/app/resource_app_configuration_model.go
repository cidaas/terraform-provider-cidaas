// Plan/state model for cidaas_app_configuration (appv3 / Trustdesk).
package app

import (
	"context"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/util"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// appConfigurationConfig is the Terraform state/plan model for cidaas_app_configuration.
type appConfigurationConfig struct {
	ClientID            types.String `tfsdk:"client_id"`
	ClientName          types.String `tfsdk:"client_name"`
	ClientDisplayName   types.String `tfsdk:"client_display_name"`
	ClientType          types.String `tfsdk:"client_type"`
	OAuthStandard       types.String `tfsdk:"oauth_standard"`
	ClientSecret        types.String `tfsdk:"client_secret"`
	ClientSecrets       types.List   `tfsdk:"client_secrets"`
	Enabled             types.Bool   `tfsdk:"enabled"`
	PKCE                types.Object `tfsdk:"pkce"`
	GrantTypes          types.List   `tfsdk:"grant_types"`
	ResponseTypes       types.List   `tfsdk:"response_types"`
	RedirectURIs        types.Object `tfsdk:"redirect_uris"`
	Scopes              types.Object `tfsdk:"scopes"`
	TokenLifetimes      types.Object `tfsdk:"token_lifetimes"`
	AuthenticationSetup types.Object `tfsdk:"authentication_setup"`
	HostedPagesLayoutID types.String `tfsdk:"hosted_pages_layout_id"`
	UserSetupID         types.String `tfsdk:"user_setup_id"`
	OwnershipDetails    types.Object `tfsdk:"ownership_details"`
	ClientAuthConfig    types.Object `tfsdk:"client_auth_config"`
	SigningKeyConfig    types.Object `tfsdk:"signing_key_config"`
	IdentityProviders   types.Object `tfsdk:"identity_providers"`
	// AdditionalAccessTokenPayload is a Set because claim order is irrelevant (matches cidaas_app).
	AdditionalAccessTokenPayload types.Set    `tfsdk:"additional_access_token_payload"`
	ApplicationMetaData          types.Map    `tfsdk:"application_meta_data"`
	Owner                        types.String `tfsdk:"owner"`
	// Settings previously only kept on update (#2610); see resource_app_configuration_fields.go.
	ApplicationType           types.String `tfsdk:"application_type"`
	JweEnabled                types.Bool   `tfsdk:"jwe_enabled"`
	AuthorizationDetailsTypes types.Set    `tfsdk:"authorization_details_types"`
	OIDCClientMetadata        types.Object `tfsdk:"oidc_client_metadata"`
	OptClientSettings         types.Object `tfsdk:"opt_client_settings"`
	PARConfig                 types.Object `tfsdk:"par_config"`
	DPoPConfig                types.Object `tfsdk:"dpop_config"`
	CibaConfig                types.Object `tfsdk:"ciba_config"`
	DeepLinkConfig            types.Object `tfsdk:"deep_link_config"`
	NativeToWebSSOSettings    types.Object `tfsdk:"native_to_web_sso_settings"`

	pkce                *pkceConfig
	redirectURIs        *redirectURIsConfig
	scopes              *scopesConfig
	tokenLifetimes      *tokenLifetimesConfig
	authenticationSetup *authenticationSetupConfig
	ownershipDetails    *ownershipDetailsConfig
	clientAuthConfig    *clientAuthConfigBlock
	identityProviders   *identityProvidersConfig
}

// identityProvidersConfig is the Terraform nested attribute for identity_providers.
type identityProvidersConfig struct {
	Providers types.List   `tfsdk:"providers"`
	Webfinger types.String `tfsdk:"webfinger"`

	providers []identityProviderRef
}

// identityProviderRef links a cidaas_federation_provider to the app.
type identityProviderRef struct {
	ProviderID        types.String `tfsdk:"provider_id"`
	IsProviderVisible types.Bool   `tfsdk:"is_provider_visible"`
}

// pkceConfig is the Terraform nested attribute for app-srv `pkce`.
// Maps 1:1 to client.PKCEConfig (require_pkce + code_challenge_method).
type pkceConfig struct {
	RequirePKCE         types.Bool `tfsdk:"require_pkce"`
	CodeChallengeMethod types.List `tfsdk:"code_challenge_method"`
}

// clientAuthConfigBlock is the Terraform nested block for client_auth_config.
type clientAuthConfigBlock struct {
	TokenEndpointAuthMethod     types.String `tfsdk:"token_endpoint_auth_method"`
	TokenEndpointAuthSigningAlg types.String `tfsdk:"token_endpoint_auth_signing_alg"`
	JwksURI                     types.String `tfsdk:"jwks_uri"`
	Jwks                        types.String `tfsdk:"jwks"`
	MTLS                        types.Object `tfsdk:"mtls"`
}

// redirectURIsConfig is the Terraform nested block for redirect_uris.
type redirectURIsConfig struct {
	RedirectURIs           types.List `tfsdk:"redirect_uris"`
	AllowedLogoutUrls      types.List `tfsdk:"allowed_logout_urls"`
	PostLogoutRedirectURIs types.List `tfsdk:"post_logout_redirect_uris"`
	AllowedWebOrigins      types.List `tfsdk:"allowed_web_origins"`
}

// scopesConfig is the Terraform nested block for scopes.
type scopesConfig struct {
	AllowedScopes types.List `tfsdk:"allowed_scopes"`
	DefaultScopes types.List `tfsdk:"default_scopes"`
}

// tokenLifetimesConfig is the Terraform nested block for token_lifetimes.
type tokenLifetimesConfig struct {
	TokenLifetimeInSeconds        types.Int64 `tfsdk:"token_lifetime_in_seconds"`
	RefreshTokenLifetimeInSeconds types.Int64 `tfsdk:"refresh_token_lifetime_in_seconds"`
	IDTokenLifetimeInSeconds      types.Int64 `tfsdk:"id_token_lifetime_in_seconds"`
	CodeLifetimeInSeconds         types.Int64 `tfsdk:"code_lifetime_in_seconds"`
	DefaultMaxAge                 types.Int64 `tfsdk:"default_max_age"`
}

// authenticationSetupConfig is the Terraform nested block for authentication_setup (extdep IDs + flags).
type authenticationSetupConfig struct {
	VerificationOptionsID        types.String `tfsdk:"verification_options_id"`
	GroupSelectionID             types.String `tfsdk:"group_selection_id"`
	GroupVerificationRequestID   types.String `tfsdk:"group_verification_request_id"`
	TemplateGroupID              types.String `tfsdk:"template_group_id"`
	AllowGuestLogin              types.Bool   `tfsdk:"allow_guest_login"`
	IsRememberMeSelected         types.Bool   `tfsdk:"is_remember_me_selected"`
	AdminClient                  types.Bool   `tfsdk:"admin_client"`
	IsLoginSuccessPageEnabled    types.Bool   `tfsdk:"is_login_success_page_enabled"`
	IsRegisterSuccessPageEnabled types.Bool   `tfsdk:"is_register_success_page_enabled"`
	AutoLoginAfterRegister       types.Bool   `tfsdk:"auto_login_after_register"`
	RegisterWithLoginInformation types.Bool   `tfsdk:"register_with_login_information"`
	EnablePasswordLessAuth       types.Bool   `tfsdk:"enable_password_less_auth"`
	AllowUserLevelMultiProvider  types.Bool   `tfsdk:"allow_user_level_multi_provider"`
	SocialBusinessIDs            types.Bool   `tfsdk:"social_business_ids"`
	LoginSpi                     types.Object `tfsdk:"login_spi"`
	AllowGuestLoginGroups        types.List   `tfsdk:"allow_guest_login_groups"`

	loginSpi *loginSpiConfig
}

type loginSpiConfig struct {
	EnableLoginSpi types.Bool   `tfsdk:"enable_login_spi"`
	OauthClientID  types.String `tfsdk:"oauth_client_id"`
	SpiURL         types.String `tfsdk:"spi_url"`
}

// ownershipDetailsConfig is the Terraform nested block for ownership_details (required on create).
type ownershipDetailsConfig struct {
	CompanyName    types.String `tfsdk:"company_name"`
	CompanyAddress types.String `tfsdk:"company_address"`
	CompanyWebsite types.String `tfsdk:"company_website"`
	Description    types.String `tfsdk:"description"`
	Contacts       types.List   `tfsdk:"contacts"`
}

// extract decodes nested Terraform object attributes into typed helper structs on c.
func (c *appConfigurationConfig) extract(ctx context.Context) diag.Diagnostics {
	var diags diag.Diagnostics
	if !c.PKCE.IsNull() && !c.PKCE.IsUnknown() {
		c.pkce = &pkceConfig{}
		diags.Append(c.PKCE.As(ctx, c.pkce, basetypes.ObjectAsOptions{})...)
	}
	if !c.RedirectURIs.IsNull() && !c.RedirectURIs.IsUnknown() {
		c.redirectURIs = &redirectURIsConfig{}
		diags.Append(c.RedirectURIs.As(ctx, c.redirectURIs, basetypes.ObjectAsOptions{})...)
	}
	if !c.Scopes.IsNull() && !c.Scopes.IsUnknown() {
		c.scopes = &scopesConfig{}
		diags.Append(c.Scopes.As(ctx, c.scopes, basetypes.ObjectAsOptions{})...)
	}
	if !c.TokenLifetimes.IsNull() && !c.TokenLifetimes.IsUnknown() {
		c.tokenLifetimes = &tokenLifetimesConfig{}
		diags.Append(c.TokenLifetimes.As(ctx, c.tokenLifetimes, basetypes.ObjectAsOptions{})...)
	}
	if !c.AuthenticationSetup.IsNull() && !c.AuthenticationSetup.IsUnknown() {
		c.authenticationSetup = &authenticationSetupConfig{}
		diags.Append(c.AuthenticationSetup.As(ctx, c.authenticationSetup, basetypes.ObjectAsOptions{})...)
		if c.authenticationSetup != nil && !c.authenticationSetup.LoginSpi.IsNull() && !c.authenticationSetup.LoginSpi.IsUnknown() {
			c.authenticationSetup.loginSpi = &loginSpiConfig{}
			diags.Append(c.authenticationSetup.LoginSpi.As(ctx, c.authenticationSetup.loginSpi, basetypes.ObjectAsOptions{})...)
		}
	}
	if !c.OwnershipDetails.IsNull() && !c.OwnershipDetails.IsUnknown() {
		c.ownershipDetails = &ownershipDetailsConfig{}
		diags.Append(c.OwnershipDetails.As(ctx, c.ownershipDetails, basetypes.ObjectAsOptions{})...)
	}
	if !c.ClientAuthConfig.IsNull() && !c.ClientAuthConfig.IsUnknown() {
		c.clientAuthConfig = &clientAuthConfigBlock{}
		diags.Append(c.ClientAuthConfig.As(ctx, c.clientAuthConfig, basetypes.ObjectAsOptions{})...)
	}
	if !c.IdentityProviders.IsNull() && !c.IdentityProviders.IsUnknown() {
		c.identityProviders = &identityProvidersConfig{}
		diags.Append(c.IdentityProviders.As(ctx, c.identityProviders, basetypes.ObjectAsOptions{})...)
		if !c.identityProviders.Providers.IsNull() && !c.identityProviders.Providers.IsUnknown() {
			diags.Append(c.identityProviders.Providers.ElementsAs(ctx, &c.identityProviders.providers, false)...)
		}
	}
	return diags
}

// toModel builds the app-srv appv3 JSON payload from Terraform plan/state.
func (c *appConfigurationConfig) toModel(ctx context.Context) (client.AppConfigurationModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	model := client.AppConfigurationModel{
		ClientID:   c.ClientID.ValueString(),
		ClientName: c.ClientName.ValueString(),
		ClientType: c.ClientType.ValueString(),
		// Optional+Computed with UseStateForUnknown: when unconfigured, the plan carries the prior
		// state, so a value set in the Admin UI is resent instead of being reset by the full-replace PUT.
		ClientDisplayName: c.ClientDisplayName.ValueString(),
		OAuthStandard:     c.OAuthStandard.ValueString(),
		// ponytail: always owner=client — app-srv checkAppAccess and Trust Desk search require it; omitting yields 403 APP10023 and hides the app from UI.
		Owner:               client.OwnerClient,
		Enabled:             boolPtr(c.Enabled),
		HostedPagesLayoutID: c.HostedPagesLayoutID.ValueString(),
		UserSetupID:         c.UserSetupID.ValueString(),
	}

	// Send nested pkce only — app-srv stores require_pkce / code_challenge_method there.
	if c.pkce != nil {
		model.PKCE = &client.PKCEConfig{
			RequirePKCE:         boolPtr(c.pkce.RequirePKCE),
			CodeChallengeMethod: util.ListToStrings(c.pkce.CodeChallengeMethod),
		}
	}
	model.GrantTypes = util.ListToStrings(c.GrantTypes)
	model.ResponseTypes = util.ListToStrings(c.ResponseTypes)
	// PUT is a full replace: an omitted value is reset by app-srv. When unconfigured, the plan
	// carries the prior state (UseStateForUnknown), so a value set outside Terraform is resent.
	model.AdditionalAccessTokenPayload = util.SetToStrings(c.AdditionalAccessTokenPayload)
	// Same keep-when-omitted handling (Optional+Computed with UseStateForUnknown).
	model.ClientDisplayName = c.ClientDisplayName.ValueString()
	if !c.ApplicationMetaData.IsNull() && !c.ApplicationMetaData.IsUnknown() {
		meta := map[string]string{}
		diags.Append(c.ApplicationMetaData.ElementsAs(ctx, &meta, false)...)
		if len(meta) > 0 {
			model.ApplicationMetadata = make(map[string]any, len(meta))
			for k, v := range meta {
				model.ApplicationMetadata[k] = v
			}
		}
	}

	if c.redirectURIs != nil {
		model.RedirectURIs = redirectURIsToClient(c.redirectURIs)
	}
	if c.scopes != nil {
		model.Scopes = scopesToClient(c.scopes)
	}
	if c.tokenLifetimes != nil {
		model.TokenLifetimes = tokenLifetimesToClient(c.tokenLifetimes)
	}
	if c.authenticationSetup != nil {
		model.AuthenticationSetup = authenticationSetupToClient(c.authenticationSetup)
	}
	if c.ownershipDetails != nil {
		model.OwnershipDetails = &client.OwnershipDetailsConfig{
			CompanyName:    c.ownershipDetails.CompanyName.ValueString(),
			CompanyAddress: c.ownershipDetails.CompanyAddress.ValueString(),
			CompanyWebsite: c.ownershipDetails.CompanyWebsite.ValueString(),
			Description:    c.ownershipDetails.Description.ValueString(),
			Contacts:       util.ListToStrings(c.ownershipDetails.Contacts),
		}
	}
	if c.clientAuthConfig != nil {
		auth := &client.AuthConfig{}
		ok, d := specObjectToClient(c.ClientAuthConfig, clientAuthConfigSpec(), auth)
		diags.Append(d...)
		if ok && (auth.TokenEndpointAuthMethod != "" || auth.TokenEndpointAuthSigningAlg != "" || auth.JwksURI != "" ||
			len(auth.Jwks) > 0 || auth.MTLS != nil) {
			model.ClientAuthConfig = auth
		}
	}
	diags.Append(c.extraSettingsToModel(&model)...)
	model.KeepStored = c.keepStoredPaths()
	if c.identityProviders != nil {
		model.IdentityProviders = identityProvidersToClient(c.identityProviders)
	}
	return model, diags
}

// identityProvidersToClient maps the identity_providers nested attribute to the API struct.
func identityProvidersToClient(cfg *identityProvidersConfig) *client.IdentityProvidersConfig {
	out := &client.IdentityProvidersConfig{
		Webfinger: cfg.Webfinger.ValueString(),
	}
	for _, p := range cfg.providers {
		out.Providers = append(out.Providers, client.IdentityProviderRef{
			ProviderID:        p.ProviderID.ValueString(),
			IsProviderVisible: boolPtr(p.IsProviderVisible),
		})
	}
	return out
}

// redirectURIsToClient maps the redirect_uris nested block to the API struct.
func redirectURIsToClient(cfg *redirectURIsConfig) *client.RedirectURIsConfig {
	return &client.RedirectURIsConfig{
		RedirectURIs:           util.ListToStrings(cfg.RedirectURIs),
		AllowedLogoutUrls:      util.ListToStrings(cfg.AllowedLogoutUrls),
		PostLogoutRedirectURIs: util.ListToStrings(cfg.PostLogoutRedirectURIs),
		AllowedWebOrigins:      util.ListToStrings(cfg.AllowedWebOrigins),
	}
}

// scopesToClient maps the scopes nested block to the API struct.
func scopesToClient(cfg *scopesConfig) *client.ScopesConfig {
	return &client.ScopesConfig{
		AllowedScopes: util.ListToStrings(cfg.AllowedScopes),
		DefaultScopes: util.ListToStrings(cfg.DefaultScopes),
	}
}

// tokenLifetimesToClient maps the token_lifetimes nested block to the API struct.
func tokenLifetimesToClient(cfg *tokenLifetimesConfig) *client.TokenLifetimesConfig {
	return &client.TokenLifetimesConfig{
		TokenLifetimeInSeconds:        int64Ptr(cfg.TokenLifetimeInSeconds),
		RefreshTokenLifetimeInSeconds: int64Ptr(cfg.RefreshTokenLifetimeInSeconds),
		IDTokenLifetimeInSeconds:      int64Ptr(cfg.IDTokenLifetimeInSeconds),
		CodeLifetimeInSeconds:         int64Ptr(cfg.CodeLifetimeInSeconds),
		DefaultMaxAge:                 int64Ptr(cfg.DefaultMaxAge),
	}
}

// authenticationSetupToClient maps the authentication_setup nested block to the API struct.
func authenticationSetupToClient(cfg *authenticationSetupConfig) *client.AuthenticationSetupConfig {
	out := &client.AuthenticationSetupConfig{
		VerificationOptionsID:        cfg.VerificationOptionsID.ValueString(),
		GroupSelectionID:             cfg.GroupSelectionID.ValueString(),
		GroupVerificationRequestID:   cfg.GroupVerificationRequestID.ValueString(),
		TemplateGroupID:              cfg.TemplateGroupID.ValueString(),
		AllowGuestLogin:              boolPtr(cfg.AllowGuestLogin),
		IsRememberMeSelected:         boolPtr(cfg.IsRememberMeSelected),
		AdminClient:                  boolPtr(cfg.AdminClient),
		IsLoginSuccessPageEnabled:    boolPtr(cfg.IsLoginSuccessPageEnabled),
		IsRegisterSuccessPageEnabled: boolPtr(cfg.IsRegisterSuccessPageEnabled),
		AutoLoginAfterRegister:       boolPtr(cfg.AutoLoginAfterRegister),
		RegisterWithLoginInformation: boolPtr(cfg.RegisterWithLoginInformation),
		EnablePasswordLessAuth:       boolPtr(cfg.EnablePasswordLessAuth),
		AllowUserLevelMultiProvider:  boolPtr(cfg.AllowUserLevelMultiProvider),
		SocialBusinessIDs:            boolPtr(cfg.SocialBusinessIDs),
	}
	out.AllowGuestLoginGroups = guestLoginGroupsToClient(cfg.AllowGuestLoginGroups)
	if cfg.loginSpi != nil {
		out.LoginSpi = &client.LoginSPIConfig{
			EnableLoginSpi: boolPtr(cfg.loginSpi.EnableLoginSpi),
			OauthClientID:  cfg.loginSpi.OauthClientID.ValueString(),
			SpiURL:         cfg.loginSpi.SpiURL.ValueString(),
		}
	}
	return out
}

// flattenAppConfiguration maps an app-srv appv3 response into Terraform state.
func flattenAppConfiguration(model client.AppConfigurationModel) (appConfigurationConfig, diag.Diagnostics) {
	var diags diag.Diagnostics

	cfg := appConfigurationConfig{
		ClientID:      types.StringValue(model.ClientID),
		ClientName:    types.StringValue(model.ClientName),
		ClientType:    types.StringValue(model.ClientType),
		Owner:         stringOrNull(model.Owner),
		Enabled:       boolValueOrNull(model.Enabled),
		GrantTypes:    stringList(model.GrantTypes),
		ResponseTypes: stringList(model.ResponseTypes),
		// Always known (empty when unset) so an explicit "" in config stays consistent after apply.
		HostedPagesLayoutID: types.StringValue(model.HostedPagesLayoutID),
		UserSetupID:         types.StringValue(model.UserSetupID),
		ClientSecret:        stringOrNull(model.CurrentSecret()),
		// Always known (empty when unset) so an explicit `[]` in config stays consistent after apply.
		AdditionalAccessTokenPayload: util.SetValueOrEmpty(model.AdditionalAccessTokenPayload),
		// Always known so an explicit "" / {} in config stays consistent after apply.
		ClientDisplayName:   types.StringValue(model.ClientDisplayName),
		ApplicationMetaData: stringEntriesMap(model.ApplicationMetadata),
		OAuthStandard:       stringOrNull(model.OAuthStandard),
	}
	secrets, d := clientSecretsList(model.ClientSecrets)
	diags.Append(d...)
	cfg.ClientSecrets = secrets
	// Build pkce state from the API response (no plan-keep workaround).
	if model.PKCE != nil {
		obj, d := types.ObjectValue(pkceAttrTypes(), map[string]attr.Value{
			"require_pkce":          boolValueOrNull(model.PKCE.RequirePKCE),
			"code_challenge_method": stringListOrNull(model.PKCE.CodeChallengeMethod),
		})
		diags.Append(d...)
		cfg.PKCE = obj
	} else {
		cfg.PKCE = types.ObjectNull(pkceAttrTypes())
	}
	if model.RedirectURIs != nil {
		obj, d := types.ObjectValue(redirectURIsAttrTypes(), map[string]attr.Value{
			"redirect_uris":             stringList(model.RedirectURIs.RedirectURIs),
			"allowed_logout_urls":       stringList(model.RedirectURIs.AllowedLogoutUrls),
			"post_logout_redirect_uris": stringList(model.RedirectURIs.PostLogoutRedirectURIs),
			"allowed_web_origins":       stringList(model.RedirectURIs.AllowedWebOrigins),
		})
		diags.Append(d...)
		cfg.RedirectURIs = obj
	} else {
		cfg.RedirectURIs = types.ObjectNull(redirectURIsAttrTypes())
	}
	if model.Scopes != nil {
		obj, d := types.ObjectValue(scopesAttrTypes(), map[string]attr.Value{
			"allowed_scopes": stringList(model.Scopes.AllowedScopes),
			"default_scopes": stringList(model.Scopes.DefaultScopes),
		})
		diags.Append(d...)
		cfg.Scopes = obj
	} else {
		cfg.Scopes = types.ObjectNull(scopesAttrTypes())
	}
	if model.TokenLifetimes != nil {
		tl := model.TokenLifetimes
		obj, d := types.ObjectValue(tokenLifetimesAttrTypes(), map[string]attr.Value{
			"token_lifetime_in_seconds":         int64ValueOrNull(tl.TokenLifetimeInSeconds),
			"refresh_token_lifetime_in_seconds": int64ValueOrNull(tl.RefreshTokenLifetimeInSeconds),
			"id_token_lifetime_in_seconds":      int64ValueOrNull(tl.IDTokenLifetimeInSeconds),
			"code_lifetime_in_seconds":          int64ValueOrNull(tl.CodeLifetimeInSeconds),
			"default_max_age":                   int64ValueOrNull(tl.DefaultMaxAge),
		})
		diags.Append(d...)
		cfg.TokenLifetimes = obj
	} else {
		cfg.TokenLifetimes = types.ObjectNull(tokenLifetimesAttrTypes())
	}
	// Only fields Terraform doesn't manage (e.g. allow_guest_login_groups) ⇒ null, so they don't create drift.
	if a := model.AuthenticationSetup; a != nil && !authenticationSetupEmpty(a) {
		vals := map[string]attr.Value{
			"verification_options_id":          stringOrNull(a.VerificationOptionsID),
			"group_selection_id":               stringOrNull(a.GroupSelectionID),
			"group_verification_request_id":    stringOrNull(a.GroupVerificationRequestID),
			"template_group_id":                stringOrNull(a.TemplateGroupID),
			"allow_guest_login":                boolValueOrNull(a.AllowGuestLogin),
			"is_remember_me_selected":          boolValueOrNull(a.IsRememberMeSelected),
			"admin_client":                     boolValueOrNull(a.AdminClient),
			"is_login_success_page_enabled":    boolValueOrNull(a.IsLoginSuccessPageEnabled),
			"is_register_success_page_enabled": boolValueOrNull(a.IsRegisterSuccessPageEnabled),
			"auto_login_after_register":        boolValueOrNull(a.AutoLoginAfterRegister),
			"register_with_login_information":  boolValueOrNull(a.RegisterWithLoginInformation),
			"enable_password_less_auth":        boolValueOrNull(a.EnablePasswordLessAuth),
			"allow_user_level_multi_provider":  boolValueOrNull(a.AllowUserLevelMultiProvider),
			"social_business_ids":              boolValueOrNull(a.SocialBusinessIDs),
			"login_spi":                        types.ObjectNull(loginSpiAttrTypes()),
		}
		groups, d := guestLoginGroupsValue(a.AllowGuestLoginGroups)
		diags.Append(d...)
		vals["allow_guest_login_groups"] = groups
		if a.LoginSpi != nil {
			spi, d := types.ObjectValue(loginSpiAttrTypes(), map[string]attr.Value{
				"enable_login_spi": boolValueOrNull(a.LoginSpi.EnableLoginSpi),
				"oauth_client_id":  stringOrNull(a.LoginSpi.OauthClientID),
				"spi_url":          stringOrNull(a.LoginSpi.SpiURL),
			})
			diags.Append(d...)
			vals["login_spi"] = spi
		}
		obj, d := types.ObjectValue(authenticationSetupAttrTypes(), vals)
		diags.Append(d...)
		cfg.AuthenticationSetup = obj
	} else {
		cfg.AuthenticationSetup = types.ObjectNull(authenticationSetupAttrTypes())
	}
	if model.OwnershipDetails != nil {
		o := model.OwnershipDetails
		obj, d := types.ObjectValue(ownershipDetailsAttrTypes(), map[string]attr.Value{
			"company_name":    types.StringValue(o.CompanyName),
			"company_address": types.StringValue(o.CompanyAddress),
			"company_website": types.StringValue(o.CompanyWebsite),
			"description":     stringOrNull(o.Description),
			"contacts":        stringListOrNull(o.Contacts),
		})
		diags.Append(d...)
		cfg.OwnershipDetails = obj
	} else {
		// Typed null: an untyped empty object fails when the state is set (apps without
		// owner_ship_details, e.g. created outside Terraform, couldn't be read or imported).
		cfg.OwnershipDetails = types.ObjectNull(ownershipDetailsAttrTypes())
	}
	obj, d := specObjectFromClient(model.ClientAuthConfig, clientAuthConfigSpec())
	diags.Append(d...)
	if obj.IsNull() || specEmpty(obj.Attributes(), clientAuthConfigSpec()) {
		// Only fields Terraform doesn't manage ⇒ null, so they don't create drift.
		obj = types.ObjectNull(clientAuthConfigAttrTypes())
	}
	cfg.ClientAuthConfig = obj
	diags.Append(cfg.flattenExtraSettings(model)...)
	if model.SigningKeyConfig != nil {
		obj, d := types.ObjectValue(signingKeyConfigAttrTypes(), map[string]attr.Value{
			"active_kid": stringOrNull(model.SigningKeyConfig.ActiveKID),
			"next_kid":   stringOrNull(model.SigningKeyConfig.NextKID),
		})
		diags.Append(d...)
		cfg.SigningKeyConfig = obj
	} else {
		cfg.SigningKeyConfig = types.ObjectNull(signingKeyConfigAttrTypes())
	}
	// NetID-only identity_providers (no providers, no webfinger) stays null so unmanaged apps don't drift.
	if ip := model.IdentityProviders; ip != nil && (len(ip.Providers) > 0 || ip.Webfinger != "") {
		providerType := types.ObjectType{AttrTypes: identityProviderAttrTypes()}
		elems := make([]attr.Value, 0, len(ip.Providers))
		for _, p := range ip.Providers {
			// app-srv treats an omitted isProviderVisible as visible.
			visible := true
			if p.IsProviderVisible != nil {
				visible = *p.IsProviderVisible
			}
			obj, d := types.ObjectValue(identityProviderAttrTypes(), map[string]attr.Value{
				"provider_id":         types.StringValue(p.ProviderID),
				"is_provider_visible": types.BoolValue(visible),
			})
			diags.Append(d...)
			elems = append(elems, obj)
		}
		providers, d := types.ListValue(providerType, elems)
		diags.Append(d...)
		obj, d := types.ObjectValue(identityProvidersAttrTypes(), map[string]attr.Value{
			"providers": providers,
			// Always known so an explicit "" in config stays consistent after apply.
			"webfinger": types.StringValue(ip.Webfinger),
		})
		diags.Append(d...)
		cfg.IdentityProviders = obj
	} else {
		cfg.IdentityProviders = types.ObjectNull(identityProvidersAttrTypes())
	}
	return cfg, diags
}

// clientSecretsList maps app-srv client_secrets to the computed client_secrets list (always known).
func clientSecretsList(secrets []client.SecretData) (types.List, diag.Diagnostics) {
	var diags diag.Diagnostics
	elemType := types.ObjectType{AttrTypes: clientSecretAttrTypes()}
	elems := make([]attr.Value, 0, len(secrets))
	for _, s := range secrets {
		obj, d := types.ObjectValue(clientSecretAttrTypes(), map[string]attr.Value{
			"secret_id":                stringOrNull(s.SecretID),
			"client_secret":            stringOrNull(s.ClientSecret),
			"client_secret_issued_at":  stringOrNull(string(s.ClientSecretIssuedAt)),
			"client_secret_expires_at": stringOrNull(string(s.ClientSecretExpiresAt)),
		})
		diags.Append(d...)
		elems = append(elems, obj)
	}
	list, d := types.ListValue(elemType, elems)
	diags.Append(d...)
	return list, diags
}

// authenticationSetupEmpty reports whether none of the Terraform-managed authentication_setup fields are set.
func authenticationSetupEmpty(a *client.AuthenticationSetupConfig) bool {
	return a.VerificationOptionsID == "" && a.GroupSelectionID == "" && a.GroupVerificationRequestID == "" &&
		a.TemplateGroupID == "" && a.AllowGuestLogin == nil && a.IsRememberMeSelected == nil && a.AdminClient == nil &&
		a.IsLoginSuccessPageEnabled == nil && a.IsRegisterSuccessPageEnabled == nil && a.AutoLoginAfterRegister == nil &&
		a.RegisterWithLoginInformation == nil && a.EnablePasswordLessAuth == nil && a.AllowUserLevelMultiProvider == nil &&
		a.SocialBusinessIDs == nil && a.LoginSpi == nil && len(a.AllowGuestLoginGroups) == 0
}
