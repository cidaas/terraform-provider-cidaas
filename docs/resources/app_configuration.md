---
page_title: "cidaas_app_configuration Resource - cidaas"
subcategory: "Apps"
description: |-
  Manages appv3 application configuration on cidaas v4 (Trustdesk) via app-srv/apps. Extdep content (user setup, hosted pages, verification) is referenced by ID only.
  Requires OAuth scopes cidaas:apps_read, cidaas:apps_write, cidaas:apps_delete.
  Only the attributes set in the configuration are changed on update. An attribute or nested sub-attribute that is omitted keeps its current value on the app (e.g. set in the Admin UI): grant_types, response_types, redirect_uris, scopes.default_scopes, token_lifetimes, authentication_setup, hosted_pages_layout_id, user_setup_id, client_auth_config, enabled, identity_providers (incl. webfinger), additional_access_token_payload, client_display_name and application_meta_data. Removing an attribute from the configuration therefore does not clear it; set [] (lists), "" (strings) or {} (maps) to clear it.
  Configurations that app-srv would reject are reported at plan time: on create, redirect_uris.redirect_uris (interactive types), client_auth_config.token_endpoint_auth_method (interactive types), grant_types / response_types (SINGLE_PAGE, NON_INTERACTIVE, DEVICE, SAML_SP) must be set; values are checked against the client_type rules (e.g. SINGLE_PAGE needs authorization_code and code).
---

# cidaas_app_configuration (Resource)

Manages appv3 application configuration on cidaas v4 (Trustdesk) via `app-srv/apps`. Extdep content (user setup, hosted pages, verification) is referenced by ID only.

Requires OAuth scopes `cidaas:apps_read`, `cidaas:apps_write`, `cidaas:apps_delete`.

Only the attributes set in the configuration are changed on update. An attribute or nested sub-attribute that is omitted keeps its current value on the app (e.g. set in the Admin UI): `grant_types`, `response_types`, `redirect_uris`, `scopes.default_scopes`, `token_lifetimes`, `authentication_setup`, `hosted_pages_layout_id`, `user_setup_id`, `client_auth_config`, `enabled`, `identity_providers` (incl. `webfinger`), `additional_access_token_payload`, `client_display_name` and `application_meta_data`. Removing an attribute from the configuration therefore does not clear it; set `[]` (lists), `""` (strings) or `{}` (maps) to clear it.

Configurations that app-srv would reject are reported at plan time: on create, `redirect_uris.redirect_uris` (interactive types), `client_auth_config.token_endpoint_auth_method` (interactive types), `grant_types` / `response_types` (SINGLE_PAGE, NON_INTERACTIVE, DEVICE, SAML_SP) must be set; values are checked against the client_type rules (e.g. SINGLE_PAGE needs `authorization_code` and `code`).

## Example Usage

```terraform
# Example: cidaas_app_configuration Resource (v4 Trustdesk)
#
# Configures client applications in Cidaas v4.
# Supports NON_INTERACTIVE (M2M), SINGLE_PAGE_WEBAPP, REGULAR_WEB, and NATIVE_MOBILE client types.
#
# Requires OAuth scopes: cidaas:apps_read, cidaas:apps_write, cidaas:apps_delete
# Provider: cidaas_version = "4.x"

resource "cidaas_app_configuration" "example" {
  client_name         = "terraform-example-spa"
  client_display_name = "Terraform Example SPA"
  client_type         = "SINGLE_PAGE"
  enabled             = true

  # "OAuth2.1" (default for interactive apps) or "OAuth2.0". OAuth 2.1 forbids implicit/password grants
  # and response_type token. Omit to keep the value set on the app.
  oauth_standard = "OAuth2.1"

  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  # Nested pkce matches app-srv. ["S256"] rejects plain (was disable_insecure_pkce_method = true).
  pkce = {
    require_pkce          = true
    code_challenge_method = ["S256"]
  }

  # A SINGLE_PAGE app with require_pkce must be a public client (no client secret).
  client_auth_config = {
    token_endpoint_auth_method = "none"
  }

  # Required for interactive client types (SINGLE_PAGE, REGULAR_WEB, ...): at least one redirect URI.
  redirect_uris = {
    redirect_uris = ["https://example.com/callback"]
  }

  ownership_details = {
    company_name    = "Example Corp"
    company_address = "1 Example Way"
    company_website = "https://example.com"
    description     = "Customer-facing single page app"
  }

  scopes = {
    allowed_scopes = ["openid", "profile"]
    default_scopes = ["openid"]
  }

  # Extra user attributes added as access token claims (Admin UI: "Additional Access Token Payload").
  # Not allowed for NON_INTERACTIVE and SAML_SP. Omit to keep the value set on the app; [] clears it.
  additional_access_token_payload = ["email", "roles"]

  # Shown on the login and consent pages. Omit to keep the value set on the app; "" clears it.
  client_display_name = "Example Portal"

  # Free-form string metadata. Omit to keep the value set on the app; {} clears it.
  application_meta_data = {
    team = "payments"
  }

  # Per-app authentication setup (Trustdesk). Tenant defaults are not managed by Terraform.
  # login_spi is app-only.
  authentication_setup = {
    auto_login_after_register       = false
    register_with_login_information = false
    enable_password_less_auth       = true
    allow_user_level_multi_provider = true
    social_business_ids             = false
    login_spi = {
      enable_login_spi = false
    }
  }

  # Link one or more cidaas_federation_provider resources to the app.
  # Replaces social_providers / custom_providers of the deprecated cidaas_app.
  # webfinger is recommended when any provider has is_provider_visible = false.
  # Omit identity_providers to keep the providers set on the app (e.g. in the Admin UI);
  # providers = [] detaches all of them.
  # identity_providers = {
  #   providers = [
  #     { provider_id = cidaas_federation_provider.entra.id },
  #     { provider_id = cidaas_federation_provider.google.id, is_provider_visible = false },
  #   ]
  #   webfinger = "domain_based_redirection"
  # }
}

# Confidential clients (token_endpoint_auth_method client_secret_basic / client_secret_post / client_secret_jwt)
# get a secret generated by cidaas (or your own, see "web" below). It is exposed as the sensitive client_secret
# (current secret) and client_secrets (current + retiring during rotation).
resource "cidaas_app_configuration" "backend" {
  client_name = "terraform-example-backend"
  client_type = "NON_INTERACTIVE"

  grant_types = ["client_credentials"]

  client_auth_config = {
    token_endpoint_auth_method = "client_secret_basic"
  }

  ownership_details = {
    company_name    = "Example Corp"
    company_address = "1 Example Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["cidaas:users_read"]
  }
}

output "backend_client_secret" {
  value     = cidaas_app_configuration.backend.client_secret
  sensitive = true
}

# Confidential web client (#5744). Without client_secret, cidaas generates the secret; read it from
# cidaas_app_configuration.web.client_secret. Set client_secret to keep the secret of a migrated
# client (app-srv v2.14.0+, applied on create only).
variable "web_client_secret" {
  type      = string
  sensitive = true
  default   = null
}

resource "cidaas_app_configuration" "web" {
  client_name    = "terraform-example-web"
  client_type    = "REGULAR_WEB"
  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  client_auth_config = {
    token_endpoint_auth_method = "client_secret_post"
  }
  client_secret = var.web_client_secret

  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }

  ownership_details = {
    company_name    = "Example Corp"
    company_address = "1 Example Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["openid", "profile", "email"]
  }
}
```

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `client_name` (String) Unique application name.
- `client_type` (String)
- `ownership_details` (Attributes) (see [below for nested schema](#nestedatt--ownership_details))
- `scopes` (Attributes) (see [below for nested schema](#nestedatt--scopes))

### Optional

- `additional_access_token_payload` (Set of String) User attributes added as extra claims to the access token ("Additional Access Token Payload" in the Admin UI), e.g. `["email", "roles"]`. Not allowed for `NON_INTERACTIVE` and `SAML_SP` apps. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update; set `[]` to clear it.
- `application_meta_data` (Map of String) Free-form string metadata of the app. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update; set `{}` to clear it. Non-string entries written by cidaas (e.g. `rfc7591` from dynamic client registration) are not shown and are never changed by this resource.
- `authentication_setup` (Attributes) Per-app authentication setup on Trustdesk (v4). Set these flags on the app via Terraform; tenant Default Authentication Setup is not managed by this provider. app-srv v2.14.0+ fills unset flags from the tenant defaults on create; flags not set here keep their current value on update. `login_spi` is app-only. Tenant-only flags such as `net_id` are not exposed here. Requires scopes `cidaas:apps_read` / `cidaas:apps_write`. (see [below for nested schema](#nestedatt--authentication_setup))
- `client_auth_config` (Attributes) Client authentication at the token endpoint. Required on create for interactive client types. When omitted, the current value on the app is kept on update. (see [below for nested schema](#nestedatt--client_auth_config))
- `client_display_name` (String) Name shown to users on the login and consent pages. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update; set `""` to clear it.
- `client_id` (String) OAuth client ID. Auto-generated when omitted on create. Import key.
- `client_secret` (String, Sensitive) Current client secret of a confidential client (`client_auth_config.token_endpoint_auth_method` `client_secret_basic`, `client_secret_post` or `client_secret_jwt`, the default). Null for public clients (`none`). When omitted, cidaas generates the secret on create, or when an existing app is switched to one of these methods. Set it to use your own secret, e.g. to keep the secret of a migrated client; this needs app-srv v2.14.0 or later (older versions fail the create and the app is deleted again). Your own secret is only applied on create: app-srv can't change a secret on update, so a different value on an existing app fails at plan time. Rotate secrets in the Admin UI or via the app-srv secrets API; the next refresh picks up the new value, then update or remove `client_secret` in the configuration. Stored in the Terraform state.
- `enabled` (Boolean) Whether the app is enabled. Defaults to `true` on create. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update.
- `grant_types` (List of String) Grant types. When omitted, app-srv v2.14.0+ sets its default on create (e.g. `authorization_code`, `client_credentials` for NON_INTERACTIVE) and the current value is kept on update.
- `hosted_pages_layout_id` (String) Reference to `cidaas_hosted_page_layout`. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update; set `""` to clear it.
- `identity_providers` (Attributes) Identity providers users can log in with on this app (app-srv `identity_providers`). Replaces `social_providers` / `custom_providers` / `saml_providers` / `ad_providers` of the deprecated `cidaas_app`. When omitted, the providers and `webfinger` currently on the app (e.g. set in the Admin UI) are kept on update; set `providers = []` to detach all providers. netID settings are never changed by this resource. (see [below for nested schema](#nestedatt--identity_providers))
- `oauth_standard` (String) OAuth standard of the app: `OAuth2.0` or `OAuth2.1`. When omitted on create, cidaas uses `OAuth2.1` for interactive client types. OAuth 2.1 forbids the `implicit` and `password` grant types and the `token` response type and requires exact redirect URI matches. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update.
- `pkce` (Attributes) Nested PKCE object sent to and read from app-srv (`pkce`). Replaces the former top-level `require_pkce` / `disable_insecure_pkce_method` bools on this resource. `code_challenge_method = ["S256"]` rejects insecure `plain` (AUTH10048); `["S256", "PLAIN"]` allows both methods. When omitted, the value on the app is kept (app-srv v2.14.0+ enables PKCE with S256 on create for public OAuth 2.1 clients). (see [below for nested schema](#nestedatt--pkce))
- `redirect_uris` (Attributes) (see [below for nested schema](#nestedatt--redirect_uris))
- `response_types` (List of String) Response types. When omitted, app-srv v2.14.0+ sets its default on create (`code` for interactive apps, none for NON_INTERACTIVE) and the current value is kept on update.
- `token_lifetimes` (Attributes) Token lifetimes. app-srv v2.14.0+ fills unset values with its defaults on create; values not set here keep their current value on update. (see [below for nested schema](#nestedatt--token_lifetimes))
- `user_setup_id` (String) Reference to `cidaas_user_setup`. When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update; set `""` to clear it.

### Read-Only

- `client_secrets` (Attributes List, Sensitive) All client secrets of the app (at most two: the retiring and the current secret during rotation). The last entry is the current secret (`client_secret`). Read-only. (see [below for nested schema](#nestedatt--client_secrets))
- `owner` (String) Application owner. Always `client` for Trustdesk customer apps (set automatically on create/update).
- `signing_key_config` (Attributes) (see [below for nested schema](#nestedatt--signing_key_config))

<a id="nestedatt--ownership_details"></a>
### Nested Schema for `ownership_details`

Required:

- `company_address` (String)
- `company_name` (String)
- `company_website` (String)

Optional:

- `description` (String) Description of the application (the `description` of the deprecated `cidaas_app`). When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update.


<a id="nestedatt--scopes"></a>
### Nested Schema for `scopes`

Required:

- `allowed_scopes` (List of String)

Optional:

- `default_scopes` (List of String)


<a id="nestedatt--authentication_setup"></a>
### Nested Schema for `authentication_setup`

Optional:

- `admin_client` (Boolean)
- `allow_guest_login` (Boolean)
- `allow_user_level_multi_provider` (Boolean) Allow users to link multiple identity providers.
- `auto_login_after_register` (Boolean) Automatically log the user in after registration.
- `enable_password_less_auth` (Boolean) Enable passwordless authentication methods (magic link / OTP).
- `group_selection_id` (String)
- `group_verification_request_id` (String)
- `is_login_success_page_enabled` (Boolean)
- `is_register_success_page_enabled` (Boolean)
- `is_remember_me_selected` (Boolean)
- `login_spi` (Attributes) Optional login SPI configuration for this app. (see [below for nested schema](#nestedatt--authentication_setup--login_spi))
- `register_with_login_information` (Boolean) Allow registration using login information.
- `social_business_ids` (Boolean) Enable social business IDs.
- `template_group_id` (String)
- `verification_options_id` (String)

<a id="nestedatt--authentication_setup--login_spi"></a>
### Nested Schema for `authentication_setup.login_spi`

Optional:

- `enable_login_spi` (Boolean) Enable login SPI for this app.
- `oauth_client_id` (String) OAuth client ID used by the login SPI.
- `spi_url` (String) Login SPI endpoint URL.



<a id="nestedatt--client_auth_config"></a>
### Nested Schema for `client_auth_config`

Optional:

- `token_endpoint_auth_method` (String) OAuth token endpoint auth method. For `client_secret_basic`, `client_secret_post` and `client_secret_jwt`, or when omitted (app-srv v2.14.0+ stores `client_secret_basic`, `none` for some client types), cidaas generates a client secret on create, exposed as `client_secret` / `client_secrets`. Use `none` for public clients (no secret; required for `SAML_SP`). `private_key_jwt` and `self_signed_tls_client_auth` need `jwks_uri` / `jwks`, and `tls_client_auth` needs `mtls`. Configure those in the Admin UI; they are preserved on update. Switching a confidential app to `none` is rejected by app-srv while the app still has client secrets ("remove client_secrets"): delete them in the Admin UI or via the app-srv secrets API first. When omitted, the value on the app is kept (app-srv v2.14.0+ sets a default on create).


<a id="nestedatt--identity_providers"></a>
### Nested Schema for `identity_providers`

Required:

- `providers` (Attributes List) Providers linked to the app. Each `provider_id` may appear only once. Set `[]` to detach all providers. (see [below for nested schema](#nestedatt--identity_providers--providers))

Optional:

- `webfinger` (String) Email-based provider routing. One of `domain_based_redirection`, `user_and_domain_based_redirection`, `no_redirection`. Recommended when any provider has `is_provider_visible = false`. When omitted, the current value on the app is kept; set `""` to clear it.

<a id="nestedatt--identity_providers--providers"></a>
### Nested Schema for `identity_providers.providers`

Required:

- `provider_id` (String) ID of the provider, e.g. `cidaas_federation_provider.<name>.id`.

Optional:

- `is_provider_visible` (Boolean) Show the provider on the login page. Defaults to `true`. Setting to `false` is not recommended without configuring `webfinger`.



<a id="nestedatt--pkce"></a>
### Nested Schema for `pkce`

Optional:

- `code_challenge_method` (List of String) Allowed PKCE code challenge methods (RFC 7636). `["S256"]` rejects `plain` and the implicit plain default (AUTH10048). `["S256", "PLAIN"]` allows both. Allowed values: `S256`, `PLAIN`.
- `require_pkce` (Boolean) When `true`, clients must send `code_challenge` on `/authz-srv/authz` and PAR (AUTH10063 when missing). Recommended for public clients (SPA, mobile).


<a id="nestedatt--redirect_uris"></a>
### Nested Schema for `redirect_uris`

Optional:

- `allowed_logout_urls` (List of String)
- `allowed_web_origins` (List of String)
- `post_logout_redirect_uris` (List of String)
- `redirect_uris` (List of String)


<a id="nestedatt--token_lifetimes"></a>
### Nested Schema for `token_lifetimes`

Optional:

- `code_lifetime_in_seconds` (Number)
- `default_max_age` (Number)
- `id_token_lifetime_in_seconds` (Number)
- `refresh_token_lifetime_in_seconds` (Number)
- `token_lifetime_in_seconds` (Number)


<a id="nestedatt--client_secrets"></a>
### Nested Schema for `client_secrets`

Read-Only:

- `client_secret` (String, Sensitive) Secret value.
- `client_secret_expires_at` (String) Expiry time (RFC 3339); null when the secret does not expire.
- `client_secret_issued_at` (String) Issue time (RFC 3339).
- `secret_id` (String) Server-generated secret ID.


<a id="nestedatt--signing_key_config"></a>
### Nested Schema for `signing_key_config`

Read-Only:

- `active_kid` (String)
- `next_kid` (String)
