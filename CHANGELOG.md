# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [4.1.9]

### Fixed

- **`cidaas_app_configuration`: switching to `token_endpoint_auth_method = "none"` removes existing client secrets.** app-srv rejects a public client that still has `client_secrets` (`APP10015`), so the update failed. The provider now deletes the app's secrets before the update and shows a warning with the number of removed secrets. If a deletion fails partway, the error reports how many secrets were already removed.

## [4.1.8]

### Fixed

- **`cidaas_group_verification_filter`: `match_condition` accepts only `and` or `or`.** The API stores and returns these values in lower case, so a configured `"OR"` was planned as `"OR"` but read back as `"or"`, and apply failed with `Provider produced inconsistent result after apply`. Use `match_condition = "or"` / `"and"` (top level and in `role_filter`). The docs and example are updated.
- **`cidaas_hosted_page`: the `default` hosted page group can be managed again.** Create and update rejected `hosted_page_group_name = "default"` as a reserved system group. Only `admin` stays blocked there. Delete still does not call the API for `default` or `admin` and only removes them from state.

## [4.1.7]

### Fixed

- **`cidaas_consent` / `cidaas_consent_version`: consents deleted outside Terraform no longer abort the run.** If a consent (or consent version) is missing in cidaas, refresh used to fail with "Consent not found" / "Consent Version not found" (and "Invalid consent_id" when the consent had no versions left), so `plan` and `apply` stopped before anything was planned. The resource is now removed from state with a warning, and the plan creates it again. Note: re-created consent versions are new versions, so users may have to accept them again. An invalid `consent_group_id` is still an error.

## [4.1.6]

### Added

- **`cidaas_app_configuration`: migrate from `cidaas_app` with a `moved` block** ([#2655](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2655)). Needs Terraform 1.8+ and a v4 tenant.
  - `moved { from = cidaas_app.x  to = cidaas_app_configuration.x }` hands the app over without `terraform state rm` / `terraform import`. Only `client_id` is carried over; the rest, including `client_secret`, `hosted_pages_layout_id` and `user_setup_id`, is read from app-srv. When the configuration matches the app, the plan is empty, and the app is never deleted, created again or rotated.
  - If the app doesn't exist in app-srv (deleted, or the provider points at another tenant), the plan after the move fails with `App moved from cidaas_app not found` instead of creating a new app. Resources that were not moved keep the current behaviour (an app deleted outside Terraform is created again).
  - The first plan after the move needs a refresh: with `-refresh=false` it stops with `Refresh required after moving from cidaas_app` instead of planning a guessed update.
  - See "Migrate with a `moved` block" in the v3 to v4 migration guide and `examples/resources/cidaas_app_configuration/moved_from_app.tf`.

### Changed

- **`cidaas_app_configuration`: `oidc_client_metadata.initiate_login_uri` is checked at plan time** (app-srv v2.18.0, PnD 2454). Web apps (`SINGLE_PAGE`, `REGULAR_WEB`, `THIRD_PARTY`) need it on create and on every update, native apps when `allowed_scopes` contains `cidaas:invite`. A missing URI fails at `terraform plan` instead of APP10015 at apply. Apps that don't change (e.g. right after a `moved` block) are not checked.

### Fixed

- **`cidaas_app_configuration.client_secret` is the app's current secret** ([#2655](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2655)). It now follows app-srv's rule: the newest secret that hasn't expired (by `client_secret_issued_at`), instead of the last entry of `client_secrets`. Before, an app could show an expired secret, or the legacy secret that the v1 to v3 migration appended with an older issue date. This is the same value `cidaas_app` shows, so a `moved` block keeps it. Apps with one secret, or with a normal rotation, are unchanged; for the others the next refresh shows the correct secret. `client_secrets` is unchanged.
- **`cidaas_app_configuration`: apps without ownership details can be read and imported.** An app without `owner_ship_details` in app-srv (e.g. created outside Terraform) made refresh and `terraform import` fail with a "Value Conversion Error" on `ownership_details`. `ownership_details` is now null in state; it is required in the configuration, so the next plan shows an in-place update that sets it.
- **`cidaas_app_configuration`: public clients with the legacy CIBA default can be moved, imported and updated** ([#2655](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2655)). Apps created through the legacy API (e.g. with `cidaas_app`) get `ciba_config.backchannel_token_delivery_mode = "poll"` from app-srv, also public clients (`token_endpoint_auth_method = "none"`). app-srv rejects any CIBA setting on a public client, so the plan failed ("CIBA requires a confidential client"), and an update would fail with APP10015. For a public client `ciba_config` is now null in state, and the update removes the leftover from the app. A `ciba_config` set in the configuration of a public client still fails at plan, and confidential clients are unchanged.

## [4.1.5]

### Added

- **`cidaas_webhook.name`:** display name of the webhook, shown in the Admin UI instead of the URL ([GitHub #31](https://github.com/cidaas/terraform-provider-cidaas/issues/31)). Needs webhook-srv v1.14.0 or later.
  - Optional + Computed: when omitted, the name stored on the webhook (e.g. set in the Admin UI) is kept and read into state. webhook-srv can't remove a name, so removing the attribute keeps the current name.
  - Plan-time checks matching webhook-srv: at most 100 characters (bytes), no leading or trailing whitespace (webhook-srv trims it), and none of `` / | < > * ` ´ ' # , ; ! ? \ $ { } + ``.
  - On webhook-srv versions before v1.14.0 the name is dropped. A configured name then fails with a clear error instead of "Provider produced inconsistent result after apply", and a webhook created in that apply is deleted again. Webhooks without a name work as before.

### Fixed

- **`cidaas_registration_field`: `terraform apply` reset the group flag (`is_group`) of the field.** The provider sent `"is_group": false` on every create and update, and fieldsetup-srv stores the whole payload, so a field marked as a group outside Terraform (Admin UI, or SYSTEM groups seeded by cidaas such as `address`) lost the flag. The provider now reads the field before writing it and sends the stored `is_group` back unchanged; for a new field it is not sent. `is_group` is still not configurable in Terraform.
- **`cidaas_registration_field` docs and examples:** removed `is_group` ([GitHub #24](https://github.com/cidaas/terraform-provider-cidaas/issues/24)). The attribute was removed from the resource in 3.5.5, but the resource page and the examples (`resource.tf`, `text.tf`, `number.tf`, `date.tf`, `checkbox.tf`, `consent.tf`, `select_multiselect_radio.tf`, `registration_group.tf`) still set it, so copying them failed with `An argument named "is_group" is not expected here`.
- **`cidaas_registration_field`: `field_definition.regexes` composes a much smaller regex.** The AND-merged `regex` for length, contains and charset rules no longer lists every combination of total length and letter position. Matching is unchanged. The composed `regex` is now shorter, so an existing configuration using `regexes` shows a change on `field_definition.regex` in the next plan. Apply it once to update the stored value.
- **`cidaas_app_configuration.identity_providers.providers`: `Duplicate List Value` error at `terraform plan` when multiple `provider_id` values are unknown.** References to not-yet-created providers (e.g. `cidaas_federation_provider.*.id`) were treated as duplicates by `listvalidator.UniqueValues()`. The validator now checks only known `provider_id` values for duplicates.

## [4.1.4]

### Fixed

- **`cidaas_app_configuration.additional_access_token_payload` is accepted for `NON_INTERACTIVE` apps.** Setting it on a `NON_INTERACTIVE` app failed at `terraform plan` with "additional_access_token_payload not allowed". The plan-time check now only rejects `SAML_SP` apps, which issue no OAuth access tokens. The attribute docs, the example and the v3 → v4 migration guide are updated.
- **`cidaas_hosted_page`: "Duplicate Set Element" error on `terraform plan` / `apply` for a hosted page group that stores the same page more than once.** hostedpages-srv can keep identical entries (same `hosted_page_id`, `locale`, `url` and `content`) in one group, e.g. the default pages and the pages sent on create. `hosted_pages` is a set, so reading such a group failed with `Duplicate Set Element`. The configuration could then no longer be refreshed, updated or imported. Identical entries are now read as one entry. Pages that differ in `locale` or `content` are kept as separate entries.

## [4.1.3]

### Added

- **`cidaas_app_configuration`:** plan-time validation of the app-srv (app-model appv3) rules, so a configuration app-srv would reject with `400 APP10015` fails at `terraform plan` instead of on apply ([2610](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2610)). On create: `redirect_uris.redirect_uris` (SINGLE_PAGE, REGULAR_WEB, THIRD_PARTY, DESKTOP, ANDROID, IOS, WINDOWS_MOBILE), `client_auth_config.token_endpoint_auth_method` (interactive types incl. HYBRID_APP / MOBILE) and `grant_types` / `response_types` (SINGLE_PAGE, NON_INTERACTIVE, DEVICE, SAML_SP) must be set. Always: SINGLE_PAGE needs `authorization_code` + `code` and a public client with `require_pkce = true` (confidential without), NON_INTERACTIVE needs `client_credentials` and no response types, DEVICE needs `device_code`, SAML_SP needs `["implicit"]` / `["token"]` / `none`, `authorization_code` needs `code`, redirect URIs must not contain `#` and, with `allowed_logout_urls`, must be URLs with scheme and host; `implicit` / `password` grants and response type `token` are rejected for OAuth 2.1 apps (all new interactive apps, and existing apps whose `oauth_standard` is `OAuth2.1`), `default_scopes` must be in `allowed_scopes`. On update, omitted attributes keep the stored value and are not required.
- **`cidaas_app_configuration.application_meta_data`** (string values), previously only available on the deprecated `cidaas_app`. When omitted, the current value on the app is kept; set `{}` to clear. Non-string `application_meta_data` entries written by cidaas (e.g. `rfc7591` from dynamic client registration) are left unchanged.
- **`cidaas_app_configuration`: app settings that could only be set in the Admin UI** ([2610](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2610)). They were kept on update but couldn't be configured with Terraform ("Unsupported argument"). New Optional + Computed attributes, kept on the app when omitted:
  - `oidc_client_metadata`: `initiate_login_uri`, `client_uri`, `backchannel_logout_uri`, `backchannel_logout_session_required`.
  - `client_auth_config`: `token_endpoint_auth_signing_alg`, `jwks_uri`, `jwks` (JWK Set JSON) and `mtls` (`trust_store_ids`, `identifier`, `tls_client_certificate_bound_access_tokens`). Needed for `private_key_jwt`, `self_signed_tls_client_auth` and `tls_client_auth`, which the provider already accepted.
  - `jwe_enabled`, `application_type`, `authorization_details_types`, `ownership_details.contacts`, `authentication_setup.allow_guest_login_groups`.
  - `opt_client_settings` (subject type, sector identifier, ID token / UserInfo / request object signing and encryption), `par_config`, `dpop_config`, `ciba_config`, `deep_link_config`, `native_to_web_sso_settings`.
  - Plan-time checks matching app-srv: `jwks_uri` / `jwks` are mutually exclusive and required for `private_key_jwt`, `self_signed_tls_client_auth` and `jwe_enabled`; `jwks_uri` must be HTTPS; `tls_client_auth` needs `mtls.identifier`; CIBA needs a confidential client and `ping` an HTTPS notification endpoint (`poll` none); `par_lifetime_in_seconds` is 60–3600; `authorization_details_types` is not allowed for `NON_INTERACTIVE` / `SAML_SP`, DPoP-bound tokens not for `DEVICE`, `jwe_enabled` not for `SAML_SP`.
  - NetID (`identity_providers.net_id`), `owner_ship_details.groupIds` and dynamic client registration values stay unmanaged and are still kept unchanged.
  - Upgrading: a normal `terraform plan` reads the new attributes from the app and shows no changes. With `-refresh=false`, the first plan after the upgrade shows them as `(known after apply)`; the values on the app are kept.
- **`cidaas_app_configuration.client_display_name`** and **`oauth_standard`** (`OAuth2.0` / `OAuth2.1`), as on the deprecated `cidaas_app`. Interactive apps still default to `OAuth2.1` on create. When either attribute is omitted, the current value on the app (e.g. set in the Admin UI) is kept on update ([5673](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5673)).
- **`cidaas_app_configuration.ownership_details.description`**: the `description` of the deprecated `cidaas_app` (app-srv `owner_ship_details.description`). When omitted, the current value on the app is kept on update ([5673](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5673)).
- **`cidaas_app_configuration.client_secret`** / **`client_secrets`** (computed, sensitive): the client secret cidaas generates for confidential apps (`token_endpoint_auth_method` `client_secret_basic` / `client_secret_post` / `client_secret_jwt`). `client_secret` is the current secret; `client_secrets` also lists the retiring secret during rotation. Read-only, since v4 secrets are generated and rotated by cidaas ([5673](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5673)).
- **Own client secret on `cidaas_app_configuration`:** `client_secret` is now also optional. Set it to create a confidential client with your own secret, e.g. to keep the secret of a migrated client. This needs app-srv v2.14.0+ ([auth#3809](https://gitlab.widas.de/cidaas-v2/auth/issues/-/work_items/3809)). On older versions the create fails and the app is deleted again. The secret only applies on create: a different value on an existing app fails at plan time (rotate it in the Admin UI instead). Removing the attribute keeps the current secret. A secret together with a method that doesn't use one (`none`, `private_key_jwt`, ...) is rejected at plan time ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744)).

### Fixed

- **`cidaas_consent_version`:** no more diff on `consent_locales` on every plan ([2653](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2653)). consent-srv stores locales in lower case (`de-DE` becomes `de-de`, also for versions created by Terraform), while the validator only accepts `de-DE`. The provider now reads locales back in the validator's spelling, and an import identifier with either casing (`consent_id:version_id:de-de`) matches the configuration. The docs now say which `content` values cidaas v4 accepts for `consent_type = "URL"` (an http(s) URL or a single `<a href="{{url}}">…</a>` link, as stored by the Admin UI).
- **`cidaas_consent_version`: "Missing required attribute" when `consent_locales.url` isn't known yet** ([2676](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2676)). `terraform validate` / `plan` failed for a `url` (or, for `SCOPES`, a `content`) built from an input variable or another resource, because the check read the not-yet-known value as an empty string. Unknown values are now skipped; only a missing or empty value is reported. Two locales that aren't known yet are no longer reported as duplicates. Duplicate locales are now detected regardless of casing (`de-DE` / `de-de`), as consent-srv stores them as one entry.
- **`cidaas_app_configuration`:** `enabled`, `client_auth_config` and `identity_providers.webfinger` set in the Admin UI are kept when the configuration does not set them. Before, an apply re-enabled a disabled app (schema default `true`), dropped the token endpoint auth method (app-srv then rejected the update of PKCE apps) and removed `webfinger` when only `providers` was configured. `enabled` still defaults to `true` on create; `webfinger = ""` clears it.
- **`cidaas_app_configuration` example:** the SINGLE_PAGE example had no `redirect_uris`, which app-srv requires.
- **`cidaas_app_configuration`:** `terraform apply` no longer resets app settings made outside Terraform (Admin UI / API). `PUT /app-srv/apps/{client_id}` is a full replace (writable fields missing from the body are reset), and the provider sent only the attributes it models, so every update wiped `application_meta_data`, `client_display_name`, identity providers (`social_providers` / `custom_providers` in the old model) with `webfinger`, netID settings and any other appv3 field the provider does not model (e.g. `oidc_client_metadata`, `par_config`, `dpop_config`, `ciba_config`). Update now reads the app first and merges the planned attributes into it, so unmanaged fields are sent back unchanged.
- **`cidaas_app_configuration.identity_providers`:** when omitted, the providers and `webfinger` currently on the app are kept instead of being removed on the next apply; set `providers = []` to detach all providers. `is_provider_visible` still defaults to `true` for configured providers.
- **`cidaas_app_configuration`:** values set outside Terraform for modelled attributes the configuration does not set are no longer reset on apply (QC finding on [2610](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2610)). Affected: `redirect_uris` (`allowed_logout_urls`, `allowed_web_origins`, `post_logout_redirect_uris`), `scopes.default_scopes`, `grant_types`, `response_types`, `token_lifetimes`, `authentication_setup` (incl. `login_spi`), `hosted_pages_layout_id` and `user_setup_id`. These are now Optional+Computed and keep the current value when omitted; the `[]` schema defaults were removed. Values set in the configuration still win over Admin UI changes (shown as drift in `terraform plan`). Removing an attribute from the configuration no longer clears it; set `[]` / `""` to clear.
- **`cidaas_app_configuration`:** `owner`, `pkce` and `signing_key_config` keep their known values in the plan instead of showing `(known after apply)` on every update.
- **`cidaas_hosted_page_layout`: Admin UI layout defaults shown as drift** ([2654](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2654)). `layout.primary_color`, `accent_color`, `content_align`, `logo_align` and `media_type` are now Optional + Computed: when not set in the configuration, the value on the layout (e.g. `logo_align = "CENTER"` written by an Admin UI save) is kept and not shown as drift. Configured values stay authoritative. `content_align` / `logo_align` are validated (`LEFT`, `CENTER`, `RIGHT`) and read back upper-cased, because the legacy app-srv v1 save writes `"Center"`, which hostedpages-srv rejects on the next update.
- **`cidaas_app_configuration`: Admin UI changes removed by the next apply** ([2654](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2654)). Providers assigned in the Admin UI were removed when `identity_providers` isn't in the configuration (verified live on v4.1.2). Now kept, together with `redirect_uris`, `hosted_pages_layout_id`, `user_setup_id` and `application_meta_data` (see the 2610 entries). A managed object that isn't in the configuration also keeps the sub-fields the provider doesn't model, e.g. `identity_providers.net_id`, and `owner_ship_details.groupIds` (developer-group restriction) is never changed. Admin UI rewrites of hosted page layout values (`logoAlign` → `CENTER`), the hostedpages-srv layout cache and `net_id` removed by the Admin UI itself are service issues, not fixed here.
- **`cidaas_app_configuration`:** updates no longer reset app settings that the resource doesn't manage. app-srv `PUT /apps/{id}` is a full replace, so every `terraform apply` used to wipe values set in the Admin UI: `oauth_standard` fell back to `OAuth2.1` (rejecting `implicit` / `password` grants and response type `token`), and `client_display_name`, `jwe_enabled`, app metadata, backchannel logout / initiate login URIs, `client_auth_config.jwks_uri`, PAR / DPoP / CIBA config and NetID were cleared. The same applied to `owner_ship_details.contacts` and `owner_ship_details.groupIds` (developer-group restriction). The provider now reads the app before updating and sends unmanaged fields back unchanged. Removing a managed attribute from HCL still clears it, except for the Optional + Computed attributes, which keep their current value (`client_display_name`, `oauth_standard`, `ownership_details.description`, and from [5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744) `token_lifetimes`, `authentication_setup`, `client_auth_config`, `grant_types`, `response_types`, `pkce`) ([5673](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5673)).
- **`cidaas_app_configuration`: confidential clients failed with APP10015 "requires at least one client secret"** ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744)):
  - Changing `client_auth_config.token_endpoint_auth_method` of an existing app from `none` (or another method without a secret) to `client_secret_basic` / `client_secret_post` / `client_secret_jwt` failed, because app-srv doesn't generate a secret on update. The provider now lets cidaas generate the secret (`POST /apps/{id}/secrets`) and retries the update once. If the retry fails, the new secret is deleted again. Updates that already work make no extra calls.
  - Creating a confidential client failed on app-srv versions before v2.11.0, which don't generate a secret on create. The provider now creates the app with `none`, lets cidaas generate the secret, then sets the requested method. If any step fails, the half-created app is deleted.
  - `client_secret` / `client_secrets` are now planned as "known after apply" when the auth method changes, instead of keeping the old (empty) value, which made Terraform fail with "Provider produced inconsistent result after apply".
  - app-srv v2.14.0 rejects a missing secret with "rule registry required sub-document missing: app.client_secrets" for interactive client types. The provider now recognises this message too, so the update fallback above also works there.
- **`cidaas_app_configuration`: creates failed with "Provider produced inconsistent result after apply" on app-srv v2.14.0+** ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744)). app-srv now fills defaults on create ([auth#3809](https://gitlab.widas.de/cidaas-v2/auth/issues/-/work_items/3809)): `token_lifetimes`, `authentication_setup`, `client_auth_config.token_endpoint_auth_method`, `grant_types`, `response_types`, and `pkce` for public clients. These attributes are now Optional + Computed: values you don't set take the server value and keep it on later updates. Before, `grant_types` / `response_types` were planned as `[]` and `client_auth_config` as null, so creates without them failed.
- **`cidaas_app_configuration.pkce`:** when omitted, the value on the app is now kept on update. Before, it was planned as unknown and dropped from the full-replace PUT. On app-srv v2.14.0, which turns on PKCE for public SPAs on create, the next update then failed with "single_page without pkce must be confidential" ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744)).
- **`cidaas_app_configuration`:** removing a client secret generated for a failed update was reported as an error although it worked, because app-srv answers `DELETE /apps/{id}/secrets/{secretId}` with 202 ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744)).
- **`cidaas_federation_provider`: "Provider produced inconsistent result after apply" on `.oauth2`** when `oauth2.client_secret` is set. identity-provider-srv now returns the secret masked (`********`), and the provider wrote the mask into state. The configured secret is now kept in state. On import, `client_secret` stays null because it can't be read back. Set it in the configuration; the next apply sends it ([5744](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5744), found by the CI acceptance tests).
- **`cidaas_app_configuration.client_auth_config.token_endpoint_auth_method`:** now accepts `client_secret_jwt` and `self_signed_tls_client_auth`. app-srv supports both, but the provider rejected them at plan time.
- **v3 → v4 migration guide:** the `cidaas_app` → `cidaas_app_configuration` mapping listed `description` as a top-level attribute (it is `ownership_details.description` in v4) and omitted `client_secret`, `oauth_standard` and `additional_access_token_payload`.

## [4.1.2]

### Added

- **`cidaas_event_retention`** (v4 only): per-event-type data retention (`daysToLive` of changelog / user activity events) via webhook-srv `GET`/`PATCH /webhook-srv/eventdescriptions/retention` ([2539](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2539)). Separate from `cidaas_webhook`.
  - One instance per tenant: `retention` maps event type ID → days to live; computed `catalog` lists every configurable event type with `object_type`, current `days_to_live` and `default_days_to_live` / `min_days_to_live` / `max_days_to_live`.
  - Only listed event types are managed. Removing an entry, or destroying the resource, restores that event type's default `daysToLive`. Unchanged entries are not re-sent.
  - Plan-time validation against the live catalog, matching webhook-srv: unknown event types, immutable event types (no retention bounds) and values outside min/max are rejected before anything is sent, since the API applies entries one by one.
  - Clear error when retention is not active on the tenant (`custom_reporting` feature off, webhook-srv 403 "retention is not active"). Requires scopes `cidaas:eventdescriptions_retention_read` / `cidaas:eventdescriptions_retention_write`.
  - Import with ID `event_retention`; import adopts every configurable event type.
- **`cidaas_app_configuration.additional_access_token_payload`:** user attributes added as extra access token claims ("Additional Access Token Payload" in the Admin UI), previously only available on the deprecated `cidaas_app`. Setting it on `NON_INTERACTIVE` or `SAML_SP` apps fails at plan time (app-srv rejects it for those types). When the attribute is omitted, the current value on the app (e.g. set in the Admin UI) is sent back on update instead of being reset by the full-replace PUT; set `[]` to clear it ([5551](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5551)).

### Fixed

- **`cidaas_notification_template`:** `locale` now accepts language-only tags such as `de` and `en`. Since v4.0.0 the validator only allowed `language-REGION` (`^[a-z]{2}-[A-Z]{2}$`), so seeded notification-srv templates stored with `de`/`en` could not be imported (`terraform plan -generate-config-out` failed with `Invalid Attribute Value Match`) or managed. `locale` is now validated against the same BCP47 list as `cidaas_template` ([5545](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5545)).
- **`data.cidaas_notification_templates`, `data.cidaas_notification_template_groups`:** a `graph_filter` that matches nothing now returns an empty list instead of failing with `failed to parse notification-srv response`. notification-srv answers graph searches without a match with `204 No Content` and no body; the template type graph search had the same handling and is fixed too.

## [4.1.1]

`cidaas_federation_provider` now matches provider-model v1.11.x. Existing **state** is upgraded automatically (schema v0 → v1), but **HCL** must move the flat OAuth2 attributes into the nested `oauth2` block and set `provider_type`.

### Added

- **`data.cidaas_federation_provider`:** look up one federation provider by `id` (`GET /federation/providers/:id`) or `provider_name` (`GET /federation/providers?provider_name=`, exactly one match required). Exposes the resource attributes; secrets are sensitive.
- **`cidaas_federation_provider`:** nested `oauth2`, `saml` and `ldap` blocks (exactly one must match `standard_type`), `provider_type` (API `provider`: catalog social key or `custom`), `description`, `enabled_for_admin_portal`, `attribute_mapping`, `created_time` / `updated_time`.
  - `oauth2`: `pkce`, `userinfo_source`, `wellknown_endpoint`, `authorization_parameters`, `token_endpoint_auth` (JSON), `scopes`, `scopes_config`, `claims`, `amr_config`, `groups`, `client_secret` / `client_secret_wo` + `client_secret_wo_version`.
  - `saml`: `meta_data`, `sign_auth_request`, `user_id_attribute`, `protocol_binding_method`, `idp_initiated_config`, `signature_config`, `encryption_config`; computed `sp_signing_certificates` / `sp_encryption_certificates`.
  - `ldap`: `connection_string` / `host`, `port`, `use_ssl`, `bind_dn`, `bind_credentials` / `bind_credentials_wo` + version, `base_dn` / `search_base`, `filter`, `user_filter`, `unique_field`, `user_sync`, `default_groups`.
- Plan-time validation: nest vs `standard_type`, `display_name` for SAML, custom OAuth2 endpoints (`wellknown_endpoint` or `authorization_endpoint` + `token_endpoint`, `userinfo_endpoint` for `USERINFOENDPOINT`) and `userinfo_source`, client secret unless PKCE, https endpoints, LDAP connection and search base, `attribute_mapping` key = `field_key` and `data_type` per protocol.
- **`cidaas_verification_method`** (v4 only): MFA verification method configuration via `verification-actions-srv/config` (Admin → Multifactor Settings → MFA Settings). Separate from `cidaas_verification_options` and `cidaas_suggest_verification_method`.
  - **System methods** (`EMAIL`, `SMS`, `TOTP`, …; owner other than `CLIENT`) are adopted and configured: `active`, `locale_text`, `encryption_config` (`enabled`, `mode`). Destroy only removes them from state; the method is left unchanged on the tenant.
  - **Pluggable methods** (owner `CLIENT`) are created and deleted: `url`, `auth_type` (`Bearer` / `oauth` / `oauth2`), `cidaas_auth_details.client_id`, `prerequisite`, `factor`, `category`, `icon`, `amr_values`, `acr_pin`.
  - System vs pluggable is decided by the method's `owner` on the server, like verification-actions-srv. Import by `verification_type`.
  - `locale_text` is always sent on update (the API replaces the list), so omitting it keeps the current texts instead of wiping them.
  - Plan-time validation: `url` requires `auth_type` and `cidaas_auth_details`, absolute `url`, enums for `auth_type`, `factor` and `encryption_config.mode`, non-empty `locale`; on apply, pluggable-only attributes on system methods and `encryption_config` on pluggable methods are rejected with a clear error.
- **`data.cidaas_verification_method`** (v4 only): read one verification method by `verification_type`; exposes the resource attributes plus the API-resolved `name` / `description`. A missing type lists the available ones.
- **`cidaas_app_configuration.identity_providers`:** link one or more identity providers (e.g. `cidaas_federation_provider`) to an app via app-srv `identity_providers` — `providers[] { provider_id, is_provider_visible }` and `webfinger`. Replaces `social_providers` / `custom_providers` / `saml_providers` / `ad_providers` of the deprecated `cidaas_app` ([5511](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5511), [GitHub #30](https://github.com/Cidaas/terraform-provider-cidaas/issues/30)).

### Changed

- **`cidaas_federation_provider`:** catalog social providers (`apple`, `google`, `microsoft`, …) are created with credentials only; endpoints and `userinfoSource` are no longer forced. `userinfoSource` is no longer hardcoded to `USERINFOENDPOINT`. Read-only fields (timestamps, SAML SP certificates) are never sent.
- **`cidaas_federation_provider`:** `display_name` is optional (required for SAML only).
- v3→v4 migration guide: federation attribute mapping and examples use the nested schema.
- **`cidaas_registration_field`:** CONSENT `local_texts.consent_label` is sent as API `consentLabel.label_text` (snake_case, matching fieldsetup). CamelCase `labelText` is dropped by fieldsetup, so Trustdesk showed the name but not the consent label. Reads still accept Trustdesk `localeText` / legacy `labelText`.
- **`cidaas_registration_field`:** CONSENT plain `consent_label` text is expanded on create/update to Trustdesk HTML `<a href="{{consent_id}}">…</a>` (same string on API `label` and `label_text`) using `consent_refs` ([5314](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5314)). Prefer `label_text` for the link body.

### Removed

- **`cidaas_federation_provider`:** top-level `client_id`, `client_secret`, `client_secret_wo`, `client_secret_wo_version`, `authorization_endpoint`, `token_endpoint`, `userinfo_endpoint`. Use the same attributes inside `oauth2`.



## [4.1.0]

Minor after `v4.0.1`. Existing 4.0.x **state** stays valid, but `cidaas_app_configuration` **HCL** that still uses top-level `require_pkce` / `disable_insecure_pkce_method` must move those into nested `pkce`.

### Added

- **`cidaas_app_configuration.authentication_setup`:** Per-app authentication setup flags (`auto_login_after_register`, `register_with_login_information`, `enable_password_less_auth`, `allow_user_level_multi_provider`, `social_business_ids`) plus nested `login_spi` (`enable_login_spi`, `oauth_client_id`, `spi_url`) ([5305](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5305)). Tenant Default Authentication Setup is not managed by Terraform (admin-only Trustdesk / `app-srv/apps/auth-setup-defaults`).

### Changed

- v3→v4 migration guide: Trustdesk app auth flags map to `cidaas_app_configuration.authentication_setup`, not `user_setup` / `verification_options`.
- Docs: app `authentication_setup` examples; `login_spi` notes; resource-dependency order; custom provider scope formatting; user setup authorization requirements.
- **`cidaas_app_configuration`:** PKCE is nested `pkce { require_pkce, code_challenge_method }` to match app-srv ([5304](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5304)). Map former `disable_insecure_pkce_method = true` to `code_challenge_method = ["S256"]` (or `["S256", "PLAIN"]` to allow plain). Nested PKCE state is computed from the API response.

### Removed

- **`cidaas_app_configuration`:** top-level `require_pkce` and `disable_insecure_pkce_method`. Use nested `pkce { require_pkce, code_challenge_method }` instead ([5304](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5304)).

### Fixed

- **`cidaas_registration_field`:** CONSENT `local_texts.consent_label` is sent as API `consentLabel.labelText` (camelCase) ([5314](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/work_items/5314)). Previously `label_text` was sent, so Trustdesk showed the name but not the consent label. Reads still accept Trustdesk `localeText` / legacy `label_text`.
- **`cidaas_app_configuration`:** custom `client_id` no longer causes “Provider produced inconsistent result after apply” (explicit values are forwarded; only null/unknown are cleared before create) ([2509](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2509), [2510](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2510), [2511](https://gitlab.widas.de/cidaas-v2/framework/issues/-/work_items/2511)).
- **`cidaas_user_setup`:** plan-time refs in `allowed_fields` / `required_fields` no longer crash; unknown list/set elements are skipped instead of forcing string conversion.
- HTTP client: Authorization header is preserved on same-host redirects so token refresh against the cidaas host does not drop credentials.

## [4.0.1]

Patch after `v4.0.0`. Existing 3.5.x / 4.0.0 state stays valid. Prefer HCL `cidaas_version` plus either provider-block credentials or the existing env vars.

### Added

- Provider attributes **`client_id`** and **`client_secret`** on `provider "cidaas"`. `client_secret` is `Sensitive`. Precedence: HCL → `TERRAFORM_PROVIDER_CIDAAS_CLIENT_ID` / `TERRAFORM_PROVIDER_CIDAAS_CLIENT_SECRET`.
- **Data sources** restored (4.0.0 shipped none): `cidaas_role`, `cidaas_group_type`, `cidaas_scope`, `cidaas_scope_group`, `cidaas_system_template_option`, `cidaas_consent`, `cidaas_social_provider`, `cidaas_custom_provider`, `cidaas_registration_field`, `cidaas_notification_service_setup`, `cidaas_notification_service_setups`, `cidaas_notification_templates`, `cidaas_notification_template_groups`, `cidaas_webhook_events`.

### Changed

- **`cidaas_social_provider`** and **`cidaas_custom_provider`** are registered again (deprecated). Schema matches 3.5.x (`claims` / `userinfo_fields` including UpgradeState v0→v1; custom nests; `client_secret_wo`). Prefer `cidaas_federation_provider` on Trustdesk.
- Import docs (`import.sh`) restored for remaining resources.
- GitHub GoReleaser workflow restored so `v*` tags publish again.

### Fixed

- **`cidaas_federation_provider`:** Create and Update send the same payload (`provider` + nested `oauth2`), so updates no longer fail with P10003 when those fields were dropped by `omitempty`.
- **`cidaas_custom_provider`:** Update initializes empty `userInfoFields` with a default `sub` mapping.
- **`cidaas_consent_version`:** `consent_locales.content` is optional; `consent_type` remains optional. Version assignment no longer depends on a zero-value check.

## [4.0.0]

Provider **4.x targets cidaas v4 (Trustdesk)**. Set `cidaas_version = "4.x"` (or `TERRAFORM_PROVIDER_CIDAAS_VERSION` / `CIDAAS_VERSION`). Existing **v3-only Terraform customers should remain on provider 3.5.x**. Follow the [v3 to v4 migration guide](docs/guides/v3-to-v4-migration.md) when moving a tenant to Trustdesk.

### Added

- **Trustdesk (v4) resources** — require `cidaas_version = "4.x"` (Configure fails on `3.x`):
  - **`cidaas_app_configuration`:** Trustdesk app model (`/app-srv/apps`).
  - **Hosted pages:** `cidaas_hosted_page_layout`, `cidaas_theme`, `cidaas_translations` (layouts, CSS, locale strings). `cidaas_hosted_page` remains the shared hosted-page group resource (may gain optional nests; existing HCL stays valid).
  - **`cidaas_user_setup`:** registration flows, deduplication, allowed fields, and group role assignments (`/user-srv/usersetup`).
  - **Verification / MFA:** `cidaas_suggest_verification_method`, `cidaas_verification_options`.
  - **Group access:** `cidaas_group_selection`, `cidaas_group_verification_filter`.
  - **`cidaas_federation_provider`:** OAuth2, OpenID Connect, SAML, and LDAP via `/federation/providers` (preferred IdP on Trustdesk). Supports `client_secret_wo` / `client_secret_wo_version`.
- Provider attribute **`cidaas_version`** (required via HCL or env) so v4-only resources can reject `3.x` configurations cleanly.

### Changed

- Shared/legacy resource **types** from 3.5.x remain available. Existing customer HCL for those resources must keep validating (optional additive fields / Trustdesk structure are allowed; newly Required attributes are not).
- Consent OAuth scopes renamed: `cidaas:tenant_consent_*` → `cidaas:consent_read` / `cidaas:consent_write` / `cidaas:consent_delete`. Update the Terraform client's assigned scopes.
- **Identity providers:** `cidaas_social_provider` and `cidaas_custom_provider` remain registered (deprecated). Prefer `cidaas_federation_provider` on Trustdesk. Schema coverage matches 3.5.x (`claims` / `userinfo_fields` on social including UpgradeState v0→v1; custom nests; write-only `client_secret_wo`).

### Deprecated

- `cidaas_app`: legacy appv1 resource. On Trustdesk use `cidaas_app_configuration`.
- `cidaas_social_provider` and `cidaas_custom_provider`: migrate to `cidaas_federation_provider` on Trustdesk when possible.
- `cidaas_template`: use `cidaas_notification_template`.
- `cidaas_template_group`: use `cidaas_notifications_template_group`.
- `cidaas_social_provider` and `cidaas_custom_provider`: still registered. For new designs use `cidaas_federation_provider`.

### Removed

- All data sources. Look up IDs from managed resources or the cidaas APIs.
- Provider attribute `notifications_context_path`. Notification-srv URLs always use `notifications-srv`. Remove it from the `provider "cidaas"` block; 4.0.0 rejects unknown provider attributes.

### 3.5.20

#### Bug Fixes

- **`cidaas_registration_field`:** `field_definition.regex` is set to known null after apply when neither `regex` nor `regexes` is configured, so Terraform no longer rejects the apply result as unknown.
- **`cidaas_registration_field`:** Reordering uses a mutex and the live remote order instead of stale state, so concurrent `order` updates in one apply no longer race or produce inconsistent apply results ([4861](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/issues/4861)).
- **`cidaas_consent_version`:** Create retries while consent-management returns `400` / `30001` (`consent version not found`) until the parent consent is indexed.
- **`cidaas_social_provider`:** `userinfo_fields` is a set (order is not significant). Existing state is upgraded from list via schema version 1 so plan/refresh no longer fails to decode after the type change.

### 3.5.19

#### Enhancements

- **`cidaas_registration_field`:** Added optional **`field_definition.regexes`** — list of Go `regexp` (RE2) patterns merged with AND into one API **`fieldDefinition.regex`** via supported validation shapes (length, charset, contains, no_leading), not concatenation or lookaheads. Unknown/unmergable shapes fail closed. Mutually exclusive with **`regex`**. Per-rule ErrorKeys are not supported. Same **`min_length_msg`** / **`max_length_msg`** requirements as **`regex`** (TEXT/URL only). Plan computes the composed **`regex`** so updates do not hit “inconsistent result after apply”.

#### Bug Fixes

- **`cidaas_app`:** On read, empty list attributes cleared outside Terraform are now mapped to empty/null state correctly, preventing false drift ([4853](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/issues/4853)).
- **`cidaas_notification_template_type`:** Prevent a null value-conversion crash when destroying a template type whose plan is null ([4852](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/issues/4852)).
- **`cidaas_group_type`:** Filter null entries from **`allowed_roles`** and avoid a conversion crash when roles are referenced ([4893](https://gitlab.widas.de/cidaas-v2/service-management/cidaas-support/-/issues/4893)).

### 3.5.18

#### Enhancements

- **`cidaas_notification_service_setup`:** New resource to create/update/delete communication provider service setups via notification-srv. **`status`** is computed (manual service-desk verify; Terraform does not call verify). **`parent_service_setup_id`** is optional+computed (may be auto-filled when omitted). Changing **`service_id`** or **`communication_methods`** forces replacement. Update sends **`name`** / **`description`** only. Destroy treats remote **404** as success. Active setups cannot be deleted until deactivated outside Terraform. Scopes: `cidaas:service_setups_read`, `cidaas:service_setups_write`, `cidaas:service_setups_delete`.
- **`cidaas_notification_provider_config`:** New resource for provider credentials (`config_data` or write-only **`config_data_wo`** + **`config_data_wo_version`**; Terraform **≥ 1.11** for write-only). Wizard-shaped JSON (`commProvider`, `commMethod`, `schemaData`) is supported; the provider injects **`configData.id`** from **`service_setup_id`** when omitted. Create/update upsert via `POST /providerconfigs`. Destroy removes Terraform state only (no remote DELETE). Scopes: `cidaas:service_setups_read`, `cidaas:provider_config_write`.
- **`data.cidaas_notification_service_setup`:** New data source for a single setup by id (any status, including `in-progress`).
- **`data.cidaas_notification_service_setups`:** List returns **active** setups only (suitable for wiring `comm_setting_*` after verify).

### 3.5.17

#### Enhancements

- **`cidaas_app`:** Added optional **`require_pkce`** and **`disable_insecure_pkce_method`**. `require_pkce` enforces `code_challenge` on authz/PAR (AUTH10063 when missing). `disable_insecure_pkce_method` rejects insecure PKCE `plain` method and implicit plain default; only `S256` allowed (AUTH10048).
- **`cidaas_registration_field`:** Added **`field_definition.match_with`** and **`local_texts.match_with_msg`** for the system **`password_echo`** field (password confirmation). Maps to API `fieldDefinition.matchWith` and `localeTexts.matchWith`. Only allowed when **`field_key`** is **`password_echo`**; when **`match_with`** is set, every locale must include **`match_with_msg`**.

### 3.5.16

#### Enhancements

- **`cidaas_registration_field`:** **`order`** is now a writable optional attribute (previously read-only/computed only). When set, the provider positions the field via fieldsetup-srv: on **update**, **`PATCH /fieldsetup-srv/fields/order`** runs before upsert when **`order`** changes (upsert alone does not change order); on **create**, reorder runs after upsert when an explicit **`order`** differs from the API-assigned value. Omit **`order`** to leave position unchanged or accept the next available slot on create.
- **`cidaas_registration_field`:** **`local_texts.required_msg`** may be set when **`required`** is **`false`**, so translations can be pre-defined for fields marked required at the application level. Validation still requires **`required_msg`** in every **`local_texts`** block when **`required`** is **`true`**.

### 3.5.15

#### Enhancements

- **cidaas_social_provider, cidaas_custom_provider, cidaas_app:** Added Write-Only argument `client_secret_wo` (with companion `client_secret_wo_version`) as a secure alternative to `client_secret`. Values supplied via `client_secret_wo` are sent to cidaas on create and update but are not stored in plan or state; increment `client_secret_wo_version` to trigger an update. `client_secret` and `client_secret_wo` cannot be set together. On `cidaas_social_provider` and `cidaas_custom_provider`, `client_secret` is now Optional (one of `client_secret` or `client_secret_wo` is required). On `cidaas_app`, using `client_secret_wo` also disables cidaas server-side secret auto-generation — the value must be supplied by the user. Write-only arguments are supported in HashiCorp Terraform 1.11.0 and later.

### 3.5.14

#### Breaking changes

- **`cidaas_notifications_template_group`:** Removed **`copy_from_group_id`** and **`copy_locale_mappings`**. Locale copy and per-locale template deletion are handled by **`cidaas_notifications_template_group_locale`**. Group create no longer sends API `copy` (notification-srv may still seed locales from `default` per server rules).

**Upgrade steps:**

1. Remove **`copy_from_group_id`** and **`copy_locale_mappings`** from every `cidaas_notifications_template_group` block.
2. Add one **`cidaas_notifications_template_group_locale`** per locale (see [v3 to v4 migration guide](docs/guides/v3-to-v4-migration.md) and resource docs for `cidaas_notifications_template_group_locale`).
3. Set **`tg_type`** to match usage: **`cidaas`** for platform groups; **`developer`** for groups used with **`cidaas_notification_template`** / custom template types; **`reminder`** for reminder groups.
4. If templates already exist, **import** locale resources: `terraform import cidaas_notifications_template_group_locale.<name> <group_id>/<locale>`.

#### Enhancements

- **`cidaas_notifications_template_group_locale`:** New resource. **Create** copies one locale (`PUT` with `copy.locale[]`); **Read** checks `GET …/templatefilters`; **Destroy** bulk-deletes templates for that locale (blocked when `locale` equals the group's **`default_locale`** until you change **`default_locale`** on the group). **Import** id: `{group_id}/{locale}`. Extra API locales without a locale resource are not auto-removed.
### 3.5.13

#### Enhancements

- **cidaas_app:** Optional `allowed_native_clients` (set of client IDs) for the session transfer flow: web clients can list native app `client_id` values whose STTs are accepted. Maps to API field `allowed_native_clients` on `apps-srv/clients`.
- **All managed resources:** On refresh, if the remote object was deleted outside Terraform (e.g. HTTP **404** or equivalent not-found from the API), **Read** now removes the instance from state instead of failing the plan. The next apply can recreate the resource. Data sources are unchanged (they still error when the lookup fails).

### 3.5.12

#### Enhancements

- **cidaas_app:** Optional `allowed_native_clients` (set of client IDs) for the session transfer flow: web clients can list native app `client_id` values whose STTs are accepted. Maps to API field `allowed_native_clients` on `apps-srv/clients`.
- **All managed resources:** On refresh, if the remote object was deleted outside Terraform (e.g. HTTP **404** or equivalent not-found from the API), **Read** now removes the instance from state instead of failing the plan. The next apply can recreate the resource. Data sources are unchanged (they still error when the lookup fails).


### 3.5.11

#### Breaking changes

- **cidaas_notifications_template_group:** Removed the `enabled` argument; notification-srv template groups do not expose this field. Remove `enabled` from configuration if present.

### 3.5.10

#### Bug Fixes

- **cidaas_template:** `locale` validation now allows canonical BCP47 tags (e.g. `en-US`, `de-DE`, or language-only `en`) instead of an all-lowercase allow list, so region casing matches BCP47 and values such as `de-DE` are accepted. Import uses the same allow list. Update configurations that used all-lowercase locales (e.g. `en-us` → `en-US`).

### 3.5.9

#### Enhancements

- **cidaas_security_settings:** New resource for tenant fraud-detection settings via `fraud-detection-srv/settings` (HTTP **PATCH** for create/update, **GET** for read). It supports **`blocking_setting`**, **`repeated_login_blocking_mechanism`**, and **`rule_configuration`** with **`repeated_login_blocking_mechanism_enabled`** only. **Destroy** removes the resource from Terraform state only and does not reset remote settings. Other API fields under `ruleConfiguration`, `cspBotDetection`, and `repeatedFailedLoginAttempts` are not exposed on this resource.
- **OAuth scopes:** Managing this resource requires **`cidaas:fds_settings_read`** and **`cidaas:fds_settings_write`** on the Terraform client.
- **State merge:** After read/apply, state is merged with configuration so partial `.tf` matches apply/read (avoids “inconsistent result after apply” when the API returns more fields than configured). **PATCH** response handling and list **null** vs empty-set behavior are aligned with the API.
- **HTTP client:** **PATCH** responses with status **200** or **204** are treated as success.

### 3.5.8

#### Enhancements

- **cidaas_app:** Optional `hints` set under `group_role_restriction` for group verification response shaping. Allowed values: `groupIds`, `rolesOfGroup`, `allowedGroups` (API field `hints`). The sample module variable type includes optional `hints`.

#### Bug Fixes

- **Scope client:** `Get` and `Delete` no longer normalize scope keys to lowercase; the query parameter and path segment match the scope key passed in, so mixed- or upper-case canonical keys from cidaas are addressed correctly (see framework issue #1856).

### 3.5.7

#### Enhancements

- **Documentation:** Documented notification-srv vs legacy templates-srv (see [v3 to v4 migration guide](docs/guides/v3-to-v4-migration.md) and notification resource docs). Historical note: a dedicated `notification_srv` guide was later folded into the main guides.
- **Examples:** Added examples for `cidaas_notification_template`, `cidaas_notifications_template_group`, `data.cidaas_notification_templates`, and `data.cidaas_notification_template_groups`; refreshed `cidaas_notification_template_type` examples to use lowercase `communication_methods` / `msg_formats` aligned with notification-srv JSON.
- **Registry docs:** Regenerated provider documentation (`go generate ./...`) including notification-srv resources and datasources; provider index template example provider version set to **3.5.7**.

#### Bug Fixes

- **Registration field:** Computed `base_data_type` is no longer unknown after apply for GROUPING fields when the API returns no base type; the provider sets empty string with fallbacks so state is always known.
- **App – `allow_guest_login_groups`:** `group_type` is now populated in state from the API.
- **App – MFA:** `time_interval_in_seconds` is stored as null when the API returns 0 or omits it, reducing plan drift.
- **`cidaas_notification_template_type`:** Sends a default **`owner`** of `client` on create/update when unset; **`communication_methods`** accept case-insensitive values matching notification-srv (`email`, `sms`, `ivr`, `push`) with **`ModifyPlan`** and state normalization to lowercase to avoid inconsistent plan/apply and API validation errors.

#### CI

- Added `.ci/lint/configs/golang/.golangci-standard.yml` so the shared GitLab lint template resolves the config.
- Fixed the lint:diff job in the pipeline.

### 3.5.6

#### Enhancements

- **Registration field data source:** The `cidaas_registration_field` data source now exposes the `enabled` attribute from the fieldsetup API, so you can filter and read whether each field is enabled.
- **Registration field resource:** Added support for remote field settings (GROUPING type) with `RemoteFieldSettings`, `ApiClientSetup`, `APIAccessSetup`, and auth detail types (APIKEY, TOTP, BASIC_AUTH, OAuth2). `RemoteSettings` is now part of `RegistrationFieldConfig`.

#### Bug Fixes

- **Registration field:** Removed the `is_group` attribute from the registration field data source and resource; it is no longer part of the fieldsetup/API contract.
- **Registration field / LocaleText:** The `Language` field has been removed from `LocaleText` and is no longer sent in registration field API payloads or set in the provider, aligning with the current cidaas backend.
- **Tests:** Updated test cases for registration fields and hosted page to match current API and schema behavior.

### 3.5.5

#### Enhancements

- **Registration field data source:** The list endpoint for registration fields now uses `fieldsetup-srv/graph/fields` instead of `registration-setup-srv/fields/list`, aligning with the current cidaas API.
- **Notification template type:** The cidaas client now exposes the template type service, enabling the `cidaas_notification_template_type` resource to manage template types via the provider.
- **Documentation:** Migration notes for classic `cidaas_template` / `cidaas_template_group` vs `cidaas_notification_template_type` live in the [v3 to v4 migration guide](docs/guides/v3-to-v4-migration.md) and notification resource docs.

#### Bug Fixes

- **Template type helper:** Corrected handling of `NewHTTPClient` return values (client and error) and updated all `MakeRequest` calls to pass `context.Context` as the first argument.
- **Hosted page:** Removed the `content` attribute from the `cidaas_hosted_page` resource and from the hosted page API payload. This attribute is no longer supported by the cidaas backend; existing configurations that set `content` should remove it to avoid schema errors.

#### Upgrade notes (3.5.4 → 3.5.5)

- If you use `cidaas_hosted_page` with a `content` attribute, remove that attribute from your configuration before upgrading. The provider schema no longer accepts `content`; after removing it, run `terraform plan` to confirm no other changes.

### 3.5.4

### Enhancements

- Added `group_type` attribute to the `group_role_restriction` in cidaas app resource.

### 3.5.3

### Enhancements

- Enhanced logging and error handling across all resources and data sources

### 3.5.2

### Enhancements

- Added `oauth_standard` attribute to the `cidaas_app` resource, allowing selection of the OAuth standard version between `OAuth2.0` and `OAuth2.1`.

### 3.5.1

### Bug Fixes

- Fixed issue where `redirect_uris`, `allowed_logout_urls`, and `grant_types` fields were not being properly set during resource import based on client type requirements.
- Changed `order` attribute from optional to computed-only as it is now automatically managed by the backend service and cannot be set or updated from the client side.
- vulnerability fix

### Security
- Upgraded Go toolchain from 1.21.0 to 1.24.4 for provider build to fix known standard library vulnerabilities

### 3.5.0
- Added context support for proper HTTP request cancellation and timeout handling
- Enhanced resource `cidaas_app` import to include all schema fields
- Added support for new fields in `cidaas_custom_provider` resource: `groups`, `pkce`, `auth_type`, `apikey_details`, `totp_details`, `cidaas_auth_details`

### 3.4.9

### Bug Fixes

- Added `is_group_login_selection_enabled` flag to the `cidaas_app` resource that removed earlier in v3.4.7, allowing to enable or disable group login selection

### 3.4.8

### Enhancements & Bug Fixes

- Added `enabled` flag to the `cidaas_template` resource, allowing to activate or deactivate a template
- Added support for custom values in `allow_login_with` attribute in `cidaas_app` resource
- Fixed handling of null set/list attributes in `cidaas_app` resource by sending empty arrays in API requests

### 3.4.7

### Enhancements & Bug Fixes

- Unsupported attributes removed from the `cidaas_app` resource schema. The following attributes were removed:

  - always_ask_mfa
  - editable
  - email_verification_required
  - enable_classical_provider
  - fds_enabled
  - is_group_login_selection_enabled
  - mobile_number_verification_required

- Fix provided for the issue in the `cidaas_webhook` resource where `placeholder` attribute was incorrectly rejecting valid values containing dashes (e.g. `test-apikey-placeholder`). It now correctly accepts placeholders using lowercase alphabets and dashes as intended.

- The attribute `group_type` is optional now in the `cidaas_user_groups` resource.

### 3.4.6

#### Enhancements

- The `cidaas_app` resource has been enhanced to behave more accurately based on the `client_type` attribute. With this update, Terraform configurations must now explicitly define values for all relevant attributes, as they are no longer treated as computed or automatically assigned defaults by the provider during resource creation.
For example, the `enabled` attribute was previously defaulted to `true` by the provider when creating an application. With this change, if you do not specify `enabled` in your configuration, the provider will omit it from the API request allowing the server to apply its own default behavior instead.
This ensures a more predictable and transparent configuration experience, aligning the provider behavior more closely with user intent and server-side defaults.

### 3.4.5

#### Bug Fixes

- The attribute `hosted_pages` in the resource `cidaas_hosted_page` has been updated to use an unordered list. This change resolves the issue where Terraform would incorrectly detect changes in the `hosted_pages` attribute, even when there were no actual modifications to the list, apart from reordering.

### 3.4.4

#### Bug Fixes

- Reduced plan time validation from resource `cidaas_template`.

### 3.4.3

#### Enhancements
- The `regex` field has been introduced in `field_definition` for the `cidaas_registration_field` resource (starting from cidaas version 3.101.5).
- This change **replaces** the `max_length` and `min_length` attributes **for `TEXT` and `URL` data types**.
- Instead of relying on fixed length constraints, validation for these field types will now be handled using **regular expressions (`regex`)**, providing more flexibility.

#### **Example of new regex-based validation**
```python
field_definition = {
    regex = "^(https?:\/\/)?([\da-z.-]+)\.([a-z.]{2,6})([\/\w .-]*)*\/?$"
}
```
#### Bug Fixes

- Fixed state consistency issues in resource `cidaas_template` and `cidaas_template_group`.

### 3.4.2

#### Bugfix

- The`cidaas_password_policy` resource has been updated to support the enhanced password policy introduced in cidaas version 3.100.x

### 3.4.1

#### Bugfix

- Attribute `scope_display_label` in resource **cidaas_custom_provider** marked optional. This fixes the state inconsistency issue when `scope_display_label` set to empty string.

### 3.4.0

#### Bugfix

- Resource **cidaas_social_provide** bug fix where empty `required_claims` and `optional_claims` provider plan error.
- Fixed the issue in **cidaas_app** resource  where the custom provider was not updated to an empty state after being removed from the config.


### 3.3.9

#### Enhancement

- Schema of the attribute `userinfo_fields` in resource **cidaas_custom_provider** changed to match cidaas api to suppoort external field key and default value.
- Attributses `amr_config` and `userinfo_source` are supported now in resource **cidaas_custom_provider**.

### 3.3.8

#### Bugfix

- Fixed issue where empty `consent_refs` array was being omitted from API requests causing state inconsistency

### 3.3.7

#### Enhancements

- Attribute basic_settings no longer supported in resource cidaas_app.

### 3.3.6

#### Enhancements

- Extend custom provider resource to support custom provider new api contract.

### 3.3.5

#### Enhancements

- Extend custom provider resource to support custom provider new api contract.

### 3.3.4

#### Enhancements

- Attribute `accept_roles_in_the_registration` added to the resource cidaas_app.

### 3.3.3

#### Enhancements

- `match_condition` and `filters` attributes in `group_role_restriction`(cidaas_app) are now required if `group_role_restriction` is declared in the configuration. This helps prevent misconfiguration.
- cidaas_app import now ignore empty `group_role_restriction` objects in the api response fixing schema mismarch issue.

### 3.3.2

#### Enhancements

- Enhanced validation on attributes processing_type and usage_type in resource cidaas_template

### 3.3.1

#### Enhanced Locale Support

The provider now includes additional locales `de-BE`, `id`, `zh-Hans` and `zh-Hant`.

### 3.3.0

#### Removed common_configs from resource app

The attribute `common_configs` is removed from the resource cidaas_app as we introduce [terraform-cidaas-app](https://github.com/cidaas/terraform-cidaas-app) module.

### 3.2.0

#### Addition of datasources

This release includes the following datasources:

- cidaas_consent
- cidaas_custom_provider
- cidaas_group_type
- cidaas_registration_field
- cidaas_role
- cidaas_scope_group
- cidaas_scope
- cidaas_social_provider
- cidaas_system_template_option

#### Additional attribute support in resource cidaas_app

The following attributes are added to the resource `cidaas_app`:

- require_auth_time
- enable_login_spi
- backchannel_logout_session_required
- suggest_verification_methods
- group_role_restriction
- basic_settings

#### Bug Fix

- Fixed the issue **Consent Not Found** when the name of the consent resource is in uppercase during update & destroy

### 3.1.2

#### Enhancements

- **Multiple Password Policy Support:** Password Policy resource changed to support multiple policies

### 3.1.1

#### Enhancements

- **Locale Support for Template Resource:** Added support for the **rm** & **rm-CH** language code in the template resource.

### 3.1.0

This release includes the below new resources

- cidaas_social_provider
- cidaas_password_policy
- cidaas_consent_group
- cidaas_consent
- cidaas_consent_version

Please find the readme [here](https://github.com/Cidaas/terraform-provider-cidaas/blob/v3.1.0/README.md) to explore more on the new resources.

### 3.0.5

#### Bug Fix

- password_policy_ref empty string or null values can be passed as "" when configured.
- Addressed the issue where computed attributes group_selection, login_spi & mobile_settings are not known after terraform apply, a default value {} is assigned to them.

### 3.0.4

#### Bug Fix

- **custom provider schema fix:** The issue with the sub attribute not aligning with the schema of the custom provider has been resolved.
- **app schema fix**: The app resource's list nested attributes are now updated to align with the cidaas API response.

### 3.0.3

#### Enhancements

- **Enhanced State Management:** Fixed state inconsistencies for attributes computed by cidaas APIs due to dependencies or API support changes.

### 3.0.2

#### Enhancements

- **Validation Update:** `group_id` is now required when `is_system_template=true` in resource cidaas_template.

#### Fixes

- **Validation Removed:** Removed the validation that checked the availability of template group by `group_id` in cidaas before creating a template as the api sometimes may fail to fetch the template group immediately after its creation.

### 3.0.1

#### Removed

- **URL Validation**: Removed strict URL validation that enforced URLs to start with `https://`.

### 3.0.0

This new release is based on Terraform Plugin Framework and is designed to be mostly backwards compatible with existing implementations. It offers several benefits including enhanced performance, improved debugging capabilities and streamlined development processes. Specific advantages include:

- **Simplified Resource Management**: More straightforward management through enhanced schemas.
- **Improved Error Handling**: Error handling has been revamped. Errors now includes suggestions that should assist you to manage your resources.
- **Enhanced Performance**: Custom plan-time validations across all the resources that helps faster plugin operations and dynamic provider configurations in resource app.

Despite these improvements, some breaking changes are present. Users need to be aware of the following modifications:

- **Schema Changes**: The new release includes changes in some of the existing schemas. Review and update schema definitions to align with the new structure.
- **Change in Import Statement**: The import statement of resource cidaas_template has been changed.
- **Resource Name Update**: The resource name of cidaas_user_group_category and cidaas_registration_page_field changed.

#### Additions

- A new resource `cidaas_template_group` has been added to support template groups,which are required for creating system templates.
- **SYSTEM** templates can now be created using the provider. Refer to the template section in the documentation for more details.
- Added support for internationalization in `cidaas_registration_field` and `cidaas_scope` with multi-language capabilities.
- `cidaas_registration_field` now supports all the datatypes that cidaas supports.

### 2.5.8

#### Additions

- resource cidaas_registration_page_field schema update to toggle `overwrite_with_null_value_from_social_provider` in SYSTEM fields.

### 2.5.7

#### Additions

- app_resource schema update to support `is_provider_visible` in customProviders, socialProviders & adProviders.

### 2.5.6

#### Additions

- `application_meta_data` added to support custom fields in cidaas_app resource.

- Validations added to prevent users from updating the locale and template_type of an existing `cidaas_template` state. This ensures data integrity and consistency.

- Enhanced error messages when users provide an incorrect locale,

- Updated the format of the `cidaas_template` ID from `templateKey_templateType` to `templateKey_templateType_locale`. Added validation checks for incorrect format types.

#### Bug Fixes

- Resolved the issue causing the error message `failed to unmarshal JSON body, EOF` during template deletion.

### 2.5.5

#### Bug Fixes

- Fixed the issue **subject can not be empty for template_key EMAIL** even though subject is available in the terraform config file

- app_key marked sensitive

- README updated with the instructions to guide Windows users to set env variables and scopes required for templates are added

### 2.5.4

#### Bug Fixes

- Fix added to address the issue where updating an existing cidaas_app without the `client_id` attribute throws error **client id is missing**.

- Improved error handling in terraform cidaas_app destroy. This solves the issue **invalid memory address or nil pointer dereference** while deleting client in cidaas.

[4.0.0]: https://gitlab.widas.de/cidaas-management/terraform/-/compare/v3.5.20...v4.0.0
