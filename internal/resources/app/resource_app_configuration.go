// Package app implements cidaas_app_configuration and deprecated cidaas_app resources.
package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &appConfigurationResource{}
	_ resource.ResourceWithConfigure      = &appConfigurationResource{}
	_ resource.ResourceWithImportState    = &appConfigurationResource{}
	_ resource.ResourceWithValidateConfig = &appConfigurationResource{}
	_ resource.ResourceWithModifyPlan     = &appConfigurationResource{}
	_ resource.ResourceWithMoveState      = &appConfigurationResource{}

	clientTypeValues = []string{
		"NON_INTERACTIVE",
		"SINGLE_PAGE",
		"REGULAR_WEB",
		"NATIVE",
		"MOBILE",
		"DESKTOP",
		"IOS",
		"ANDROID",
		"WINDOWS_MOBILE",
		"DEVICE",
		"THIRD_PARTY",
		"SAML_SP",
		"HYBRID_APP",
	}
)

type appConfigurationResource struct {
	client *client.Client
}

// NewAppConfigurationResource returns the cidaas_app_configuration resource implementation.
func NewAppConfigurationResource() resource.Resource {
	return &appConfigurationResource{}
}

// Metadata sets the resource type name to cidaas_app_configuration.
func (r *appConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app_configuration"
}

// Schema defines the Terraform schema for cidaas_app_configuration.
func (r *appConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages appv3 application configuration on cidaas v4 (Trustdesk) via `app-srv/apps`. " +
			"Extdep content (user setup, hosted pages, verification) is referenced by ID only.\n\n" +
			"Requires OAuth scopes `cidaas:apps_read`, `cidaas:apps_write`, `cidaas:apps_delete`.\n\n" +
			"Only the attributes set in the configuration are changed on update. An attribute or nested sub-attribute that is omitted keeps its current value on the app (e.g. set in the Admin UI): `grant_types`, `response_types`, `redirect_uris`, `scopes.default_scopes`, `token_lifetimes`, `authentication_setup`, `hosted_pages_layout_id`, `user_setup_id`, `client_auth_config`, `enabled`, `identity_providers` (incl. `webfinger`), `additional_access_token_payload`, `client_display_name`, `application_meta_data`, `application_type`, `jwe_enabled`, `authorization_details_types`, `oidc_client_metadata`, `opt_client_settings`, `par_config`, `dpop_config`, `ciba_config`, `deep_link_config`, `native_to_web_sso_settings` and `ownership_details.contacts`. Removing an attribute from the configuration therefore does not clear it; set `[]` (lists), `\"\"` (strings) or `{}` (maps) to clear it.\n\n" +
			"Configurations that app-srv would reject are reported at plan time: on create, `redirect_uris.redirect_uris` (interactive types), `client_auth_config.token_endpoint_auth_method` (interactive types), `grant_types` / `response_types` (SINGLE_PAGE, NON_INTERACTIVE, DEVICE, SAML_SP) must be set; values are checked against the client_type rules (e.g. SINGLE_PAGE needs `authorization_code` and `code`).",
		Attributes: map[string]schema.Attribute{
			"client_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "OAuth client ID. Auto-generated when omitted on create. Import key.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"client_name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Unique application name.",
			},
			"client_display_name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Name shown to users on the login and consent pages. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update; set `\"\"` to clear it.",
				PlanModifiers: []planmodifier.String{
					useSettingsState{},
				},
			},
			"oauth_standard": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "OAuth standard of the app: `OAuth2.0` or `OAuth2.1`. When omitted on create, cidaas uses " +
					"`OAuth2.1` for interactive client types. OAuth 2.1 forbids the `implicit` and `password` grant types and the " +
					"`token` response type and requires exact redirect URI matches. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update.",
				Validators: []validator.String{
					stringvalidator.OneOf("OAuth2.0", "OAuth2.1"),
				},
				PlanModifiers: []planmodifier.String{
					useSettingsState{},
				},
			},
			"client_secret": schema.StringAttribute{
				Optional:  true,
				Computed:  true,
				Sensitive: true,
				MarkdownDescription: "Current client secret of a confidential client (`client_auth_config.token_endpoint_auth_method` " +
					"`client_secret_basic`, `client_secret_post` or `client_secret_jwt`, the default). Null for public clients (`none`). " +
					"When omitted, cidaas generates the secret on create, or when an existing app is switched to one of these methods. " +
					"Set it to use your own secret, e.g. to keep the secret of a migrated client; this needs app-srv v2.14.0 or later " +
					"(older versions fail the create and the app is deleted again). Your own secret is only applied on create: " +
					"app-srv can't change a secret on update, so a different value on an existing app fails at plan time. Rotate secrets " +
					"in the Admin UI or via the app-srv secrets API; the next refresh picks up the new value, then update or remove " +
					"`client_secret` in the configuration. Stored in the Terraform state.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					clientSecretPlanModifier{},
				},
			},
			"client_secrets": schema.ListNestedAttribute{
				Computed:  true,
				Sensitive: true,
				MarkdownDescription: "All client secrets of the app (at most two: the retiring and the current secret during rotation). " +
					"`client_secret` is the newest of them that hasn't expired (by `client_secret_issued_at`). Read-only.",
				PlanModifiers: []planmodifier.List{
					clientSecretsPlanModifier{},
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"secret_id":                schema.StringAttribute{Computed: true, MarkdownDescription: "Server-generated secret ID."},
						"client_secret":            schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Secret value."},
						"client_secret_issued_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "Issue time (RFC 3339)."},
						"client_secret_expires_at": schema.StringAttribute{Computed: true, MarkdownDescription: "Expiry time (RFC 3339); null when the secret does not expire."},
					},
				},
			},
			"client_type": schema.StringAttribute{
				Required: true,
				Validators: []validator.String{
					stringvalidator.OneOf(clientTypeValues...),
				},
			},
			"owner": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Application owner. Always `client` for Trustdesk customer apps (set automatically on create/update).",
				// Server-stable computed values keep their state in the plan. Without this, an omitted
				// Optional+Computed nested attribute kept from state (identity_providers) makes the
				// framework mark them unknown and every plan shows a spurious update.
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"enabled": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				// Not a schema Default: an app disabled in the Admin UI must stay disabled when the
				// configuration does not set `enabled`. New apps still default to true.
				PlanModifiers: []planmodifier.Bool{
					useSettingsState{},
					boolTrueWhenUnknown{},
				},
				MarkdownDescription: "Whether the app is enabled. Defaults to `true` on create. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update.",
			},
			"pkce": schema.SingleNestedAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{useSettingsState{}},
				MarkdownDescription: "Nested PKCE object sent to and read from app-srv (`pkce`). " +
					"Replaces the former top-level `require_pkce` / `disable_insecure_pkce_method` bools on this resource. " +
					"`code_challenge_method = [\"S256\"]` rejects insecure `plain` (AUTH10048); " +
					"`[\"S256\", \"PLAIN\"]` allows both methods. When omitted, the value on the app is kept (app-srv v2.14.0+ " +
					"enables PKCE with S256 on create for public OAuth 2.1 clients).",
				Attributes: map[string]schema.Attribute{
					"require_pkce": schema.BoolAttribute{
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "When `true`, clients must send `code_challenge` on `/authz-srv/authz` and PAR " +
							"(AUTH10063 when missing). Recommended for public clients (SPA, mobile).",
					},
					"code_challenge_method": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
						MarkdownDescription: "Allowed PKCE code challenge methods (RFC 7636). " +
							"`[\"S256\"]` rejects `plain` and the implicit plain default (AUTH10048). " +
							"`[\"S256\", \"PLAIN\"]` allows both. Allowed values: `S256`, `PLAIN`.",
						Validators: []validator.List{
							listvalidator.ValueStringsAre(stringvalidator.OneOf("S256", "PLAIN")),
						},
					},
				},
			},
			"grant_types": schema.ListAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Grant types. When omitted, app-srv v2.14.0+ sets its default on create (e.g. `authorization_code`, `client_credentials` for NON_INTERACTIVE) and the current value is kept on update.",
				PlanModifiers:       []planmodifier.List{useSettingsState{}},
			},
			"response_types": schema.ListAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Response types. When omitted, app-srv v2.14.0+ sets its default on create (`code` for interactive apps, none for NON_INTERACTIVE) and the current value is kept on update.",
				PlanModifiers:       []planmodifier.List{useSettingsState{}},
			},
			"redirect_uris": schema.SingleNestedAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{useSettingsState{}},
				Attributes: map[string]schema.Attribute{
					"redirect_uris": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
					},
					"allowed_logout_urls": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
					},
					"post_logout_redirect_uris": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
					},
					"allowed_web_origins": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
					},
				},
			},
			"scopes": schema.SingleNestedAttribute{
				Required: true,
				Attributes: map[string]schema.Attribute{
					"allowed_scopes": schema.ListAttribute{
						Required:    true,
						ElementType: types.StringType,
						Validators: []validator.List{
							listvalidator.SizeAtLeast(1),
						},
					},
					"default_scopes": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
					},
				},
			},
			"token_lifetimes": schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Token lifetimes. app-srv v2.14.0+ fills unset values with its defaults on create; " +
					"values not set here keep their current value on update.",
				PlanModifiers: []planmodifier.Object{useSettingsState{}},
				Attributes: map[string]schema.Attribute{
					"token_lifetime_in_seconds":         schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{useSettingsState{}}},
					"refresh_token_lifetime_in_seconds": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{useSettingsState{}}},
					"id_token_lifetime_in_seconds":      schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{useSettingsState{}}},
					"code_lifetime_in_seconds":          schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{useSettingsState{}}},
					"default_max_age":                   schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{useSettingsState{}}},
				},
			},
			"authentication_setup": schema.SingleNestedAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{useSettingsState{}},
				MarkdownDescription: "Per-app authentication setup on Trustdesk (v4). Set these flags on the app via Terraform; " +
					"tenant Default Authentication Setup is not managed by this provider. app-srv v2.14.0+ fills unset flags " +
					"from the tenant defaults on create; flags not set here keep their current value on update. " +
					"`login_spi` is app-only. Tenant-only flags such as `net_id` are not exposed here. Requires scopes `cidaas:apps_read` / `cidaas:apps_write`.",
				Attributes: map[string]schema.Attribute{
					"verification_options_id":          schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{useSettingsState{}}},
					"group_selection_id":               schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{useSettingsState{}}},
					"group_verification_request_id":    schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{useSettingsState{}}},
					"template_group_id":                schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{useSettingsState{}}},
					"allow_guest_login":                schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{useSettingsState{}}},
					"is_remember_me_selected":          schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{useSettingsState{}}},
					"admin_client":                     schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{useSettingsState{}}},
					"is_login_success_page_enabled":    schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{useSettingsState{}}},
					"is_register_success_page_enabled": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{useSettingsState{}}},
					"auto_login_after_register": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "Automatically log the user in after registration.",
					},
					"register_with_login_information": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "Allow registration using login information.",
					},
					"enable_password_less_auth": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "Enable passwordless authentication methods (magic link / OTP).",
					},
					"allow_user_level_multi_provider": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "Allow users to link multiple identity providers.",
					},
					"social_business_ids": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
						MarkdownDescription: "Enable social business IDs.",
					},
					"login_spi": schema.SingleNestedAttribute{
						Optional:            true,
						Computed:            true,
						PlanModifiers:       []planmodifier.Object{useSettingsState{}},
						MarkdownDescription: "Optional login SPI configuration for this app.",
						Attributes: map[string]schema.Attribute{
							"enable_login_spi": schema.BoolAttribute{
								Optional:            true,
								Computed:            true,
								PlanModifiers:       []planmodifier.Bool{useSettingsState{}},
								MarkdownDescription: "Enable login SPI for this app.",
							},
							"oauth_client_id": schema.StringAttribute{
								Optional:            true,
								Computed:            true,
								PlanModifiers:       []planmodifier.String{useSettingsState{}},
								MarkdownDescription: "OAuth client ID used by the login SPI.",
							},
							"spi_url": schema.StringAttribute{
								Optional:            true,
								Computed:            true,
								PlanModifiers:       []planmodifier.String{useSettingsState{}},
								MarkdownDescription: "Login SPI endpoint URL.",
							},
						},
					},
					"allow_guest_login_groups": specSchemaAttribute(guestLoginGroupsField),
				},
			},
			"hosted_pages_layout_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{useSettingsState{}},
				MarkdownDescription: "Reference to `cidaas_hosted_page_layout`. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update; set `\"\"` to clear it.",
			},
			"user_setup_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{useSettingsState{}},
				MarkdownDescription: "Reference to `cidaas_user_setup`. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update; set `\"\"` to clear it.",
			},
			"ownership_details": schema.SingleNestedAttribute{
				Required: true,
				Attributes: map[string]schema.Attribute{
					"company_name":    schema.StringAttribute{Required: true},
					"company_address": schema.StringAttribute{Required: true},
					"company_website": schema.StringAttribute{Required: true},
					"description": schema.StringAttribute{
						Optional: true,
						Computed: true,
						MarkdownDescription: "Description of the application (the `description` of the deprecated `cidaas_app`). " +
							"When omitted, the current value on the app (e.g. set in the Admin UI) is kept on update.",
						PlanModifiers: []planmodifier.String{
							useSettingsState{},
						},
					},
					"contacts": schema.ListAttribute{
						Optional:      true,
						Computed:      true,
						ElementType:   types.StringType,
						PlanModifiers: []planmodifier.List{useSettingsState{}},
						MarkdownDescription: "Contact e-mail addresses of the app owner (`contacts` of the deprecated `cidaas_app`). " +
							"When omitted, the current value on the app is kept on update; set `[]` to clear it.",
					},
				},
			},
			"client_auth_config": schema.SingleNestedAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{useSettingsState{}},
				MarkdownDescription: "Client authentication at the token endpoint. Required on create for interactive client types. " +
					"When omitted, the current value on the app is kept on update.",
				Attributes: map[string]schema.Attribute{
					"token_endpoint_auth_method": schema.StringAttribute{
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.String{useSettingsState{}},
						MarkdownDescription: "OAuth token endpoint auth method. For `client_secret_basic`, `client_secret_post` and " +
							"`client_secret_jwt`, or when omitted (app-srv v2.14.0+ stores `client_secret_basic`, `none` for some client types), cidaas " +
							"generates a client secret on create, exposed as `client_secret` / `client_secrets`. Use `none` for public " +
							"clients (no secret; required for `SAML_SP`). `private_key_jwt` and `self_signed_tls_client_auth` need " +
							"`jwks_uri` or `jwks`, and `tls_client_auth` needs `mtls.identifier`. " +
							"Switching an app to `none` deletes its existing client secrets before the update and shows a warning with the number removed, " +
							"because app-srv rejects a public client that still has client secrets. " +
							"When omitted, the value on the app is kept (app-srv v2.14.0+ sets a default on create).",
						Validators: []validator.String{
							stringvalidator.OneOf("none", "client_secret_basic", "client_secret_post", "client_secret_jwt",
								"private_key_jwt", "tls_client_auth", "self_signed_tls_client_auth"),
						},
					},
					"token_endpoint_auth_signing_alg": specSchemaAttribute(clientAuthKeySpec[0]),
					"jwks_uri":                        specSchemaAttribute(clientAuthKeySpec[1]),
					"jwks":                            specSchemaAttribute(clientAuthKeySpec[2]),
					"mtls":                            specSchemaAttribute(clientAuthKeySpec[3]),
				},
			},
			"identity_providers": schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Identity providers users can log in with on this app (app-srv `identity_providers`). " +
					"Replaces `social_providers` / `custom_providers` / `saml_providers` / `ad_providers` of the deprecated `cidaas_app`. " +
					"When omitted, the providers and `webfinger` currently on the app (e.g. set in the Admin UI) are kept on update; " +
					"set `providers = []` to detach all providers. netID settings are never changed by this resource.",
				PlanModifiers: []planmodifier.Object{
					useSettingsState{},
				},
				Attributes: map[string]schema.Attribute{
					"providers": schema.ListNestedAttribute{
						Required:            true,
						MarkdownDescription: "Providers linked to the app. Each `provider_id` may appear only once. Set `[]` to detach all providers.",
						Validators: []validator.List{
							uniqueProviderIDsValidator{},
						},
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"provider_id": schema.StringAttribute{
									Required:            true,
									MarkdownDescription: "ID of the provider, e.g. `cidaas_federation_provider.<name>.id`.",
								},
								"is_provider_visible": schema.BoolAttribute{
									Optional: true,
									Computed: true,
									// Not a schema Default: the framework applies nested defaults even when
									// identity_providers is omitted (kept from state), which would flip a
									// provider hidden in the Admin UI back to visible in the plan.
									PlanModifiers: []planmodifier.Bool{
										boolTrueWhenUnknown{},
									},
									MarkdownDescription: "Show the provider on the login page. Defaults to `true`. Setting to `false` is not recommended without configuring `webfinger`.",
								},
							},
						},
					},
					"webfinger": schema.StringAttribute{
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.String{useSettingsState{}},
						MarkdownDescription: "Email-based provider routing. One of `domain_based_redirection`, `user_and_domain_based_redirection`, `no_redirection`. " +
							"Recommended when any provider has `is_provider_visible = false`. When omitted, the current value on the app is kept; set `\"\"` to clear it.",
						Validators: []validator.String{
							stringvalidator.OneOf("", "domain_based_redirection", "user_and_domain_based_redirection", "no_redirection"),
						},
					},
				},
			},
			"additional_access_token_payload": schema.SetAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				MarkdownDescription: "User attributes added as extra claims to the access token " +
					"(\"Additional Access Token Payload\" in the Admin UI), e.g. `[\"email\", \"roles\"]`. " +
					"Not allowed for `SAML_SP` apps. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update; set `[]` to clear it.",
				PlanModifiers: []planmodifier.Set{
					useSettingsState{},
				},
			},
			"application_meta_data": schema.MapAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				MarkdownDescription: "Free-form string metadata of the app. When omitted, the current value on the app " +
					"(e.g. set in the Admin UI) is kept on update; set `{}` to clear it. Non-string entries written by cidaas " +
					"(e.g. `rfc7591` from dynamic client registration) are not shown and are never changed by this resource.",
				PlanModifiers: []planmodifier.Map{
					useSettingsState{},
				},
			},
			"application_type": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{useSettingsState{}},
				Validators:          []validator.String{stringvalidator.OneOf("WEB", "NATIVE")},
				MarkdownDescription: "OIDC application type: `WEB` or `NATIVE`. When omitted, the current value on the app is kept.",
			},
			"jwe_enabled": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{useSettingsState{}},
				MarkdownDescription: "Encrypt ID tokens / responses for this app (JWE). Needs the app's public keys: " +
					"`client_auth_config.jwks_uri` or `client_auth_config.jwks`. Not allowed for `SAML_SP`. " +
					"When omitted, the current value on the app is kept.",
			},
			"authorization_details_types": schema.SetAttribute{
				Optional:      true,
				Computed:      true,
				ElementType:   types.StringType,
				PlanModifiers: []planmodifier.Set{useSettingsState{}},
				MarkdownDescription: "Rich authorization request (RFC 9396) `authorization_details` types the app may request. " +
					"They must be registered for the tenant. Not allowed for `NON_INTERACTIVE` and `SAML_SP`. " +
					"When omitted, the current value on the app is kept; set `[]` to clear it.",
			},
			"oidc_client_metadata": specObjectAttribute("OIDC client metadata: initiate login URI, client URI and back-channel logout. "+
				"When omitted, the current value on the app is kept.", oidcClientMetadataSpec),
			"opt_client_settings": specObjectAttribute("OIDC client registration settings: subject type and the signing / encryption "+
				"algorithms of ID tokens, UserInfo responses and request objects. When omitted, the current value on the app is kept. "+
				"Dynamic client registration values (`registration_client_uri`, `registration_access_token`) are managed by cidaas and never changed.",
				optClientSettingsSpec),
			"par_config": specObjectAttribute("Pushed authorization requests (PAR, RFC 9126). When omitted, the current value on the app is kept.",
				parConfigSpec),
			"dpop_config": specObjectAttribute("DPoP (RFC 9449). Not allowed for `DEVICE` apps. When omitted, the current value on the app is kept.",
				dpopConfigSpec),
			"ciba_config": specObjectAttribute("Client initiated backchannel authentication (CIBA). Only for confidential clients, "+
				"not for `SAML_SP`. When omitted, the current value on the app is kept.", cibaConfigSpec),
			"deep_link_config": specObjectAttribute("Deep link settings of mobile apps (iOS team / bundle ID, Android package / key hash). "+
				"When omitted, the current value on the app is kept.", deepLinkConfigSpec),
			"native_to_web_sso_settings": specObjectAttribute("Native-to-web SSO: native apps that may open an SSO session in this web app. "+
				"When omitted, the current value on the app is kept.", nativeToWebSSOSpec),
			"signing_key_config": schema.SingleNestedAttribute{
				Computed: true,
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
				Attributes: map[string]schema.Attribute{
					"active_kid": schema.StringAttribute{Computed: true},
					"next_kid":   schema.StringAttribute{Computed: true},
				},
			},
		},
	}
}

// tokenPayloadForbiddenClientTypes cannot carry additional_access_token_payload
// (app-model rule app.additional_access_token_payload.allowed): SAML_SP issues no OAuth
var tokenPayloadForbiddenClientTypes = []string{"SAML_SP"}

// ValidateConfig checks the configuration against the app-srv rules for its client_type
// (see resource_app_configuration_validate.go) and rejects additional_access_token_payload on
// client types app-srv refuses it for, so errors show at plan time instead of as a 400 on apply.
func (r *appConfigurationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateClientSecretConfig(ctx, req, resp)

	in, diags := readAppRuleInput(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateAppRules(in)...)

	var clientType types.String
	var payload types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("client_type"), &clientType)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("additional_access_token_payload"), &payload)...)
	if resp.Diagnostics.HasError() || clientType.IsNull() || clientType.IsUnknown() || payload.IsNull() || payload.IsUnknown() {
		return
	}
	if len(payload.Elements()) > 0 && slices.Contains(tokenPayloadForbiddenClientTypes, clientType.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("additional_access_token_payload"), "additional_access_token_payload not allowed",
			fmt.Sprintf("`additional_access_token_payload` is not supported for client_type %s: SAML_SP apps issue no OAuth access tokens. "+
				"Remove the attribute or set it to `[]`.", clientType.ValueString()))
	}
}

// Configure injects the shared cidaas API client from the provider.
func (r *appConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected *client.Client, got %T", req.ProviderData))
		return
	}
	if !c.ValidateResourceVersion("cidaas_app_configuration", &resp.Diagnostics) {
		return
	}
	r.client = c
}

// Create creates an app via POST /app-srv/apps/.
func (r *appConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "Configure the provider before managing resources.")
		return
	}
	var plan appConfigurationConfig
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(plan.extract(ctx)...)
	if resp.Diagnostics.HasError() {
		return
	}
	model, diags := plan.toModel(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Only clear the client_id when the user hasn't explicitly set one (null/unknown).
	// When a user provides a specific client_id, it must be forwarded to the API so
	// that the returned value matches the planned value; otherwise Terraform raises
	// "Provider produced inconsistent result after apply".
	if plan.ClientID.IsNull() || plan.ClientID.IsUnknown() {
		model.ClientID = ""
	}
	// Own client secret (app-srv v2.14.0+). Unconfigured, client_secret is Computed and unknown here.
	if !plan.ClientSecret.IsNull() && !plan.ClientSecret.IsUnknown() {
		model.ClientSecrets = []client.SecretData{{ClientSecret: plan.ClientSecret.ValueString()}}
	}

	res, err := r.client.AppConfiguration.Create(ctx, model)
	if err != nil {
		resp.Diagnostics.AddError("Create app configuration failed", err.Error())
		return
	}
	state, diags := flattenAppConfiguration(res.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	keepEquivalent(&plan, &state)
	resp.Diagnostics.Append(markSettingsRead(ctx, resp.Private)...)
	keepEmptyIdentityProviders(plan.IdentityProviders, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Read refreshes state via GET /app-srv/apps/{client_id}. Removes from state on 404, except right
// after a `moved` block from cidaas_app (#2655): there a missing app is an error, so the move can't
// turn into a planned create of a second app. MoveState can't check this itself (no API client).
func (r *appConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "Configure the provider before managing resources.")
		return
	}
	var state appConfigurationConfig
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	clientID := state.ClientID.ValueString()
	res, err := r.client.AppConfiguration.Get(ctx, clientID)
	if err != nil {
		if errors.Is(err, client.ErrNotFound) {
			if isMovedFromLegacyApp(ctx, req.Private) {
				resp.Diagnostics.AddError(
					"App moved from cidaas_app not found",
					fmt.Sprintf("GET /app-srv/apps/%s returned 404. The move from cidaas_app was stopped so that Terraform "+
						"doesn't create a new app. Check that the provider points at the right tenant (base_url) and that "+
						"the app exists, or remove the moved block.", clientID),
				)
				return
			}
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Read app configuration failed", err.Error())
		return
	}
	next, diags := flattenAppConfiguration(res.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	keepEquivalent(&state, &next)
	resp.Diagnostics.Append(markSettingsRead(ctx, resp.Private)...)
	if isMovedFromLegacyApp(ctx, req.Private) && resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, movedFromLegacyAppKey, nil)...)
	}
	keepEmptyIdentityProviders(state.IdentityProviders, &next)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

// Update applies changes via PUT /app-srv/apps/{client_id}. The client merges the plan into the
// stored app first, so appv3 fields this resource does not model are not reset by the full-replace PUT.
func (r *appConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "Configure the provider before managing resources.")
		return
	}
	var plan appConfigurationConfig
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !resp.Diagnostics.HasError() && planHasUnknown(&plan) {
		// Values not in state yet (state from an older provider version, -refresh=false): take
		// them from the app, so the update keeps them and the result matches the plan.
		current, err := r.client.AppConfiguration.Get(ctx, plan.ClientID.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Read app configuration failed", err.Error())
			return
		}
		app, diags := flattenAppConfiguration(current.Data)
		resp.Diagnostics.Append(diags...)
		fillUnknownFromApp(&plan, app)
	}
	resp.Diagnostics.Append(plan.extract(ctx)...)
	if resp.Diagnostics.HasError() {
		return
	}
	model, diags := plan.toModel(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	model.ClientID = plan.ClientID.ValueString()

	res, err := r.client.AppConfiguration.Update(ctx, plan.ClientID.ValueString(), model)
	if err != nil {
		resp.Diagnostics.AddError("Update app configuration failed", err.Error())
		return
	}
	if res.RemovedClientSecrets > 0 {
		resp.Diagnostics.AddWarning(
			"Client secrets removed for public client",
			fmt.Sprintf("Removed %d existing client secret(s) from app %s because client_auth_config.token_endpoint_auth_method is %q (public client).",
				res.RemovedClientSecrets, plan.ClientID.ValueString(), client.AuthMethodNone),
		)
	}
	state, diags := flattenAppConfiguration(res.Data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	keepEquivalent(&plan, &state)
	resp.Diagnostics.Append(markSettingsRead(ctx, resp.Private)...)
	keepEmptyIdentityProviders(plan.IdentityProviders, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete removes the app via DELETE /app-srv/apps/{client_id}.
func (r *appConfigurationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "Configure the provider before managing resources.")
		return
	}
	var state appConfigurationConfig
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.AppConfiguration.Delete(ctx, state.ClientID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Delete app configuration failed", err.Error())
	}
}

// ImportState imports by OAuth client_id.
func (r *appConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("client_id"), req, resp)
}
