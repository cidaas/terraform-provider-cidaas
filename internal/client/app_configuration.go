package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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
	// merge:"keep": when the provider sends none, the stored value is kept on update.
	OAuthStandard       string                     `json:"oauth_standard,omitempty" merge:"keep"`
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
	// ApplicationMetadata is free-form app metadata. Values may be non-strings (e.g. the
	// "rfc7591" object written by dynamic client registration), hence map[string]any.
	ApplicationMetadata map[string]any `json:"application_meta_data,omitempty"`
	// ApplicationType is the OIDC application_type (WEB / NATIVE).
	ApplicationType string `json:"application_type,omitempty" merge:"keep"`
	// JweEnabled requests encrypted ID tokens / responses (needs client keys: jwks_uri or jwks).
	JweEnabled *bool `json:"jwe_enabled,omitempty" merge:"keep"`
	// AuthorizationDetailsTypes lists RFC 9396 authorization_details types the app may request.
	AuthorizationDetailsTypes []string `json:"authorizationDetailsTypes,omitempty"`
	// The settings below are Optional + Computed in Terraform: an omitted block is sent from state,
	// and merge:"keep" keeps the stored value whenever the provider sends none (e.g. -refresh=false).
	OIDCClientMetadata     *OIDCClientMetadata     `json:"oidc_client_metadata,omitempty" merge:"keep"`
	OptClientSettings      *OptClientSettings      `json:"opt_client_settings,omitempty" merge:"keep"`
	PARConfig              *PARConfig              `json:"par_config,omitempty" merge:"keep"`
	DPoPConfig             *DPoPConfig             `json:"dpop_config,omitempty" merge:"keep"`
	CibaConfig             *CibaConfig             `json:"ciba_config,omitempty" merge:"keep"`
	DeepLinkConfig         *DeepLinkConfig         `json:"deep_link_config,omitempty" merge:"keep"`
	NativeToWebSSOSettings *NativeToWebSSOSettings `json:"native_to_web_sso_settings,omitempty" merge:"keep"`
	// ClientSecrets is write-once: app-srv v2.14.0+ keeps secrets supplied on create (auth#3809),
	// otherwise it generates one for secret-based methods. It is never sent on update (PUT ignores
	// it, and mergeAppConfiguration drops it, merge:"-"); rotate via /apps/{id}/secrets.
	ClientSecrets []SecretData `json:"client_secrets,omitempty" merge:"-"`
	// KeepStored lists JSON paths (e.g. "owner_ship_details.contacts") whose value is unknown in
	// the plan: the update keeps the stored value instead of removing it. This happens when state
	// has no value yet, e.g. after a provider upgrade with -refresh=false.
	KeepStored []string `json:"-"`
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

// CurrentSecret returns the app's current client secret, or "" when it has none.
//
// It uses app-srv's rule (app-model migration.legacyClientSecret, mapper_appmodel_to_app.go): the
// newest live secret (non-empty, not expired) by client_secret_issued_at, the later list entry
// winning a tie; when no secret is live, the first non-empty one. This is the value the legacy
// API, and so cidaas_app, shows as client_secret, so a `moved` block from cidaas_app keeps it
// (#2655). The list order alone is not reliable: the v1 to v3 migration appends the legacy
// secret with the app's creation time as issued_at, and an expired secret can be the last entry.
func (m AppConfigurationModel) CurrentSecret() string {
	return m.currentSecretAt(time.Now())
}

func (m AppConfigurationModel) currentSecretAt(now time.Time) string {
	best := -1
	for i, s := range m.ClientSecrets {
		if s.ClientSecret == "" || s.expiredAt(now) {
			continue
		}
		if best == -1 || !s.issuedAt().Before(m.ClientSecrets[best].issuedAt()) {
			best = i
		}
	}
	if best >= 0 {
		return m.ClientSecrets[best].ClientSecret
	}
	for _, s := range m.ClientSecrets {
		if s.ClientSecret != "" {
			return s.ClientSecret
		}
	}
	return ""
}

// issuedAt returns client_secret_issued_at truncated to millis (app-srv's stored precision).
// A missing or unreadable value sorts as the oldest, like in app-srv.
func (s SecretData) issuedAt() time.Time {
	t, ok := s.ClientSecretIssuedAt.Time()
	if !ok {
		return time.Time{}
	}
	return time.UnixMilli(t.UnixMilli())
}

// expiredAt mirrors app-model ClientSecretData.expiredAt: no expiry (or 0) never expires, and an
// expiry equal to now has passed. An unreadable expiry is treated as no expiry.
func (s SecretData) expiredAt(now time.Time) bool {
	t, ok := s.ClientSecretExpiresAt.Time()
	if !ok || t.UnixMilli() == 0 {
		return false
	}
	return !now.Before(t)
}

// Time parses the timestamp: RFC 3339 (appv3) or unix millis (legacy). ok is false when it is
// empty or unreadable.
func (t FlexTimestamp) Time() (time.Time, bool) {
	raw := strings.TrimSpace(string(t))
	if raw == "" {
		return time.Time{}, false
	}
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.UnixMilli(ms), true
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return time.UnixMilli(int64(f)), true
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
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
	// AllowGuestLoginGroups are the groups and roles assigned on guest login.
	AllowGuestLoginGroups []GuestLoginGroup `json:"allow_guest_login_groups,omitempty"`
}

// GuestLoginGroup is one authentication_setup.allow_guest_login_groups entry.
// Roles / DefaultRoles have no omitempty, as in app-model (shared.AllowedGroup). Terraform always
// sends the full list from plan / state, so roles are never cleared by accident.
type GuestLoginGroup struct {
	GroupID      string   `json:"groupId,omitempty"`
	Roles        []string `json:"roles"`
	DefaultRoles []string `json:"default_roles"`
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
	Description string `json:"description,omitempty"`
	// Contacts are contact e-mail addresses of the app owner.
	Contacts []string `json:"contacts,omitempty"`
	// GroupIDs (developer-group restriction) is not managed by cidaas_app_configuration: merge:"-"
	// always sends the stored value back.
	GroupIDs []string `json:"groupIds,omitempty" merge:"-"`
}

// AuthConfig maps client_auth_config (OAuth client authentication).
type AuthConfig struct {
	TokenEndpointAuthMethod string `json:"token_endpoint_auth_method,omitempty"`
	// TokenEndpointAuthSigningAlg is the signing alg for private_key_jwt / client_secret_jwt.
	TokenEndpointAuthSigningAlg string `json:"token_endpoint_auth_signing_alg,omitempty"`
	// JwksURI and Jwks hold the client's public keys (mutually exclusive). Required for
	// private_key_jwt, self_signed_tls_client_auth and jwe_enabled.
	JwksURI string `json:"jwks_uri,omitempty"`
	// Jwks is an inline JWK Set ({"keys":[...]}), kept as raw JSON.
	Jwks json.RawMessage `json:"jwks,omitempty"`
	// MTLS is required for tls_client_auth (RFC 8705).
	MTLS *MTLSConfig `json:"mtls,omitempty"`
}

// MTLSConfig maps client_auth_config.mtls.
type MTLSConfig struct {
	TrustStoreIDs                   []string        `json:"trust_store_ids,omitempty"`
	Identifier                      *MTLSIdentifier `json:"identifier,omitempty"`
	TLSCertificateBoundAccessTokens *bool           `json:"tls_client_certificate_bound_access_tokens,omitempty"`
}

// MTLSIdentifier is the certificate attribute a tls_client_auth client is bound to.
type MTLSIdentifier struct {
	// Type is subject_dn, san_dns, san_uri, san_ip or san_email.
	Type  string `json:"type,omitempty"`
	Value string `json:"value,omitempty"`
}

// OIDCClientMetadata maps oidc_client_metadata.
type OIDCClientMetadata struct {
	InitiateLoginURI                 string `json:"initiate_login_uri,omitempty"`
	ClientURI                        string `json:"client_uri,omitempty"`
	BackchannelLogoutURI             string `json:"backchannel_logout_uri,omitempty"`
	BackchannelLogoutSessionRequired *bool  `json:"backchannel_logout_session_required,omitempty"`
}

// OptClientSettings maps opt_client_settings. registration_client_uri / registration_access_token
// (dynamic client registration) are managed by cidaas and not modelled, so they are preserved.
type OptClientSettings struct {
	SectorIdentifierURI         string `json:"sector_identifier_uri,omitempty"`
	SubjectType                 string `json:"subject_type,omitempty"`
	IDTokenSignedResponseAlg    string `json:"id_token_signed_response_alg,omitempty"`
	IDTokenEncryptedResponseAlg string `json:"id_token_encrypted_response_alg,omitempty"`
	IDTokenEncryptedResponseEnc string `json:"id_token_encrypted_response_enc,omitempty"`
	UserinfoSignedResponseAlg   string `json:"userinfo_signed_response_alg,omitempty"`
	// The mixed-case keys are the real app-srv JSON names (app-model appv3/oauth OptClientSettings).
	UserinfoEncryptedResponseAlg string `json:"userinfo_Encrypted_Response_Alg,omitempty"`
	UserinfoEncryptedResponseEnc string `json:"userinfo_Encrypted_Response_Enc,omitempty"`
	RequestObjectSigningAlg      string `json:"request_object_signing_alg,omitempty"`
	RequestObjectEncryptionAlg   string `json:"request_object_encryption_alg,omitempty"`
	RequestObjectEncryptionEnc   string `json:"request_object_encryption_enc,omitempty"`
	RequireAuthTime              *bool  `json:"require_auth_time,omitempty"`
}

// PARConfig maps par_config (pushed authorization requests).
type PARConfig struct {
	Enabled                            *bool  `json:"enabled,omitempty"`
	RequirePushedAuthorizationRequests *bool  `json:"require_pushed_authorization_requests,omitempty"`
	PARLifetimeInSeconds               *int64 `json:"par_lifetime_in_seconds,omitempty"`
}

// DPoPConfig maps dpop_config.
type DPoPConfig struct {
	DPoPBoundAccessTokens *bool `json:"dpop_bound_access_tokens,omitempty"`
}

// CibaConfig maps ciba_config (client initiated backchannel authentication).
type CibaConfig struct {
	BackchannelTokenDeliveryMode               string `json:"backchannel_token_delivery_mode,omitempty"`
	BackchannelClientNotificationEndpoint      string `json:"backchannel_client_notification_endpoint,omitempty"`
	BackchannelAuthenticationRequestSigningAlg string `json:"backchannel_authentication_request_signing_alg,omitempty"`
	BackchannelUserCodeParameter               *bool  `json:"backchannel_user_code_parameter,omitempty"`
}

// DeepLinkConfig maps deep_link_config (mobile apps).
type DeepLinkConfig struct {
	TeamID      string `json:"teamId,omitempty"`
	BundleID    string `json:"bundleId,omitempty"`
	PackageName string `json:"packageName,omitempty"`
	KeyHash     string `json:"keyHash,omitempty"`
}

// NativeToWebSSOSettings maps native_to_web_sso_settings.
type NativeToWebSSOSettings struct {
	AllowedNativeClients []string `json:"allowed_native_clients,omitempty"`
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
	Success              bool                  `json:"success"`
	Status               int                   `json:"status"`
	Data                 AppConfigurationModel `json:"data"`
	RemovedClientSecrets int                   `json:"-"`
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

// Update changes the app with PUT /app-srv/apps/{clientID}.
//
// The PUT is a full replace on app-srv, so the stored app is read first and model is merged
// into it (see mergeAppConfiguration). appv3 fields the provider does not model, such as
// identity_providers.net_id or oidc_client_metadata, are sent back unchanged instead of being
// reset. There is no optimistic locking: a change made between the GET and the PUT to a field
// the provider does not manage is overwritten with the value read by the GET.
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
	current, err := s.getRaw(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("read app configuration before update: %w", err)
	}
	body, err := mergeAppConfiguration(current, model)
	if err != nil {
		return nil, err
	}

	// app-srv rejects public clients (token_endpoint_auth_method = "none") that still carry
	// client_secrets (APP10015). Remove existing secrets before PUT when switching to "none".
	var removedSecrets int
	if tokenEndpointAuthMethod(model) == AuthMethodNone && hasClientSecrets(current) {
		secretIDs, idErr := clientSecretIDs(current)
		if idErr != nil {
			return nil, fmt.Errorf("remove client secrets for public client: %w", idErr)
		}
		for i, secretID := range secretIDs {
			if delErr := s.DeleteSecret(ctx, clientID, secretID); delErr != nil {
				// i secrets were deleted before this one failed.
				if i > 0 {
					return nil, fmt.Errorf("remove client secret %s for public client (%d of %d secret(s) already removed): %w",
						secretID, i, len(secretIDs), delErr)
				}
				return nil, fmt.Errorf("remove client secret %s for public client: %w", secretID, delErr)
			}
		}
		removedSecrets = len(secretIDs)
	}

	out, err := s.put(ctx, endpoint, body)
	if err == nil {
		out.RemovedClientSecrets = removedSecrets
		return out, nil
	}
	if !IsMissingClientSecretError(err) || hasClientSecrets(current) ||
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

// getRaw GETs an app and returns its data object as raw JSON, including fields that
// AppConfigurationModel does not declare.
func (s *AppConfigurationService) getRaw(ctx context.Context, endpoint string) (map[string]any, error) {
	var out struct {
		Data json.RawMessage `json:"data"`
	}
	if err := requestJSON(ctx, s.cfg, http.MethodGet, endpoint, nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 || string(out.Data) == "null" {
		return map[string]any{}, nil
	}
	return decodeJSONObject(out.Data)
}

// hasClientSecrets reports whether the raw app (GET data) has at least one client secret.
func hasClientSecrets(app map[string]any) bool {
	secrets, _ := app["client_secrets"].([]any)
	return len(secrets) > 0
}

// clientSecretIDs extracts all secret_id values from the raw app's client_secrets slice.
func clientSecretIDs(app map[string]any) ([]string, error) {
	secrets, _ := app["client_secrets"].([]any)
	ids := make([]string, 0, len(secrets))
	for _, raw := range secrets {
		entry, _ := raw.(map[string]any)
		id, _ := entry["secret_id"].(string)
		if id == "" {
			return nil, fmt.Errorf("existing client_secret has no secret_id; remove it in the Admin UI")
		}
		ids = append(ids, id)
	}
	return ids, nil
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
