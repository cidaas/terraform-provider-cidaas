package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// AppConfigurationService calls app-srv app configuration APIs (/app-srv/apps).
type AppConfigurationService struct {
	cfg Config
}

// NewAppConfigurationService returns an AppConfigurationService bound to cfg.
func NewAppConfigurationService(cfg Config) *AppConfigurationService {
	return &AppConfigurationService{cfg: cfg}
}

// OwnerClient is the appv3 owner value for customer (Trustdesk) applications.
const OwnerClient = "client"

// AppConfigurationModel matches appv3.App JSON (MVP subset for Terraform).
type AppConfigurationModel struct {
	ID                string `json:"_id,omitempty"`
	ClientID          string `json:"client_id,omitempty"`
	ClientName        string `json:"client_name"`
	ClientDisplayName string `json:"client_display_name,omitempty"`
	ClientType        string `json:"client_type"`
	// OAuthStandard is "OAuth2.0" or "OAuth2.1"; app-srv defaults interactive apps to OAuth2.1 when empty.
	OAuthStandard       string                     `json:"oauth_standard,omitempty"`
	Owner               string                     `json:"owner,omitempty"`
	Enabled             *bool                      `json:"enabled,omitempty"`
	PKCE                *PKCEConfig                `json:"pkce,omitempty"`
	GrantTypes          []string                   `json:"grant_types,omitempty"`
	ResponseTypes       []string                   `json:"response_types,omitempty"`
	RedirectURIs        *RedirectURIsConfig        `json:"redirect_uris,omitempty"`
	Scopes              *ScopesConfig              `json:"scopes,omitempty"`
	TokenLifetimes      *TokenLifetimesConfig      `json:"token_lifetimes,omitempty"`
	AuthenticationSetup *AuthenticationSetupConfig `json:"authentication_setup,omitempty"`
	HostedPagesLayoutID string                     `json:"hosted_pages_layout_id,omitempty"`
	UserSetupID         string                     `json:"user_setup_id,omitempty"`
	OwnershipDetails    *OwnershipDetailsConfig    `json:"owner_ship_details,omitempty"`
	ClientAuthConfig    *AuthConfig                `json:"client_auth_config,omitempty"`
	SigningKeyConfig    *SigningKeyConfig          `json:"signing_key_config,omitempty"`
	IdentityProviders   *IdentityProvidersConfig   `json:"identity_providers,omitempty"`
	// AdditionalAccessTokenPayload lists extra user attributes added as access token claims.
	AdditionalAccessTokenPayload []string `json:"additional_access_token_payload,omitempty"`
	// ClientSecrets is write-once: app-srv v2.14.0+ keeps secrets supplied on create (auth#3809),
	// otherwise it generates one for secret-based methods. It is never sent on update (PUT ignores
	// it); rotate via /apps/{id}/secrets.
	ClientSecrets []SecretData `json:"client_secrets,omitempty"`
}

// SecretData is one appv3 client secret (current + retiring during rotation, max 2).
type SecretData struct {
	SecretID              string        `json:"secret_id,omitempty"`
	ClientSecret          string        `json:"client_secret"`
	ClientSecretIssuedAt  FlexTimestamp `json:"client_secret_issued_at,omitempty"`
	ClientSecretExpiresAt FlexTimestamp `json:"client_secret_expires_at,omitempty"`
}

// FlexTimestamp decodes an RFC 3339 string (appv3) or a legacy unix-millis number into a string.
type FlexTimestamp string

// UnmarshalJSON accepts a string, a number or null.
func (t *FlexTimestamp) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*t = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*t = FlexTimestamp(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("invalid timestamp %s", raw)
	}
	*t = FlexTimestamp(n.String())
	return nil
}

// CurrentSecret returns the active client secret (the last entry), or "" when none.
func (m AppConfigurationModel) CurrentSecret() string {
	if len(m.ClientSecrets) == 0 {
		return ""
	}
	return m.ClientSecrets[len(m.ClientSecrets)-1].ClientSecret
}

// appConfigurationManagedKeys are top-level appv3 keys Terraform is authoritative for: they are
// never copied from the current app on update, so removing them from HCL clears them.
var appConfigurationManagedKeys = map[string]bool{
	"client_id": true, "client_name": true, "client_display_name": true, "client_type": true,
	"oauth_standard": true, "owner": true, "enabled": true, "pkce": true, "grant_types": true,
	"response_types": true, "redirect_uris": true, "scopes": true, "token_lifetimes": true,
	"authentication_setup": true, "hosted_pages_layout_id": true, "user_setup_id": true,
	"owner_ship_details": true, "client_auth_config": true, "identity_providers": true,
	"additional_access_token_payload": true,
	// Read-only on app-srv; never echo secrets back.
	"client_secrets": true,
}

// appConfigurationManagedSubKeys lists, per nested object, the sub-keys Terraform manages.
// Other sub-keys (e.g. client_auth_config.jwks_uri, identity_providers.net_id) are preserved.
var appConfigurationManagedSubKeys = map[string]map[string]bool{
	"client_auth_config": {"token_endpoint_auth_method": true},
	// contacts and groupIds (developer-group restriction) are not modelled and are preserved.
	"owner_ship_details": {"company_name": true, "company_address": true, "company_website": true, "description": true},
	"identity_providers": {"providers": true, "webfinger": true},
	// authentication_setup is Optional + Computed with UseStateForUnknown: the plan always carries
	// the prior state, so body has this key whenever current does, and removing it from HCL keeps
	// the server value. Sub-keys listed here are owned by Terraform; all others are preserved.
	"authentication_setup": {
		"verification_options_id": true, "group_selection_id": true, "group_verification_request_id": true,
		"template_group_id": true, "allow_guest_login": true, "is_remember_me_selected": true,
		"admin_client": true, "is_login_success_page_enabled": true, "is_register_success_page_enabled": true,
		"auto_login_after_register": true, "register_with_login_information": true,
		"enable_password_less_auth": true, "allow_user_level_multi_provider": true,
		"social_business_ids": true, "login_spi": true,
	},
}

// mergeUnmanagedAppFields copies into body every field of current that Terraform does not manage.
// app-srv PUT is a full replace (apikit.ApplyReplace zeroes writable fields absent from the body),
// so without this a terraform apply resets values set in the Admin UI, e.g. oauth_standard → OAuth2.1.
func mergeUnmanagedAppFields(body, current map[string]any) {
	for key, val := range current {
		if appConfigurationManagedKeys[key] {
			continue
		}
		if _, set := body[key]; !set {
			body[key] = val
		}
	}
	for key, managed := range appConfigurationManagedSubKeys {
		cur, ok := current[key].(map[string]any)
		if !ok {
			continue
		}
		dst, _ := body[key].(map[string]any)
		for sub, val := range cur {
			if managed[sub] {
				continue
			}
			if dst == nil {
				dst = map[string]any{}
			}
			if _, set := dst[sub]; !set {
				dst[sub] = val
			}
		}
		if dst != nil {
			body[key] = dst
		}
	}
}

// PKCEConfig is the app-srv nested `pkce` object.
// code_challenge_method is canonical (e.g. ["S256"] or ["S256","PLAIN"]); there is no
// disable_insecure_pkce_method field on this API shape.
type PKCEConfig struct {
	RequirePKCE         *bool    `json:"require_pkce,omitempty"`
	CodeChallengeMethod []string `json:"code_challenge_method,omitempty"`
}

// RedirectURIsConfig maps redirect_uris nested object.
type RedirectURIsConfig struct {
	RedirectURIs           []string `json:"redirect_uris,omitempty"`
	AllowedLogoutUrls      []string `json:"allowed_logout_urls,omitempty"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris,omitempty"`
	AllowedWebOrigins      []string `json:"allowed_web_origins,omitempty"`
}

// ScopesConfig maps scopes nested object.
type ScopesConfig struct {
	AllowedScopes []string `json:"allowed_scopes,omitempty"`
	DefaultScopes []string `json:"default_scopes,omitempty"`
}

// TokenLifetimesConfig maps token_lifetimes nested object.
type TokenLifetimesConfig struct {
	TokenLifetimeInSeconds        *int64 `json:"token_lifetime_in_seconds,omitempty"`
	RefreshTokenLifetimeInSeconds *int64 `json:"refresh_token_lifetime_in_seconds,omitempty"`
	IDTokenLifetimeInSeconds      *int64 `json:"id_token_lifetime_in_seconds,omitempty"`
	CodeLifetimeInSeconds         *int64 `json:"code_lifetime_in_seconds,omitempty"`
	DefaultMaxAge                 *int64 `json:"default_max_age,omitempty"`
}

// AuthenticationSetupConfig maps authentication_setup nested object (extdep IDs + flags + defaults-overridable bools).
type AuthenticationSetupConfig struct {
	VerificationOptionsID        string          `json:"verification_options_id,omitempty"`
	GroupSelectionID             string          `json:"group_selection_id,omitempty"`
	GroupVerificationRequestID   string          `json:"group_verification_request_id,omitempty"`
	TemplateGroupID              string          `json:"template_group_id,omitempty"`
	AllowGuestLogin              *bool           `json:"allow_guest_login,omitempty"`
	IsRememberMeSelected         *bool           `json:"is_remember_me_selected,omitempty"`
	AdminClient                  *bool           `json:"admin_client,omitempty"`
	IsLoginSuccessPageEnabled    *bool           `json:"is_login_success_page_enabled,omitempty"`
	IsRegisterSuccessPageEnabled *bool           `json:"is_register_success_page_enabled,omitempty"`
	AutoLoginAfterRegister       *bool           `json:"auto_login_after_register,omitempty"`
	RegisterWithLoginInformation *bool           `json:"register_with_login_information,omitempty"`
	EnablePasswordLessAuth       *bool           `json:"enable_password_less_auth,omitempty"`
	AllowUserLevelMultiProvider  *bool           `json:"allow_user_level_multi_provider,omitempty"`
	SocialBusinessIDs            *bool           `json:"social_business_ids,omitempty"`
	LoginSpi                     *LoginSPIConfig `json:"login_spi,omitempty"`
}

// LoginSPIConfig maps authentication_setup.login_spi.
type LoginSPIConfig struct {
	EnableLoginSpi *bool  `json:"enable_login_spi,omitempty"`
	OauthClientID  string `json:"oauth_client_id,omitempty"`
	SpiURL         string `json:"spi_url,omitempty"`
}

// OwnershipDetailsConfig maps owner_ship_details (required on create).
type OwnershipDetailsConfig struct {
	CompanyName    string `json:"company_name"`
	CompanyAddress string `json:"company_address"`
	CompanyWebsite string `json:"company_website"`
	// Description maps the legacy cidaas_app `description` (app-srv maps it to owner_ship_details.description).
	Description string   `json:"description,omitempty"`
	GroupIDs    []string `json:"groupIds,omitempty"`
}

// AuthConfig maps client_auth_config (OAuth client authentication).
type AuthConfig struct {
	TokenEndpointAuthMethod string `json:"token_endpoint_auth_method,omitempty"`
}

// IdentityProvidersConfig maps identity_providers (appv3 identity.IdentityProvidersConfig).
// net_id is not exposed; NetID is tenant-only on Trustdesk.
type IdentityProvidersConfig struct {
	Providers []IdentityProviderRef `json:"providers,omitempty"`
	Webfinger string                `json:"webfinger,omitempty"`
}

// IdentityProviderRef links a federation provider to the app by provider_id.
type IdentityProviderRef struct {
	ProviderID        string `json:"provider_id"`
	IsProviderVisible *bool  `json:"isProviderVisible,omitempty"`
}

// SigningKeyConfig is server-assigned signing key metadata.
type SigningKeyConfig struct {
	ActiveKID string `json:"active_kid,omitempty"`
	NextKID   string `json:"next_kid,omitempty"`
}

// AppConfigurationResponse is the standard {success,status,data} envelope.
type AppConfigurationResponse struct {
	Success bool                  `json:"success"`
	Status  int                   `json:"status"`
	Data    AppConfigurationModel `json:"data"`
}

// Create POSTs /app-srv/apps/. app-srv v2.11.0+ generates a client secret for secret-based auth
// methods; older versions reject them with "requires at least one client secret", and then the app
// is created as a public client and switched over (see createWithGeneratedSecret).
//
// When model.ClientSecrets is set (own secret), app-srv v2.14.0+ stores it (client_secrets is
// write-once, auth#3809). Older versions ignore it; that is detected and the app deleted again
// (see createWithSuppliedSecret).
func (s *AppConfigurationService) Create(ctx context.Context, model AppConfigurationModel) (*AppConfigurationResponse, error) {
	if len(model.ClientSecrets) > 0 {
		return s.createWithSuppliedSecret(ctx, model)
	}
	out, err := s.create(ctx, model)
	if err != nil && IsMissingClientSecretError(err) && RequiresClientSecret(tokenEndpointAuthMethod(model)) {
		return s.createWithGeneratedSecret(ctx, model, err)
	}
	return out, err
}

func (s *AppConfigurationService) create(ctx context.Context, model AppConfigurationModel) (*AppConfigurationResponse, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps")
	if err != nil {
		return nil, err
	}
	endpoint += "/"
	var out AppConfigurationResponse
	if err := requestJSON(ctx, s.cfg, http.MethodPost, endpoint, model, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// Get GETs /app-srv/apps/{clientID}.
func (s *AppConfigurationService) Get(ctx context.Context, clientID string) (*AppConfigurationResponse, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps", clientID)
	if err != nil {
		return nil, err
	}
	var out AppConfigurationResponse
	if err := requestJSON(ctx, s.cfg, http.MethodGet, endpoint, nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// Update PUTs /app-srv/apps/{clientID}. The PUT is a full replace on app-srv, so the current app is
// read first and fields Terraform does not manage are sent back unchanged (see mergeUnmanagedAppFields).
//
// app-srv doesn't generate a client secret on PUT, so switching an app without secrets to a
// secret-based auth method fails with "requires at least one client secret". Only in that case a
// secret is generated via POST /secrets and the PUT is retried once; if the retry fails, that secret
// is deleted again. Updates that succeed today are unchanged.
func (s *AppConfigurationService) Update(ctx context.Context, clientID string, model AppConfigurationModel) (*AppConfigurationResponse, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps", clientID)
	if err != nil {
		return nil, err
	}
	var current struct {
		Data map[string]any `json:"data"`
	}
	if err := requestJSON(ctx, s.cfg, http.MethodGet, endpoint, nil, &current, http.StatusOK); err != nil {
		return nil, fmt.Errorf("read app configuration before update: %w", err)
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return nil, fmt.Errorf("marshal app configuration: %w", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("unmarshal app configuration: %w", err)
	}
	// Terraform never writes secrets; app-srv ignores them anyway (read-only).
	delete(body, "client_secrets")
	mergeUnmanagedAppFields(body, current.Data)

	out, err := s.put(ctx, endpoint, body)
	if err == nil || !IsMissingClientSecretError(err) || hasClientSecrets(current.Data) ||
		!RequiresClientSecret(tokenEndpointAuthMethod(model)) {
		return out, err
	}
	// The app has no secret and the new auth method needs one: let app-srv generate it, then retry.
	generated, secretErr := s.CreateSecret(ctx, clientID)
	if secretErr != nil {
		return nil, errors.Join(err, secretErr)
	}
	out, err = s.put(ctx, endpoint, body)
	if err != nil {
		if generated.SecretID == "" {
			return nil, errors.Join(err, fmt.Errorf("a client secret was generated for this update but app-srv returned no secret_id, remove it in the Admin UI"))
		}
		if delErr := s.DeleteSecret(ctx, clientID, generated.SecretID); delErr != nil {
			return nil, errors.Join(err, fmt.Errorf("the client secret generated for this update could not be removed: %w", delErr))
		}
		return nil, err
	}
	return out, nil
}

func (s *AppConfigurationService) put(ctx context.Context, endpoint string, body map[string]any) (*AppConfigurationResponse, error) {
	var out AppConfigurationResponse
	if err := requestJSON(ctx, s.cfg, http.MethodPut, endpoint, body, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return &out, nil
}

// hasClientSecrets reports whether the raw app (GET data) has at least one client secret.
func hasClientSecrets(app map[string]any) bool {
	secrets, _ := app["client_secrets"].([]any)
	return len(secrets) > 0
}

// Delete DELETEs /app-srv/apps/{clientID}.
func (s *AppConfigurationService) Delete(ctx context.Context, clientID string) error {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps", clientID)
	if err != nil {
		return err
	}
	if err := requestJSON(ctx, s.cfg, http.MethodDelete, endpoint, nil, nil, http.StatusNoContent, http.StatusOK); err != nil {
		return fmt.Errorf("delete app configuration: %w", err)
	}
	return nil
}
