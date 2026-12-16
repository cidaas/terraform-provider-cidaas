package consent

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/cidaas"
	"github.com/Cidaas/terraform-provider-cidaas/helpers/util"
	"github.com/Cidaas/terraform-provider-cidaas/internal/base"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/Cidaas/terraform-provider-cidaas/internal/validators"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	SCOPES = "SCOPES"
	URL    = "URL"
)

//nolint:revive
type ConsentVersionResource struct {
	base.BaseResource
	cidaasClient *cidaas.Client
}

func NewConsentVersionResource() resource.Resource {
	return &ConsentVersionResource{
		BaseResource: base.NewBaseResource(
			base.BaseResourceConfig{
				Name:   base.RESOURCE_CONSENT_VERSION,
				Schema: &consentversionSchema,
			},
		),
	}
}

//nolint:revive
type ConsentVersionConfig struct {
	ID             types.String  `tfsdk:"id"`
	Version        types.Float64 `tfsdk:"version"`
	ConsentID      types.String  `tfsdk:"consent_id"`
	ConsentType    types.String  `tfsdk:"consent_type"`
	Scopes         types.Set     `tfsdk:"scopes"`
	RequiredFields types.Set     `tfsdk:"required_fields"`
	ConsentLocales types.Set     `tfsdk:"consent_locales"`

	consentLocale []*ConsentLocale
}

//nolint:revive
type ConsentLocale struct {
	Content types.String `tfsdk:"content"`
	Locale  types.String `tfsdk:"locale"`
	URL     types.String `tfsdk:"url"`
}

func (t *ConsentVersionConfig) extract(ctx context.Context) diag.Diagnostics {
	var diags diag.Diagnostics
	if !t.ConsentLocales.IsNull() && !t.ConsentLocales.IsUnknown() {
		diags.Append(t.ConsentLocales.ElementsAs(ctx, &t.consentLocale, false)...)
	}
	return diags
}

// ValidateConfig checks consent_locales, scopes and required_fields against consent_type.
// Values that aren't known yet (e.g. built from an input variable or another resource) are
// skipped: they are checked again at plan time once known. Only null or a known empty value is
// reported as missing (#2676).
func (r *ConsentVersionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, res *resource.ValidateConfigResponse) {
	var config ConsentVersionConfig
	res.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	res.Diagnostics.Append(config.extract(ctx)...)
	if res.Diagnostics.HasError() || config.ConsentType.IsUnknown() {
		return
	}
	consentType := config.ConsentType.ValueString()

	// consent-srv stores locales lower-cased and treats de-DE and de-de as one entry (#2653).
	localeMap := make(map[string]bool)
	for _, loc := range config.consentLocale {
		if !loc.Locale.IsUnknown() && !loc.Locale.IsNull() {
			key := strings.ToLower(loc.Locale.ValueString())
			if localeMap[key] {
				res.Diagnostics.AddError("Duplicate locale not allowed", fmt.Sprintf("Duplicate locale '%s' found in consent_locales", loc.Locale.ValueString()))
			}
			localeMap[key] = true
		}
		if consentType == SCOPES && missingString(loc.Content) {
			res.Diagnostics.AddError("Missing required attribute", "attribute 'consent_locales.content' is required or can't be empty when consent_type is 'SCOPES'")
		}
		if consentType == SCOPES && !loc.URL.IsNull() && !loc.URL.IsUnknown() {
			res.Diagnostics.AddError("Unsupported attribute", "attribute 'consent_locales.url' not supported when consent_type is 'SCOPES'")
		}
		if consentType == URL && missingString(loc.URL) {
			res.Diagnostics.AddError("Missing required attribute", "attribute 'consent_locales.url' is required or can't be empty when consent_type is 'URL'")
		}
	}
	if consentType == SCOPES && config.Scopes.IsNull() {
		res.Diagnostics.AddError("Missing required attribute", "attribute 'scopes' is required when consent_type is 'SCOPES'")
	}
	if consentType == SCOPES && config.RequiredFields.IsNull() {
		res.Diagnostics.AddError("Missing required attribute", "attribute 'required_fields' is required when consent_type is 'SCOPES'")
	}
	if consentType == URL && !config.Scopes.IsNull() && !config.Scopes.IsUnknown() {
		res.Diagnostics.AddError("Unsupported attribute", "attribute 'scopes' not supported when consent_type is 'URL'")
	}
	if consentType == URL && !config.RequiredFields.IsNull() && !config.RequiredFields.IsUnknown() {
		res.Diagnostics.AddError("Unsupported attribute", "attribute 'required_fields' not supported when consent_type is 'URL'")
	}
}

// missingString reports a null or known empty string. An unknown value isn't missing: it is only
// known at plan / apply time.
func missingString(v types.String) bool {
	return v.IsNull() || (!v.IsUnknown() && v.ValueString() == "")
}

var consentversionSchema = schema.Schema{
	MarkdownDescription: "The Consent Version resource in the provider allows you to manage different versions of a specific consent in Cidaas." +
		"\n\n Ensure that the below scopes are assigned to the client with the specified `client_id`:" +
		"\n- cidaas:consent_read" +
		"\n- cidaas:consent_write" +
		"\n- cidaas:consent_delete",
	Attributes: map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The unique identifier of the consent version resource.",
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"version": schema.Float64Attribute{
			Required:            true,
			MarkdownDescription: "The version number of the consent. It can not be updated for a specific consent version.",
			PlanModifiers: []planmodifier.Float64{
				validators.ImmutableInt64Identifier{},
			},
		},
		"consent_id": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "The `consent_id` to which the consent version belongs.",
			PlanModifiers: []planmodifier.String{
				&validators.UniqueIdentifier{},
			},
		},
		"consent_type": schema.StringAttribute{
			Optional:            true,
			MarkdownDescription: "The consent_type defines whether consent is URL or SCOPES. Allowed values are `URL`, `SCOPES`. It can not be updated for a specific consent version.",
			Validators: []validator.String{
				stringvalidator.OneOf(SCOPES, URL),
			},
			PlanModifiers: []planmodifier.String{
				validators.UniqueIdentifier{},
			},
		},
		"scopes": schema.SetAttribute{
			Optional:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "Set of scopes associated with the consent version. Required when `consent_type` is `SCOPES`.",
		},
		"required_fields": schema.SetAttribute{
			Optional:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "Set of required fields associated with the consent version. Required when `consent_type` is `SCOPES`.",
		},
		"consent_locales": schema.SetNestedAttribute{
			Required:            true,
			MarkdownDescription: "Set of locales for the consent version.",
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					"content": schema.StringAttribute{
						Optional: true,
						MarkdownDescription: "The content of the consent for the specified locale. For `consent_type = \"URL\"`, cidaas v4 accepts only an absolute http(s) URL " +
							"or a single link such as `<a href=\"{{url}}\">Privacy policy</a>` (this is what the Admin UI stores). Set the value exactly as stored, otherwise every plan shows a diff.",
					},
					"locale": schema.StringAttribute{
						Required: true,
						MarkdownDescription: "The locale tag (e.g. `en-US`, `de-DE`). cidaas stores it in lower case (`de-de`); " +
							"the provider reads it back as `de-DE`, so no diff is shown. The import identifier accepts either casing.",
						Validators: []validator.String{
							stringvalidator.OneOf(util.AllowedBCP47Locales...),
						},
					},
					"url": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "The URL associated with the consent for the specified locale. Required when `consent_type` is `URL`.",
					},
				},
			},
		},
	},
}

//nolint:dupl
func (r *ConsentVersionResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData),
		)
		return
	}
	r.BaseResource.Configure(ctx, req, resp)
	r.cidaasClient = c.CidaasClient
}

func (r *ConsentVersionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ConsentVersionConfig

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(plan.extract(ctx)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to get plan data or extract configurations", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}

	var scopes, requiredFields []string
	if plan.ConsentType.ValueString() == SCOPES {
		scopes = util.SetToStrings(plan.Scopes)
		requiredFields = util.SetToStrings(plan.RequiredFields)
	}

	consentVersion := cidaas.ConsentVersionModel{
		Version:        plan.Version.ValueFloat64(),
		ConsentID:      plan.ConsentID.ValueString(),
		ConsentType:    plan.ConsentType.ValueString(),
		Scopes:         scopes,
		RequiredFields: requiredFields,
	}
	if len(plan.consentLocale) > 0 {
		consentVersion.ConsentLocale = cidaas.ConsentLocale{
			Locale: plan.consentLocale[0].Locale.ValueString(),
		}
		if !plan.consentLocale[0].Content.IsNull() && !plan.consentLocale[0].Content.IsUnknown() {
			consentVersion.ConsentLocale.Content = plan.consentLocale[0].Content.ValueString()
		}
		if plan.ConsentType.ValueString() == URL && !plan.consentLocale[0].URL.IsNull() && !plan.consentLocale[0].URL.IsUnknown() {
			consentVersion.ConsentLocale.URL = plan.consentLocale[0].URL.ValueString()
		}
	}

	res, err := r.cidaasClient.ConsentVersion.Upsert(ctx, consentVersion)
	if err != nil {
		tflog.Error(ctx, "failed to create consent version via API", util.H{
			"error": err.Error(),
		})
		resp.Diagnostics.AddError("failed to create consent version", fmt.Sprintf("Error: %s", err.Error()))
		return
	}

	tflog.Info(ctx, "successfully created consent version via API", util.H{
		"consent_version_id": res.Data.ID,
	})

	plan.ID = util.StringValueOrNull(&res.Data.ID)
	plan.Version = types.Float64Value(res.Data.Version)

	for _, pcl := range plan.consentLocale {
		consentLocal := cidaas.ConsentLocalModel{
			ConsentID:        plan.ConsentID.ValueString(),
			ConsentVersionID: res.Data.ID,
			Locale:           pcl.Locale.ValueString(),
		}
		if !pcl.Content.IsNull() && !pcl.Content.IsUnknown() {
			consentLocal.Content = pcl.Content.ValueString()
		}
		if plan.ConsentType.ValueString() == URL && !pcl.URL.IsNull() && !pcl.URL.IsUnknown() {
			consentLocal.URL = pcl.URL.ValueString()
		}
		_, err := r.cidaasClient.ConsentVersion.UpsertLocal(ctx, consentLocal)
		if err != nil {
			tflog.Error(ctx, "failed to create consent locale via API", util.H{
				"locale": pcl.Locale.ValueString(),
				"error":  err.Error(),
			})
			resp.Diagnostics.AddError("failed to create consent locale", fmt.Sprintf("Error: %s", err.Error()))
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to set state", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}

	tflog.Info(ctx, "resource consent version created successfully")
}

func (r *ConsentVersionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ConsentVersionConfig
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(state.extract(ctx)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to get state data or extract configurations", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}
	res, err := r.cidaasClient.ConsentVersion.Get(ctx, state.ConsentID.ValueString())
	if err != nil {
		if base.ReadHandleNotFound(ctx, resp, err) {
			return
		}
		tflog.Error(ctx, "failed to read consent version via API", util.H{
			"consent_id": state.ConsentID.ValueString(),
			"error":      err.Error(),
		})
		resp.Diagnostics.AddError("failed to read consent version", fmt.Sprintf("Error: %s ", err.Error()))
		return
	}

	tflog.Debug(ctx, "processing consent versions")

	// An empty list means the version (and usually its consent) no longer exists in cidaas. Handle
	// it like a missing version below (removed from state, re-created by the plan).
	isAvailable := false
	if len(res.Data) > 0 {
		for _, version := range res.Data {
			if version.ID == state.ID.ValueString() {
				isAvailable = true
				consentType := version.ConsentType
				state.Version = types.Float64Value(version.Version)
				state.ConsentType = util.StringValueOrNull(&consentType)
				break
			}
		}
	}

	// Checked before the locale lookups: GET locale of a missing version returns 204, which would
	// otherwise fail the read first.
	if !isAvailable {
		tflog.Warn(ctx, "consent version not found, removing from state", util.H{
			"consent_version_id": state.ID.ValueString(),
			"consent_id":         state.ConsentID.ValueString(),
		})
		resp.State.RemoveResource(ctx)
		resp.Diagnostics.AddWarning(
			"Consent Version not found, will be re-created",
			fmt.Sprintf("Consent Version with ID %s no longer exists for consent_id %s and is removed from the state. Terraform plans to create it again.", state.ID.String(), state.ConsentID.String()),
		)
		return
	}

	var diag diag.Diagnostics
	var objectValues []attr.Value
	consentLocalObjectType := types.ObjectType{
		AttrTypes: map[string]attr.Type{
			"content": types.StringType,
			"locale":  types.StringType,
			"url":     types.StringType,
		},
	}

	tflog.Debug(ctx, "processing consent locales")

	for i, cl := range state.consentLocale {
		// Casing contract (#2653): consent-srv stores locales lower-cased and lower-cases the
		// locale query before matching (consentVersionRepo, same as the former Node service), so
		// the lookup is case-insensitive. State holds the canonical form (de-DE); send the stored
		// form so the lookup doesn't depend on that.
		res, err := r.cidaasClient.ConsentVersion.GetLocal(ctx, state.ID.ValueString(), strings.ToLower(cl.Locale.ValueString()))
		if err != nil {
			tflog.Error(ctx, "failed to read consent version locale via API", util.H{
				"locale_index":       i,
				"locale":             cl.Locale.ValueString(),
				"consent_version_id": state.ID.ValueString(),
				"error":              err.Error(),
			})
			resp.Diagnostics.AddError("Failed to read consent version locale", fmt.Sprintf("Error: %s ", err.Error()))
			return
		}
		if !res.Success && res.Status == http.StatusNoContent {
			tflog.Error(ctx, "consent version locale not found", util.H{
				"locale_index":       i,
				"locale":             cl.Locale.ValueString(),
				"consent_version_id": state.ID.ValueString(),
				"status":             res.Status,
			})
			resp.Diagnostics.AddError(
				"Consent Version Local not found",
				fmt.Sprintf("No consent version locale found for the combination of consent_version_id %s and locale %s.", state.ID.String(), cl.Locale.String()),
			)
			return
		}

		state.ConsentID = util.StringValueOrNull(&res.Data.ConsentID)
		if state.ConsentType.ValueString() == SCOPES {
			state.Scopes = util.SetValueOrNull(res.Data.Scopes)
			state.RequiredFields = util.SetValueOrNull(res.Data.RequiredFields)
		}

		// consent-srv stores locales lower-cased (de-DE -> de-de); keep the spelling the
		// validator requires so the configuration doesn't show a diff on every plan (#2653).
		locale := util.CanonicalLocale(res.Data.Locale)
		objValue := types.ObjectValueMust(
			consentLocalObjectType.AttrTypes,
			map[string]attr.Value{
				"content": util.StringValueOrNull(&res.Data.Content),
				"locale":  util.StringValueOrNull(&locale),
				"url":     util.StringValueOrNull(&res.Data.URL),
			})
		objectValues = append(objectValues, objValue)
		tflog.Debug(ctx, "successfully processed consent locale")
	}

	state.ConsentLocales, diag = types.SetValueFrom(ctx, consentLocalObjectType, objectValues)
	resp.Diagnostics.Append(diag...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to process consent locales data", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}
	tflog.Debug(ctx, "successfully processed all consent locales data")

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to set state", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}

	tflog.Debug(ctx, "successfully completed consent version read")
}

func (r *ConsentVersionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ConsentVersionConfig

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(plan.extract(ctx)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to get plan/state data or extract configurations", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}

	for _, pcl := range plan.consentLocale {
		consentLocal := cidaas.ConsentLocalModel{
			ConsentID:        state.ConsentID.ValueString(),
			ConsentVersionID: state.ID.ValueString(),
			Locale:           pcl.Locale.ValueString(),
		}
		if !pcl.Content.IsNull() && !pcl.Content.IsUnknown() {
			consentLocal.Content = pcl.Content.ValueString()
		}
		if plan.ConsentType.ValueString() == URL && !pcl.URL.IsNull() && !pcl.URL.IsUnknown() {
			consentLocal.URL = pcl.URL.ValueString()
		}
		_, err := r.cidaasClient.ConsentVersion.UpsertLocal(ctx, consentLocal)
		if err != nil {
			tflog.Error(ctx, "failed to update consent locale via API", util.H{
				"locale":             pcl.Locale.ValueString(),
				"consent_version_id": state.ID.ValueString(),
				"error":              err.Error(),
			})
			resp.Diagnostics.AddError("Failed to update consent locale", fmt.Sprintf("Error: %s", err.Error()))
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		tflog.Error(ctx, "failed to set state after update", util.H{
			"errors": resp.Diagnostics.Errors(),
		})
		return
	}

	tflog.Info(ctx, "successfully completed consent version update")
}

func (r *ConsentVersionResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *ConsentVersionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	parts := strings.Split(id, ":")
	if len(parts) < 3 {
		resp.Diagnostics.AddError(
			"Unexpected Import Identifier",
			fmt.Sprintf("Expected import identifier with format: 'consent_id:id:locale', got: %s", id),
		)
		return
	}
	locals := parts[2:]
	var objectValues []attr.Value
	consentLocalObjectType := types.ObjectType{
		AttrTypes: map[string]attr.Type{
			"content": types.StringType,
			"locale":  types.StringType,
			"url":     types.StringType,
		},
	}

	for _, locale := range locals {
		objValue := types.ObjectValueMust(
			consentLocalObjectType.AttrTypes,
			map[string]attr.Value{
				"content": types.StringNull(),
				"locale":  types.StringValue(util.CanonicalLocale(locale)),
				"url":     types.StringNull(),
			})
		objectValues = append(objectValues, objValue)
	}
	resp.State.SetAttribute(ctx, path.Root("consent_id"), parts[0])
	resp.State.SetAttribute(ctx, path.Root("id"), parts[1])
	resp.State.SetAttribute(ctx, path.Root("consent_locales"), types.SetValueMust(consentLocalObjectType, objectValues))
}
