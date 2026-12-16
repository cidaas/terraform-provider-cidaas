---
page_title: "Cidaas v3 to v4 Migration Guide"
---

# Cidaas v3 to v4 Migration Guide

This guide details how to migrate your Terraform configurations from **Cidaas v3** to **Cidaas v4 (Trustdesk)**.

## Overview

The `cidaas` provider supports both **v3** and **v4** environments in a single provider binary. You select the platform version in your provider configuration:

```hcl
provider "cidaas" {
  base_url       = "https://your-tenant.dev.cidaas.eu"
  cidaas_version = "4.x" # or "3.x"
}
```

## Strategy: Trustdesk resources vs shared/legacy configs

Provider 4.x is **Trustdesk-first**, not dual-platform compatibility for staying on cidaas v3 indefinitely (keep provider **3.5.x** for that).

1. **New Trustdesk resources** (`cidaas_app_configuration`, `cidaas_federation_provider`, layouts/themes/translations, user setup, verification, group selection/filter) require `cidaas_version = "4.x"`.
2. **Shared / legacy resources** may gain optional structure for Trustdesk, but **existing customer HCL must keep working** (no newly Required attributes that invalidate old configs). Prefer modern replacements where documented (`cidaas_app` → `cidaas_app_configuration`, social/custom → `cidaas_federation_provider`).

## Resource Mapping Matrix

| Category                  | Old Resource (v3 / Legacy)                              | New Resource (v4 / Standardized)                                                             | Migration Notes                                                                                                                                                                                    |
| :------------------------ | :------------------------------------------------------ | :------------------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Applications**          | `cidaas_app`                                            | `cidaas_app_configuration`                                                                   | Deprecated in v4. Migrate to `cidaas_app_configuration` for native `/app-srv/apps` app management, with a `moved` block (Terraform 1.8+, see below). |
| **Hosted Pages**          | `cidaas_hosted_page`                                    | `cidaas_hosted_page`                                                                         | Still exists on v3 and v4. Reserved system groups (`default`, `admin`) are protected against API deletion.                                                                                         |
| **Hosted page layout, theme & translations** | N/A                                                     | `cidaas_hosted_page_layout`<br>`cidaas_theme`<br>`cidaas_translations`                       | Additional v4-only resources. They do not replace `cidaas_hosted_page`. Apps reference a layout via `hosted_pages_layout_id`.                                                                      |
| **Identity Providers**    | `cidaas_social_provider`<br>`cidaas_custom_provider`    | `cidaas_federation_provider`                                                                 | Deprecated but still available on 3.x/4.x. Prefer `cidaas_federation_provider` on v4 (`OAUTH2`, `OPENID_CONNECT`, `SAML`, `LDAP`).                                                               |
| **Scopes & Roles**        | `cidaas_scope`<br>`cidaas_scope_group`<br>`cidaas_role` | `cidaas_scope`<br>`cidaas_scope_group`<br>`cidaas_role`                                      | Standardized across v3 and v4.                                                                                                                                                                     |
| **Groups**                | `cidaas_group_type`<br>`cidaas_user_groups`             | `cidaas_group_type`<br>`cidaas_user_groups`                                                  | Unchanged. Both resources still exist and are shared across v3 and v4.                                                                                                                             |
| **Group selection & filters** | Nested on `cidaas_app` (`group_selection`, `group_role_restriction`) | `cidaas_group_selection`<br>`cidaas_group_verification_filter`                               | Additional v4-only resources. They do not replace `cidaas_group_type` / `cidaas_user_groups`.                                                                                                       |
| **User Setup & MFA**      | N/A                                                     | `cidaas_user_setup`<br>`cidaas_verification_method`<br>`cidaas_verification_options`<br>`cidaas_suggest_verification_method` | Native v4 user setup & MFA option features. `cidaas_verification_method` enables/disables MFA methods tenant-wide (Admin → MFA Settings) and manages pluggable methods. |

---

## Application Migration (`cidaas_app` ➔ `cidaas_app_configuration`)

Below is the complete, zero-omissions mapping table showing how all fields from legacy `cidaas_app` map to `cidaas_app_configuration` in v4.

| Legacy Field (`cidaas_app`)                                                                            | Standardized v4 Field (`cidaas_app_configuration`)   | Attribute Type     | Description & Migration Notes                                                                                                            |
| :----------------------------------------------------------------------------------------------------- | :--------------------------------------------------- | :----------------- | :--------------------------------------------------------------------------------------------------------------------------------------- |
| `client_id`                                                                                            | `client_id`                                          | String             | Unique OAuth client identifier. Auto-generated on create if omitted.                                                                     |
| `client_name`                                                                                          | `client_name`                                        | String             | Name of the client application.                                                                                                          |
| `client_display_name` | `client_display_name` | String | Human-readable display name. Available on `cidaas_app_configuration` from provider **4.1.3**. When omitted, the value set on the app (e.g. in the Admin UI) is kept. |
| `client_type`                                                                                          | `client_type`                                        | String             | Application client type (`NON_INTERACTIVE`, `SINGLE_PAGE`, `REGULAR_WEB`, `NATIVE`, `MOBILE`, `DESKTOP`, `THIRD_PARTY`, `DEVICE`, etc.). |
| `description` | `ownership_details.description` | String | Moved into `ownership_details` block (app-srv stores it as `owner_ship_details.description`). Available from provider **4.1.3**. When omitted, the value set on the app (e.g. in the Admin UI) is kept. |
| `oauth_standard` | `oauth_standard` | String | `OAuth2.0` or `OAuth2.1` (provider **4.1.3+**). Interactive apps default to `OAuth2.1` on create, which forbids `implicit` / `password` grants and response type `token` and requires exact redirect URI matches. Set `OAuth2.0` explicitly if your app relies on these. |
| `enabled`                                                                                              | `enabled`                                            | Bool               | Enables or disables the client application (default: `true`).                                                                            |
| `company_name`                                                                                         | `ownership_details.company_name`                     | String             | Moved into `ownership_details` block.                                                                                                    |
| `company_address`                                                                                      | `ownership_details.company_address`                  | String             | Moved into `ownership_details` block.                                                                                                    |
| `company_website`                                                                                      | `ownership_details.company_website`                  | String             | Moved into `ownership_details` block.                                                                                                    |
| `allowed_scopes`                                                                                       | `scopes.allowed_scopes`                              | List(String)       | Moved into `scopes` block.                                                                                                               |
| `default_scopes`                                                                                       | `scopes.default_scopes`                              | List(String)       | Moved into `scopes` block.                                                                                                               |
| `redirect_uris`                                                                                        | `redirect_uris.redirect_uris`                        | List(String)       | Moved into `redirect_uris` block.                                                                                                        |
| `allowed_logout_urls`                                                                                  | `redirect_uris.allowed_logout_urls`                  | List(String)       | Moved into `redirect_uris` block.                                                                                                        |
| `post_logout_redirect_uris`                                                                            | `redirect_uris.post_logout_redirect_uris`            | List(String)       | Moved into `redirect_uris` block.                                                                                                        |
| `grant_types`                                                                                          | `grant_types`                                        | List(String)       | Allowed OAuth 2.0 grant types (`authorization_code`, `client_credentials`, `refresh_token`, etc.).                                       |
| `response_types`                                                                                       | `response_types`                                     | List(String)       | Allowed OAuth 2.0 response types (`code`, `token`, `id_token`).                                                                          |
| `token_lifetime_in_seconds`                                                                            | `token_lifetimes.access_token_lifetime_in_seconds`   | Int64              | Moved into `token_lifetimes` block. Access token validity in seconds.                                                                    |
| `id_token_lifetime_in_seconds`                                                                         | `token_lifetimes.id_token_lifetime_in_seconds`       | Int64              | Moved into `token_lifetimes` block. ID token validity in seconds.                                                                        |
| `refresh_token_lifetime_in_seconds`                                                                    | `token_lifetimes.refresh_token_lifetime_in_seconds`  | Int64              | Moved into `token_lifetimes` block. Refresh token validity in seconds.                                                                   |
| `require_pkce`                                                                                         | `pkce.require_pkce`                                  | Bool               | Nested under `pkce`. Requires PKCE for authorization code flow.                                                                          |
| `disable_insecure_pkce_method`                                                                         | `pkce.code_challenge_method`                         | List(String)       | Nested under `pkce`. Former `true` → `["S256"]` (reject plain); former `false`/omitted allow-plain → `["S256", "PLAIN"]`.                 |
| `token_endpoint_auth_method`                                                                           | `client_auth_config.token_endpoint_auth_method`      | String             | Moved into `client_auth_config` block (`none`, `client_secret_basic`, `client_secret_post`, `client_secret_jwt`, `private_key_jwt`, `tls_client_auth`, `self_signed_tls_client_auth`).                             |
| `client_secret` / `client_secret_wo` | `client_secret` (optional, computed) / `client_secrets` (computed) | String (Sensitive) | Provider **4.1.3+**. For `client_auth_config.token_endpoint_auth_method` `client_secret_basic`, `client_secret_post` or `client_secret_jwt` (the default), cidaas generates the secret on create, or when an existing app is switched to one of these methods. To keep the secret of a migrated client, set `client_secret`; this needs app-srv **v2.14.0+** and applies on create only (a different value on an existing app fails at plan time). `client_secret` is the current secret; `client_secrets` lists current and retiring secrets during rotation. Rotate in the Admin UI or via the app-srv secrets API. |
| `additional_access_token_payload` | `additional_access_token_payload` | Set(String) | Same name (provider **4.1.2+**). Not allowed for `SAML_SP` apps. |
| `social_providers`, `custom_providers`, `saml_providers`, `ad_providers`                               | `identity_providers.providers`                       | List(Object)       | Each entry `{ provider_id, is_provider_visible }` links a `cidaas_federation_provider` by ID. Optional `identity_providers.webfinger`.  |
| `application_meta_data` | `application_meta_data` | Map(String) | Same name (provider **4.1.3+**). String values only; non-string entries written by cidaas are kept. |
| `contacts` | `ownership_details.contacts` | List(String) | Moved into `ownership_details` block (provider **4.1.3+**). |
| `jwe_enabled` | `jwe_enabled` | Bool | Same name (provider **4.1.3+**). Needs `client_auth_config.jwks_uri` or `client_auth_config.jwks`. |
| `application_type` | `application_type` | String | Same name (provider **4.1.3+**). `WEB` or `NATIVE`. |
| `initiate_login_uri`, `client_uri`, `backchannel_logout_uri`, `backchannel_logout_session_required` | `oidc_client_metadata.*` | String / Bool | Moved into `oidc_client_metadata` block (provider **4.1.3+**). |
| `jwks_uri`, `jwks`, `token_endpoint_auth_signing_alg` | `client_auth_config.jwks_uri`, `client_auth_config.jwks`, `client_auth_config.token_endpoint_auth_signing_alg` | String | Moved into `client_auth_config` block (provider **4.1.3+**). `jwks` is the JWK Set JSON, e.g. `jsonencode({ keys = [...] })`. Required for `private_key_jwt` / `self_signed_tls_client_auth`. |
| `subject_type`, `sector_identifier_uri`, `id_token_signed_response_alg`, `id_token_encrypted_response_alg` / `_enc`, `userinfo_signed_response_alg`, `userinfo_encrypted_response_alg` / `_enc`, `request_object_signing_alg`, `require_auth_time` | `opt_client_settings.*` | String / Bool | Moved into `opt_client_settings` block (provider **4.1.3+**). |
| `allow_guest_login_groups` | `authentication_setup.allow_guest_login_groups` | List(Object) | Moved into `authentication_setup` (provider **4.1.3+**). Each entry `{ group_id, roles, default_roles }`. |
| `policy_uri`, `tos_uri` | `cidaas_hosted_page_layout.layout.policy_uri` / `tos_uri`, referenced via `hosted_pages_layout_id` | String | Moved to the hosted page layout in v4. |
| `group_ids` | – (not managed) | – | Developer-group restriction (`owner_ship_details.groupIds`). Not configurable with `cidaas_app_configuration`; the value on the app is kept unchanged. |
| `mobile_settings` (`team_id`, `bundle_id`, `package_name`, `key_hash`) | `deep_link_config` (`team_id`, `bundle_id`, `package_name`, `key_hash`) | Object | Same fields, renamed block (provider **4.1.3+**). |
| `is_hybrid_app` | `client_type = "HYBRID_APP"` | String | Hybrid mobile apps are a client type in v4. |
| – (new in v4) | `client_auth_config.mtls`, `par_config`, `dpop_config`, `ciba_config`, `authorization_details_types`, `native_to_web_sso_settings` | Object / Set(String) | mTLS client auth, PAR, DPoP, CIBA, rich authorization requests and native-to-web SSO (provider **4.1.3+**). |
| `hosted_page_group`                                                                                    | `hosted_pages_layout_id`                             | String (Extdep ID) | References the `cidaas_hosted_page_layout` that includes `cidaas_hosted_page` ID.                                                                    |
| `auto_login_after_register`, `register_with_login_information`, `enable_passwordless_auth` / `enable_password_less_auth`, `allow_user_level_multi_provider`, `social_business_ids` | `authentication_setup.*` on `cidaas_app_configuration` | Bool | Set per app in Terraform. Tenant Default Authentication Setup is admin/Trustdesk-only (not a Terraform resource). Deduplication / field lists stay on `cidaas_user_setup`. NetID is tenant-only and not exposed on the app resource. |
| `enable_deduplication`, `allow_disposable_email`, `validate_phone_number`, allowed/required fields | `user_setup_id` → `cidaas_user_setup` | String (Extdep ID) | Registration field and dedup policies. |
| `mfa`, `suggest_verification_methods`, `smart_mfa`, `allowed_mfa`                                      | `authentication_setup.verification_options_id`       | String (Extdep ID) | In v4, MFA settings and policies are managed via `cidaas_verification_options` resource. Which methods exist and are enabled tenant-wide is managed via `cidaas_verification_method`. |
| `group_selection`                                                                                      | `authentication_setup.group_selection_id`            | String (Extdep ID) | In v4, group selection policies are managed via `cidaas_group_selection` resource.                                                       |
| `group_role_restriction`                                                                               | `authentication_setup.group_verification_request_id` | String (Extdep ID) | In v4, group verification filters are managed via `cidaas_group_verification_filter` resource.                                           |

> **Settings not in the configuration are kept.** app-srv replaces the whole app on update (`PUT`). From provider **4.1.3**, every optional attribute of `cidaas_app_configuration` that is omitted keeps its current value on the app (e.g. set in the Admin UI), and settings the resource doesn't model (NetID, `owner_ship_details.groupIds`, dynamic client registration data) are read from the app and sent back unchanged, so a `terraform apply` no longer resets them. With provider 4.1.2 and earlier, values such as `jwe_enabled`, backchannel logout / initiate login URIs, `client_auth_config.jwks_uri`, PAR / DPoP / CIBA and NetID (and `oauth_standard`, which then fell back to `OAuth2.1`) were reset on every update.

### Application Before / After HCL Comparison

#### Legacy `cidaas_app` (v3 Monolithic)

```hcl
resource "cidaas_app" "legacy_full_app" {
  client_name                      = "sample_app_v3_full"
  client_display_name              = "Sample v3 Monolithic App"
  client_type                      = "SINGLE_PAGE"
  company_name                     = "Widas Concepts GmbH"
  company_address                  = "Maybachstraße 2, 71229 Leonberg"
  company_website                  = "https://widas.de"
  allowed_scopes                   = ["openid", "profile", "email", "cidaas:user_read"]
  default_scopes                   = ["openid", "profile"]
  grant_types                      = ["authorization_code", "refresh_token"]
  response_types                   = ["code"]
  redirect_uris                    = ["https://example.com/callback"]
  allowed_logout_urls              = ["https://example.com/logout"]
  post_logout_redirect_uris        = ["https://example.com/post-logout"]
  token_lifetime_in_seconds        = 86400
  id_token_lifetime_in_seconds     = 86400
  refresh_token_lifetime_in_seconds = 15780000
  require_pkce                     = true
  disable_insecure_pkce_method    = true
  token_endpoint_auth_method       = "client_secret_basic"
  hosted_page_group                = "default"
  auto_login_after_register        = false
  enable_deduplication             = true
}
```

#### Standardized `cidaas_app_configuration` (v4 Decoupled Microservice)

Set authentication setup flags on the app (Terraform manages **app-level only**; tenant Default Authentication Setup stays in Trustdesk):

```hcl
resource "cidaas_app_configuration" "v4_full_app" {
  client_name         = "sample_app_v3_full"
  client_display_name = "Sample v4 Decoupled App"
  client_type         = "SINGLE_PAGE"
  enabled             = true
  oauth_standard      = "OAuth2.1"

  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  # Nested pkce matches app-srv. ["S256"] rejects plain (was disable_insecure_pkce_method = true).
  pkce = {
    require_pkce          = true
    code_challenge_method = ["S256"]
  }

  ownership_details = {
    company_name    = "Widas Concepts GmbH"
    company_address = "Maybachstraße 2, 71229 Leonberg"
    company_website = "https://widas.de"
    description     = "Sample v4 application"
  }

  scopes = {
    allowed_scopes = ["openid", "profile", "email", "cidaas:user_read"]
    default_scopes = ["openid", "profile"]
  }

  redirect_uris = {
    redirect_uris             = ["https://example.com/callback"]
    allowed_logout_urls       = ["https://example.com/logout"]
    post_logout_redirect_uris = ["https://example.com/post-logout"]
  }

  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }

  token_lifetimes = {
    access_token_lifetime_in_seconds  = 86400
    id_token_lifetime_in_seconds      = 86400
    refresh_token_lifetime_in_seconds = 15780000
  }

  client_auth_config = {
    token_endpoint_auth_method = "client_secret_basic"
  }

  # Decoupled microservice resource ID references (Extdeps)
  hosted_pages_layout_id = cidaas_hosted_page_layout.example.id
  user_setup_id          = cidaas_user_setup.sample.id

  authentication_setup = {
    # Extdep refs
    verification_options_id       = cidaas_verification_options.web.id
    group_selection_id            = cidaas_group_selection.sample.id
    group_verification_request_id = cidaas_group_verification_filter.sample.id

    # Per-app authentication setup
    auto_login_after_register       = false
    register_with_login_information = false
    enable_password_less_auth       = true
    allow_user_level_multi_provider = true
    social_business_ids             = false
    login_spi = {
      enable_login_spi = false
    }
  }
}
```

### Migrate with a `moved` block (recommended)

An app managed by `cidaas_app` can be handed over to `cidaas_app_configuration` with a `moved` block. Terraform then manages the **same app**: the `client_id`, the client secret and all settings stay as they are. There is no `terraform state rm` / `terraform import`, and the app is never deleted or created again.

**Prerequisites**

- Terraform **1.8** or later (moving between resource types needs it).
- A provider version that supports the move (see the CHANGELOG) with `cidaas_version = "4.x"`.
- The provider points at the **same tenant** (`base_url`) as the `cidaas_app` state.

**Steps**

1. Replace the `cidaas_app` block with a `cidaas_app_configuration` block, using the mapping table above. Keep the resource name, or use the new one in the `moved` block.
2. Add `lifecycle { prevent_destroy = true }` while you migrate. Terraform then refuses any plan that would delete the app.
3. Add the `moved` block:

   ```hcl
   moved {
     from = cidaas_app.sample
     to   = cidaas_app_configuration.sample
   }
   ```

4. Run `terraform plan`. It must show `cidaas_app.sample has moved to cidaas_app_configuration.sample` and **no changes**. If it shows an update, the new block doesn't match the app yet: adjust the HCL until the plan is empty.
5. Run `terraform apply`. Only the Terraform state changes; nothing is sent to cidaas.
6. Optionally remove the `moved` block later (keep it while other workspaces or modules may still have the old address).

`count` and `for_each` resources move with one `moved` block for the whole resource.

**How it works**

Only `client_id` is carried over from the `cidaas_app` state. Terraform then reads the full app from cidaas (`GET /app-srv/apps/{client_id}`), including `client_secret`, `hosted_pages_layout_id`, `user_setup_id` and the identity providers, and compares it with your configuration. References such as `hosted_pages_layout_id = cidaas_hosted_page_layout.example.id` are resolved by Terraform as usual.

**Client secret**

- Leave `client_secret` out of the new block (or set the same value). The current secret is read from cidaas; nothing is generated or rotated.
- Remove `client_secret_wo` and `client_secret_wo_version`; they don't exist on `cidaas_app_configuration`, which stores `client_secret` in the state. Protect your state backend accordingly.
- Don't change `client_auth_config.token_endpoint_auth_method` in the same apply as the move. Do it in a separate apply afterwards.

**Caveats**

- **A refresh is required.** Don't run the first plan after the move with `-refresh=false`: the state holds only `client_id` until the app is read, so the plan stops with `Refresh required after moving from cidaas_app`. Run it once with a refresh; after that `-refresh=false` works as usual.
- `hosted_page_group` (a group **name** on `cidaas_app`) becomes `hosted_pages_layout_id` (a layout **ID**). Reference the `cidaas_hosted_page_layout` whose ID cidaas stores for the app; otherwise the plan shows an in-place update.
- Resources the app references that move to new types (for example `cidaas_social_provider` → `cidaas_federation_provider`) need their own migration. Their IDs on the app stay the same.
- Legacy-only attributes (for example `client_secret_wo`, the group fields) must be removed from the configuration; see the mapping table.
- **The app must exist.** If cidaas has no app with that `client_id` (deleted, or the provider points at another tenant), the plan fails with `App moved from cidaas_app not found` instead of creating a new app. Check `base_url` and the app, or remove the `moved` block.
- Any later difference between the configuration and the app is an **in-place update** of the same app, never a replacement.
- **CIBA on public clients.** cidaas gives every app created through the legacy API the CIBA setting `backchannel_token_delivery_mode = "poll"`, also public clients (`token_endpoint_auth_method = "none"`), although CIBA needs a confidential client. `cidaas_app_configuration` doesn't show this leftover for a public client, and the next update removes it from the app. Nothing to do in the configuration.
- **`initiate_login_uri` for web apps.** From app-srv v2.18.0, web apps (`SINGLE_PAGE`, `REGULAR_WEB`, `THIRD_PARTY`) need `oidc_client_metadata.initiate_login_uri` on every update (native apps when `allowed_scopes` contains `cidaas:invite`). Most legacy apps don't have it. The move itself still plans without changes, but the first change after it fails at plan with `Missing required initiate_login_uri` until you add the URI.
- **Apps without `enabled`.** Apps created through the legacy API on a v4 tenant can be stored without `enabled`, and cidaas then rejects their logins (`invalid_client: unknown client`). This is not caused by the move. Set `enabled = true` in `cidaas_app_configuration`; the next apply stores it.

**Rollback**

- Before `terraform apply`: remove the `moved` block and restore the `cidaas_app` block.
- After `terraform apply`: run `terraform state rm cidaas_app_configuration.sample` and import the app again under the address you want. The move itself never changes the app in cidaas.

**Terraform older than 1.8**

Move the app by hand instead:

```shell
terraform state rm cidaas_app.sample
terraform import cidaas_app_configuration.sample <client_id>
```

Or, with Terraform 1.5+, use an `import` block (`to = cidaas_app_configuration.sample`, `id = "<client_id>"`) after removing the old resource from the state.

---

## Identity Provider Migration (`cidaas_social_provider` / `cidaas_custom_provider` ➔ `cidaas_federation_provider`)

In Cidaas v4 (Trustdesk), prefer **`cidaas_federation_provider`** (`/federation/providers`) for Social, Custom OAuth2, OpenID Connect, SAML, and LDAP. Legacy `cidaas_social_provider` and `cidaas_custom_provider` are **deprecated but still registered and usable** on both 3.x and 4.x; migrate when you can. They will be removed in a future major release.

### Exhaustive Identity Provider Attribute Mapping

`cidaas_federation_provider` nests protocol settings: exactly one of `oauth2` (`OAUTH2` / `OPENID_CONNECT`), `saml` (`SAML`) or `ldap` (`LDAP`) must match `standard_type`.

| Legacy Field (`social_provider` / `custom_provider`) | Standardized v4 Field (`cidaas_federation_provider`) | Attribute Type     | Description & Migration Guidance                                                                                                                       |
| :--------------------------------------------------- | :--------------------------------------------------- | :----------------- | :----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `name` (social) / `provider_name` (custom)           | `provider_name`                                      | String             | Unique technical name per tenant (`^[a-zA-Z0-9_-]+$`). Requires replace.                                                                               |
| `provider_name` (social, e.g. `google`)              | `provider_type`                                      | String             | Platform: catalog social key (`google`, `apple`, `microsoft`, …) or `custom`. Sent as API `provider` (`provider` is a reserved Terraform meta-argument). |
| `display_name`                                       | `display_name`                                       | String             | Human-readable display name. Required for `SAML`.                                                                                                      |
| `standard_type`                                      | `standard_type`                                      | String             | `"OAUTH2"`, `"OPENID_CONNECT"`, `"SAML"` or `"LDAP"`.                                                                                                  |
| `client_id`                                          | `oauth2.client_id`                                   | String             | OAuth/OIDC client ID issued by the external IdP.                                                                                                       |
| `client_secret` / `client_secret_wo`                 | `oauth2.client_secret` / `oauth2.client_secret_wo`   | String (Sensitive) | Required unless `oauth2.pkce = true`. Prefer the write-only variant with `oauth2.client_secret_wo_version`.                                            |
| `authorization_endpoint`                             | `oauth2.authorization_endpoint`                      | String             | Custom providers only (or use `oauth2.wellknown_endpoint`). Not needed for catalog social providers.                                                   |
| `token_endpoint`                                     | `oauth2.token_endpoint`                              | String             | Custom providers only (or use `oauth2.wellknown_endpoint`).                                                                                            |
| `userinfo_endpoint`                                  | `oauth2.userinfo_endpoint`                           | String             | Custom providers with `userinfo_source = "USERINFOENDPOINT"` and no `wellknown_endpoint`.                                                              |
| N/A                                                  | `oauth2.userinfo_source`                             | String             | `USERINFOENDPOINT`, `IDTOKEN` or `ACCESSTOKEN`. Required for custom providers.                                                                         |
| `scopes`                                             | `oauth2.scopes` / `oauth2.scopes_config`             | List / Object      | Scope names, or the full scope setup (label + `required` / `recommended`).                                                                             |
| `claims`                                             | `oauth2.claims`                                      | Object             | `required_claims` / `optional_claims` with `user_info` and `id_token` lists.                                                                           |
| `userinfo_fields`                                    | `attribute_mapping`                                  | Map(Object)        | Map key = `field_key` (`email`, `customFields.<key>`, `identityCustomFields.<key>`); `external_key` is the provider attribute.                          |
| `logo_url`                                           | `logo_url`                                           | String             | Icon or logo URL of the provider.                                                                                                                      |
| `domains`                                            | `domains`                                            | List(String)       | Allowed email domains for domain-based routing.                                                                                                        |
| `enabled_for_admin_portal`                           | `enabled_for_admin_portal`                           | Bool               | Availability for the admin portal login.                                                                                                               |
| N/A                                                  | `owner`                                              | String             | Defaults to `"client"` for Admin UI compatibility.                                                                                                     |

Existing `cidaas_federation_provider` state from provider versions ≤ 4.1.x (flat `client_id`, endpoints at the top level) is upgraded automatically to the nested `oauth2` shape with `provider_type = "custom"` and `oauth2.userinfo_source = "USERINFOENDPOINT"`; update the HCL accordingly.

To read an existing provider, use the `cidaas_federation_provider` data source with `id` or `provider_name`.

### Identity Provider Before / After HCL Comparison

#### Legacy v3 (`cidaas_social_provider` & `cidaas_custom_provider`)

```hcl
# Legacy Social Provider (v3)
resource "cidaas_social_provider" "google" {
  name          = "default_google"
  provider_name = "google"
  client_id     = "google-client-id-123"
  client_secret = "google-client-secret-456"
}

# Legacy Custom Provider (v3)
resource "cidaas_custom_provider" "custom_oidc" {
  provider_name          = "custom_idp"
  display_name           = "Corporate OIDC IdP"
  client_id              = "custom-client-id"
  client_secret          = "custom-client-secret"
  authorization_endpoint = "https://idp.example.com/oauth/authorize"
  token_endpoint         = "https://idp.example.com/oauth/token"
  userinfo_endpoint      = "https://idp.example.com/oauth/userinfo"
}
```

#### Standardized v4 (`cidaas_federation_provider`)

```hcl
# Catalog social provider (v4): no endpoints needed
resource "cidaas_federation_provider" "google" {
  provider_name = "default_google"
  provider_type = "google"
  display_name  = "Google Login"
  standard_type = "OPENID_CONNECT"

  oauth2 = {
    client_id     = "google-client-id-123"
    client_secret = "google-client-secret-456"
  }
}

# Custom provider (v4)
resource "cidaas_federation_provider" "custom_oidc" {
  provider_name = "custom_idp"
  provider_type = "custom"
  display_name  = "Corporate OIDC IdP"
  standard_type = "OPENID_CONNECT"
  domains       = ["example.com"]

  oauth2 = {
    client_id              = "custom-client-id"
    client_secret          = "custom-client-secret"
    userinfo_source        = "USERINFOENDPOINT"
    authorization_endpoint = "https://idp.example.com/oauth/authorize"
    token_endpoint         = "https://idp.example.com/oauth/token"
    userinfo_endpoint      = "https://idp.example.com/oauth/userinfo"
  }
}
```

---

## Hosted Pages Migration

`cidaas_hosted_page` still manages the hosted page **group** (URLs and page content), on both v3 and v4. It was not split or replaced.

v4 adds separate resources around that group:

1. `cidaas_hosted_page` — group + `hosted_pages` entries (same role as in v3)
2. `cidaas_theme` — CSS upload
3. `cidaas_translations` — locale dictionaries
4. `cidaas_hosted_page_layout` — branding; **references** the group via `layout.hosted_page_group`

`cidaas_app_configuration` does not take a group name. It references the layout: `hosted_pages_layout_id`.

> [!IMPORTANT]
> **Reserved System Group Protection**: System reserved hosted page groups (`default` and `admin`) are hard-protected against accidental API deletion during `terraform destroy` or state teardowns.

### Hosted Pages Attribute Mapping

| v3 / Legacy                                              | v4                                                                 | Notes                                                                                          |
| :------------------------------------------------------- | :----------------------------------------------------------------- | :--------------------------------------------------------------------------------------------- |
| `cidaas_hosted_page.hosted_page_group_name`              | `cidaas_hosted_page.hosted_page_group_name`                        | Same resource. Referenced from the layout as `layout.hosted_page_group`.                       |
| `cidaas_hosted_page.default_locale`                      | `cidaas_hosted_page.default_locale`                                | Unchanged.                                                                                     |
| `cidaas_hosted_page.hosted_pages`                        | `cidaas_hosted_page.hosted_pages`                                  | Unchanged (`hosted_page_id`, `url`, `locale`, `content`).                                      |
| `cidaas_app.hosted_page_group`                           | `cidaas_app_configuration.hosted_pages_layout_id`                  | App now points at a `cidaas_hosted_page_layout` ID, not the group name.                        |
| App-level branding (`accent_color`, `logo_uri`, …)       | `cidaas_hosted_page_layout.layout`                                 | Additional v4 resource.                                                                        |
| N/A                                                      | `cidaas_theme`                                                     | Additional v4 resource. Filename is referenced from `layout.theme` / `resources.*.theme`.      |
| N/A                                                      | `cidaas_translations`                                              | Additional v4 resource. Locale set is referenced from `resources.*.translation_set`.           |

### Hosted Pages Before / After HCL Comparison

#### Legacy v3 (`cidaas_hosted_page` + group name on the app)

```hcl
resource "cidaas_hosted_page" "custom_group" {
  hosted_page_group_name = "custom_group"
  default_locale         = "en-US"

  hosted_pages = [
    {
      hosted_page_id = "login"
      locale         = "en-US"
      url            = "https://example.com/login"
    }
  ]
}

resource "cidaas_app" "legacy_app" {
  # ...
  hosted_page_group = cidaas_hosted_page.custom_group.hosted_page_group_name
}
```

#### v4 (`cidaas_hosted_page` plus layout, theme, translations)

```hcl
resource "cidaas_hosted_page" "custom_group" {
  hosted_page_group_name = "custom_group"
  default_locale         = "en-US"

  hosted_pages = [
    {
      hosted_page_id = "login"
      locale         = "en-US"
      url            = "https://example.com/login"
    }
  ]
}

resource "cidaas_theme" "custom_theme" {
  filename    = "custom.css"
  css_content = ".login-card { background-color: #ffffff; }"
}

resource "cidaas_translations" "en" {
  locale_id = "en-US"
  enabled   = true
  translations = {
    "login.title" = "Welcome to Example Portal"
  }
}

resource "cidaas_hosted_page_layout" "custom_layout" {
  description = "Example branding layout"

  layout = {
    hosted_page_group = cidaas_hosted_page.custom_group.hosted_page_group_name
    theme             = cidaas_theme.custom_theme.filename
    primary_color     = "#ef4923"
    accent_color      = "#f7941d"
    content_align     = "CENTER"
    media_type        = "IMAGE"
    logo_uri          = "https://example.com/logo.png"
  }

  resources = {
    "default-hosted-pages-webapp" = {
      translation_set = cidaas_translations.en.locale_id
      theme           = cidaas_theme.custom_theme.filename
    }
  }
}

resource "cidaas_app_configuration" "v4_app" {
  # ...
  hosted_pages_layout_id = cidaas_hosted_page_layout.custom_layout.id
}
```
