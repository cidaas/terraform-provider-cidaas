package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// missingClientSecretMsgs are the app-model validation texts app-srv returns (APP10015) when a
// secret-based token_endpoint_auth_method is saved on an app without client secrets: the oauth
// validator ("requires at least one client secret"), and, for interactive client types, the rule
// registry, which runs first (seen on app-srv v2.14.0 PUT).
var missingClientSecretMsgs = []string{
	"requires at least one client secret",
	"required sub-document missing: app.client_secrets",
}

// IsMissingClientSecretError reports whether err is an app-srv rejection for a missing client secret.
func IsMissingClientSecretError(err error) bool {
	if err == nil {
		return false
	}
	for _, msg := range missingClientSecretMsgs {
		if strings.Contains(err.Error(), msg) {
			return true
		}
	}
	return false
}

// RequiresClientSecret reports whether app-srv needs at least one client secret for method.
// An empty method defaults to client_secret_basic on app-srv.
func RequiresClientSecret(method string) bool {
	switch method {
	case "", "client_secret_basic", "client_secret_post", "client_secret_jwt":
		return true
	}
	return false
}

// tokenEndpointAuthMethod returns the auth method of model ("" when unset).
func tokenEndpointAuthMethod(model AppConfigurationModel) string {
	if model.ClientAuthConfig == nil {
		return ""
	}
	return model.ClientAuthConfig.TokenEndpointAuthMethod
}

// CreatedSecret is the data of POST /app-srv/apps/{clientID}/secrets.
type CreatedSecret struct {
	SecretID     string `json:"secret_id"`
	ClientSecret string `json:"client_secret"`
}

// CreateSecret POSTs /app-srv/apps/{clientID}/secrets. app-srv generates the first secret of an app
// with no secrets (409 otherwise). The auth method of the app is not checked.
func (s *AppConfigurationService) CreateSecret(ctx context.Context, clientID string) (*CreatedSecret, error) {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps", clientID, "secrets")
	if err != nil {
		return nil, err
	}
	var out struct {
		Data CreatedSecret `json:"data"`
	}
	if err := requestJSON(ctx, s.cfg, http.MethodPost, endpoint, map[string]any{}, &out, http.StatusCreated, http.StatusOK); err != nil {
		return nil, fmt.Errorf("create client secret: %w", err)
	}
	return &out.Data, nil
}

// DeleteSecret DELETEs /app-srv/apps/{clientID}/secrets/{secretID} (app-srv answers 202 Accepted).
func (s *AppConfigurationService) DeleteSecret(ctx context.Context, clientID, secretID string) error {
	endpoint, err := url.JoinPath(s.cfg.BaseURL, "app-srv/apps", clientID, "secrets", secretID)
	if err != nil {
		return err
	}
	if err := requestJSON(ctx, s.cfg, http.MethodDelete, endpoint, nil, nil, http.StatusOK, http.StatusAccepted, http.StatusNoContent); err != nil {
		return fmt.Errorf("delete client secret: %w", err)
	}
	return nil
}

// createWithGeneratedSecret is the fallback for app-srv versions that don't generate a secret on
// create (before v2.11.0): create the app as a public client (`none`), let app-srv generate a secret
// via the secrets API, then PUT the requested auth method (Update does both). If a step fails, the
// half-created app is deleted so no orphan app is left behind, and the error is returned.
func (s *AppConfigurationService) createWithGeneratedSecret(ctx context.Context, model AppConfigurationModel, createErr error) (*AppConfigurationResponse, error) {
	public := model
	public.ClientAuthConfig = &AuthConfig{TokenEndpointAuthMethod: "none"}
	public.ClientSecrets = nil
	created, err := s.create(ctx, public)
	if err != nil {
		// The public create failed for another reason; report the original error.
		return nil, errors.Join(createErr, fmt.Errorf("fallback create with token_endpoint_auth_method \"none\" also failed: %w", err))
	}
	clientID := created.Data.ClientID
	cleanup := func(stepErr error) error {
		if delErr := s.Delete(ctx, clientID); delErr != nil {
			return errors.Join(stepErr, fmt.Errorf("app %s was created but could not be deleted, delete it manually: %w", clientID, delErr))
		}
		return stepErr
	}
	// Update generates the missing secret and retries the PUT (see Update).
	model.ClientID = clientID
	out, err := s.Update(ctx, clientID, model)
	if err != nil {
		return nil, cleanup(fmt.Errorf("set token_endpoint_auth_method after creating the client secret: %w", err))
	}
	return out, nil
}

// ownSecretMinVersion is the first app-srv release that keeps a client secret supplied on create.
const ownSecretMinVersion = "v2.14.0"

// createWithSuppliedSecret creates the app with the caller's own client secret. app-srv v2.14.0+
// stores it; older versions reject client_secrets or replace it with a generated secret. In the
// second case the app has a secret the caller doesn't know, so it is deleted again and an error is
// returned. There is no fallback to a generated secret: that would silently drop the requested one.
func (s *AppConfigurationService) createWithSuppliedSecret(ctx context.Context, model AppConfigurationModel) (*AppConfigurationResponse, error) {
	supplied := model.ClientSecrets[len(model.ClientSecrets)-1].ClientSecret
	out, err := s.create(ctx, model)
	if err != nil {
		if IsMissingClientSecretError(err) {
			return nil, fmt.Errorf("%w (setting client_secret needs app-srv %s or later, auth#3809)", err, ownSecretMinVersion)
		}
		return nil, err
	}
	if out.Data.CurrentSecret() == supplied {
		return out, nil
	}
	notKept := fmt.Errorf("app-srv did not keep the supplied client_secret (needs app-srv %s or later, auth#3809); "+
		"remove client_secret to let cidaas generate one", ownSecretMinVersion)
	clientID := out.Data.ClientID
	if clientID == "" {
		return nil, errors.Join(notKept, fmt.Errorf("app-srv returned no client_id, delete the app %q manually", model.ClientName))
	}
	if delErr := s.Delete(ctx, clientID); delErr != nil {
		return nil, errors.Join(notKept, fmt.Errorf("app %s was created but could not be deleted, delete it manually: %w", clientID, delErr))
	}
	return nil, notKept
}
