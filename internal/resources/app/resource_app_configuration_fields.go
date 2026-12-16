// resource_app_configuration_fields.go maps the app-srv settings that are plain nested JSON objects
// (OIDC client metadata, PAR, DPoP, CIBA, deep links, client keys, ...) with one field spec each,
// instead of hand-written structs, schema, toModel and flatten code per object (#2610).
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"strings"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/util"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type fieldKind int

const (
	kindString fieldKind = iota
	kindBool
	kindInt64
	kindStringList
	kindObject
	kindObjectList
	// kindJSON is a JSON document kept as a string (e.g. jwks); compared semantically.
	kindJSON
)

// fieldSpec maps one Terraform attribute to one app-srv JSON field.
type fieldSpec struct {
	tf, json    string
	kind        fieldKind
	description string
	nested      []fieldSpec
	// omitZero: app-srv can't store false / 0 for this field (non-pointer omitempty), so a
	// configured false / 0 reads back as not set.
	omitZero bool
	strings  []validator.String
	ints     []validator.Int64
	lists    []validator.List
}

// jwsAlgs are the JWS algorithms app-srv accepts for signed requests / responses.
var jwsAlgs = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512"}

// oneOf allows values and "" ("" clears the value, like the other string attributes).
func oneOf(values ...string) []validator.String {
	return []validator.String{stringvalidator.OneOf(append([]string{""}, values...)...)}
}

// nonEmpty is nil: "" is allowed and clears the value (as for the other string attributes).
var nonEmpty []validator.String

var oidcClientMetadataSpec = []fieldSpec{
	{tf: "initiate_login_uri", json: "initiate_login_uri", kind: kindString, strings: nonEmpty,
		description: "URI a third party can call to start a login for this app (OIDC third-party initiated login). Must be HTTPS."},
	{tf: "client_uri", json: "client_uri", kind: kindString, strings: nonEmpty,
		description: "Home page of the app. Must be HTTPS."},
	{tf: "backchannel_logout_uri", json: "backchannel_logout_uri", kind: kindString, strings: nonEmpty,
		description: "URI cidaas calls with a logout token when the user logs out (OIDC Back-Channel Logout)."},
	{tf: "backchannel_logout_session_required", json: "backchannel_logout_session_required", kind: kindBool,
		description: "Include the `sid` claim in the logout token."},
}

var optClientSettingsSpec = []fieldSpec{
	{tf: "subject_type", json: "subject_type", kind: kindString, strings: oneOf("public", "pairwise"),
		description: "How the `sub` claim is issued: `public` (default) or `pairwise`."},
	{tf: "sector_identifier_uri", json: "sector_identifier_uri", kind: kindString, strings: nonEmpty,
		description: "HTTPS URL of a JSON array of redirect URIs, used to compute `pairwise` subject identifiers."},
	{tf: "id_token_signed_response_alg", json: "id_token_signed_response_alg", kind: kindString, strings: nonEmpty,
		description: "JWS algorithm for signing ID tokens, e.g. `RS256`."},
	{tf: "id_token_encrypted_response_alg", json: "id_token_encrypted_response_alg", kind: kindString, strings: nonEmpty,
		description: "JWE `alg` for encrypting ID tokens. Needs `id_token_encrypted_response_enc`."},
	{tf: "id_token_encrypted_response_enc", json: "id_token_encrypted_response_enc", kind: kindString, strings: nonEmpty,
		description: "JWE `enc` for encrypting ID tokens."},
	{tf: "userinfo_signed_response_alg", json: "userinfo_signed_response_alg", kind: kindString, strings: nonEmpty,
		description: "JWS algorithm for signing UserInfo responses."},
	{tf: "userinfo_encrypted_response_alg", json: "userinfo_Encrypted_Response_Alg", kind: kindString, strings: nonEmpty,
		description: "JWE `alg` for encrypting UserInfo responses. Needs `userinfo_encrypted_response_enc`."},
	{tf: "userinfo_encrypted_response_enc", json: "userinfo_Encrypted_Response_Enc", kind: kindString, strings: nonEmpty,
		description: "JWE `enc` for encrypting UserInfo responses."},
	{tf: "request_object_signing_alg", json: "request_object_signing_alg", kind: kindString, strings: nonEmpty,
		description: "JWS algorithm the app signs request objects (JAR) with."},
	{tf: "request_object_encryption_alg", json: "request_object_encryption_alg", kind: kindString, strings: nonEmpty,
		description: "JWE `alg` for encrypted request objects."},
	{tf: "request_object_encryption_enc", json: "request_object_encryption_enc", kind: kindString, strings: nonEmpty,
		description: "JWE `enc` for encrypted request objects."},
	{tf: "require_auth_time", json: "require_auth_time", kind: kindBool,
		description: "Always include the `auth_time` claim in ID tokens."},
}

var parConfigSpec = []fieldSpec{
	{tf: "enabled", json: "enabled", kind: kindBool,
		description: "Enable pushed authorization requests (PAR) for this app. PAR must also be enabled for the tenant."},
	{tf: "require_pushed_authorization_requests", json: "require_pushed_authorization_requests", kind: kindBool, omitZero: true,
		description: "Accept authorization requests only through PAR."},
	{tf: "par_lifetime_in_seconds", json: "par_lifetime_in_seconds", kind: kindInt64, omitZero: true,
		ints:        []validator.Int64{int64validator.Between(60, 3600)},
		description: "Lifetime of the `request_uri` in seconds (60–3600, cidaas default 600)."},
}

var dpopConfigSpec = []fieldSpec{
	{tf: "dpop_bound_access_tokens", json: "dpop_bound_access_tokens", kind: kindBool, omitZero: true,
		description: "Bind access tokens to the client's DPoP key (RFC 9449). Not allowed for `DEVICE` apps."},
}

var cibaConfigSpec = []fieldSpec{
	{tf: "backchannel_token_delivery_mode", json: "backchannel_token_delivery_mode", kind: kindString,
		strings: oneOf("poll", "ping"), description: "How the result is delivered: `poll` or `ping`."},
	{tf: "backchannel_client_notification_endpoint", json: "backchannel_client_notification_endpoint", kind: kindString,
		strings: nonEmpty, description: "HTTPS endpoint cidaas notifies. Required for `ping`, not allowed for `poll`."},
	{tf: "backchannel_authentication_request_signing_alg", json: "backchannel_authentication_request_signing_alg", kind: kindString,
		strings: oneOf(jwsAlgs...), description: "JWS algorithm of signed backchannel authentication requests."},
	{tf: "backchannel_user_code_parameter", json: "backchannel_user_code_parameter", kind: kindBool,
		description: "The app supports the `user_code` parameter."},
}

var deepLinkConfigSpec = []fieldSpec{
	{tf: "team_id", json: "teamId", kind: kindString, strings: nonEmpty, description: "Apple developer team ID (iOS)."},
	{tf: "bundle_id", json: "bundleId", kind: kindString, strings: nonEmpty, description: "iOS bundle ID, e.g. `com.example.app`."},
	{tf: "package_name", json: "packageName", kind: kindString, strings: nonEmpty, description: "Android package name."},
	{tf: "key_hash", json: "keyHash", kind: kindString, strings: nonEmpty, description: "SHA-256 hash of the Android signing certificate."},
}

var nativeToWebSSOSpec = []fieldSpec{
	{tf: "allowed_native_clients", json: "allowed_native_clients", kind: kindStringList,
		description: "Client IDs of native apps that may start an SSO session in this web app."},
}

var mtlsSpec = []fieldSpec{
	{tf: "trust_store_ids", json: "trust_store_ids", kind: kindStringList,
		description: "IDs of the tenant trust stores used to validate the client certificate."},
	{tf: "identifier", json: "identifier", kind: kindObject,
		description: "Certificate attribute the client is bound to. Required for `tls_client_auth`.",
		nested: []fieldSpec{
			{tf: "type", json: "type", kind: kindString, strings: oneOf("subject_dn", "san_dns", "san_uri", "san_ip", "san_email"),
				description: "`subject_dn`, `san_dns`, `san_uri`, `san_ip` or `san_email`."},
			{tf: "value", json: "value", kind: kindString, strings: nonEmpty, description: "Expected value of that attribute."},
		}},
	{tf: "tls_client_certificate_bound_access_tokens", json: "tls_client_certificate_bound_access_tokens", kind: kindBool,
		description: "Bind access tokens to the client certificate (RFC 8705)."},
}

// clientAuthKeySpec lists the client_auth_config sub-attributes besides token_endpoint_auth_method.
var clientAuthKeySpec = []fieldSpec{
	{tf: "token_endpoint_auth_signing_alg", json: "token_endpoint_auth_signing_alg", kind: kindString, strings: nonEmpty,
		description: "Signing algorithm for `private_key_jwt` / `client_secret_jwt`, e.g. `RS256`."},
	{tf: "jwks_uri", json: "jwks_uri", kind: kindString, strings: nonEmpty,
		description: "HTTPS URL of the app's public keys (JWK Set). Use either `jwks_uri` or `jwks`. Required for " +
			"`private_key_jwt`, `self_signed_tls_client_auth` and `jwe_enabled`."},
	{tf: "jwks", json: "jwks", kind: kindJSON,
		description: "The app's public keys as JWK Set JSON, e.g. `jsonencode({ keys = [{ kty = \"RSA\", ... }] })`. Use either `jwks_uri` or `jwks`."},
	{tf: "mtls", json: "mtls", kind: kindObject, nested: mtlsSpec,
		description: "Mutual TLS settings (RFC 8705). Required for `tls_client_auth`."},
}

var guestLoginGroupSpec = []fieldSpec{
	{tf: "group_id", json: "groupId", kind: kindString, strings: nonEmpty, description: "Group ID."},
	{tf: "roles", json: "roles", kind: kindStringList, description: "Roles the user may get in this group."},
	{tf: "default_roles", json: "default_roles", kind: kindStringList, description: "Roles the user gets by default in this group."},
}

// specAttrTypes returns the attr types of an object built from spec.
func specAttrTypes(spec []fieldSpec) map[string]attr.Type {
	out := make(map[string]attr.Type, len(spec))
	for _, f := range spec {
		out[f.tf] = specAttrType(f)
	}
	return out
}

func specAttrType(f fieldSpec) attr.Type {
	switch f.kind {
	case kindBool:
		return types.BoolType
	case kindInt64:
		return types.Int64Type
	case kindStringList:
		return types.ListType{ElemType: types.StringType}
	case kindObject:
		return types.ObjectType{AttrTypes: specAttrTypes(f.nested)}
	case kindObjectList:
		return types.ListType{ElemType: types.ObjectType{AttrTypes: specAttrTypes(f.nested)}}
	default:
		return types.StringType
	}
}

// specSchemaAttributes returns Optional + Computed attributes for spec. An omitted attribute keeps
// its current value on the app (UseStateForUnknown).
func specSchemaAttributes(spec []fieldSpec) map[string]schema.Attribute {
	out := make(map[string]schema.Attribute, len(spec))
	for _, f := range spec {
		out[f.tf] = specSchemaAttribute(f)
	}
	return out
}

func specSchemaAttribute(f fieldSpec) schema.Attribute {
	switch f.kind {
	case kindBool:
		return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: f.description,
			PlanModifiers: []planmodifier.Bool{useSettingsState{}}}
	case kindInt64:
		return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: f.description, Validators: f.ints,
			PlanModifiers: []planmodifier.Int64{useSettingsState{}}}
	case kindStringList:
		return schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: f.description,
			Validators: f.lists, PlanModifiers: []planmodifier.List{useSettingsState{}}}
	case kindObject:
		return schema.SingleNestedAttribute{Optional: true, Computed: true, MarkdownDescription: f.description,
			Attributes: specSchemaAttributes(f.nested), PlanModifiers: []planmodifier.Object{useSettingsState{}}}
	case kindObjectList:
		return schema.ListNestedAttribute{Optional: true, Computed: true, MarkdownDescription: f.description, Validators: f.lists,
			NestedObject:  schema.NestedAttributeObject{Attributes: specSchemaAttributes(f.nested)},
			PlanModifiers: []planmodifier.List{useSettingsState{}}}
	case kindJSON:
		return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: f.description,
			Validators:    append([]validator.String{jwksValidator{}}, f.strings...),
			PlanModifiers: []planmodifier.String{useSettingsState{}}}
	default:
		return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: f.description, Validators: f.strings,
			PlanModifiers: []planmodifier.String{useSettingsState{}}}
	}
}

// specObjectAttribute is an Optional + Computed single nested attribute built from spec.
func specObjectAttribute(description string, spec []fieldSpec) schema.SingleNestedAttribute {
	return specSchemaAttribute(fieldSpec{kind: kindObject, description: description, nested: spec}).(schema.SingleNestedAttribute)
}

// objectToJSON converts a known object to the app-srv JSON object. Null and unknown attributes are
// left out. It returns nil for a null or unknown object.
func objectToJSON(obj types.Object, spec []fieldSpec) map[string]any {
	if obj.IsNull() || obj.IsUnknown() {
		return nil
	}
	return attrsToJSON(obj.Attributes(), spec)
}

func attrsToJSON(attrs map[string]attr.Value, spec []fieldSpec) map[string]any {
	out := map[string]any{}
	for _, f := range spec {
		v, ok := attrs[f.tf]
		if !ok || v.IsNull() || v.IsUnknown() {
			continue
		}
		if j, ok := valueToJSON(v, f); ok {
			out[f.json] = j
		}
	}
	return out
}

func valueToJSON(v attr.Value, f fieldSpec) (any, bool) {
	switch f.kind {
	case kindBool:
		b := v.(types.Bool).ValueBool()
		// omitZero: app-srv can't store false; leaving the key out means the same.
		return b, b || !f.omitZero
	case kindInt64:
		return v.(types.Int64).ValueInt64(), true
	case kindStringList:
		var out []string
		for _, e := range v.(types.List).Elements() {
			if s, ok := e.(types.String); ok && !s.IsNull() && !s.IsUnknown() {
				out = append(out, s.ValueString())
			}
		}
		return out, true
	case kindObject:
		return attrsToJSON(v.(types.Object).Attributes(), f.nested), true
	case kindObjectList:
		var out []map[string]any
		for _, e := range v.(types.List).Elements() {
			if o, ok := e.(types.Object); ok && !o.IsNull() && !o.IsUnknown() {
				out = append(out, attrsToJSON(o.Attributes(), f.nested))
			}
		}
		return out, true
	case kindJSON:
		raw := strings.TrimSpace(v.(types.String).ValueString())
		if raw == "" {
			return nil, false
		}
		return json.RawMessage(raw), true
	default:
		return v.(types.String).ValueString(), true
	}
}

// decodeInto converts m (from objectToJSON) into the typed client struct dst.
func decodeInto(m map[string]any, dst any) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

// toJSONObject converts a typed client struct (or nil pointer) into a generic JSON object.
func toJSONObject(src any) (map[string]any, error) {
	if src == nil {
		return nil, nil
	}
	if rv := reflect.ValueOf(src); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil, nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// jsonToObject builds the Terraform object for spec from an app-srv JSON object. A nil object is
// null; missing fields are null.
func jsonToObject(m map[string]any, spec []fieldSpec) (types.Object, diag.Diagnostics) {
	if m == nil {
		return types.ObjectNull(specAttrTypes(spec)), nil
	}
	return jsonToAttrs(m, spec)
}

func jsonToAttrs(m map[string]any, spec []fieldSpec) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	vals := make(map[string]attr.Value, len(spec))
	for _, f := range spec {
		v, d := jsonToValue(m[f.json], f)
		diags.Append(d...)
		vals[f.tf] = v
	}
	obj, d := types.ObjectValue(specAttrTypes(spec), vals)
	diags.Append(d...)
	return obj, diags
}

func jsonToValue(v any, f fieldSpec) (attr.Value, diag.Diagnostics) {
	switch f.kind {
	case kindBool:
		if b, ok := v.(bool); ok {
			return types.BoolValue(b), nil
		}
		if f.omitZero {
			// Plain bool on app-srv: not stored means false.
			return types.BoolValue(false), nil
		}
		return types.BoolNull(), nil
	case kindInt64:
		switch n := v.(type) {
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return types.Int64Value(i), nil
			}
		case float64:
			if i, acc := big.NewFloat(n).Int64(); acc == big.Exact {
				return types.Int64Value(i), nil
			}
		}
		return types.Int64Null(), nil
	case kindStringList:
		items, ok := v.([]any)
		if !ok {
			return types.ListNull(types.StringType), nil
		}
		elems := make([]attr.Value, 0, len(items))
		for _, it := range items {
			if s, ok := it.(string); ok {
				elems = append(elems, types.StringValue(s))
			}
		}
		return types.ListValue(types.StringType, elems)
	case kindObject:
		m, ok := v.(map[string]any)
		if !ok {
			return types.ObjectNull(specAttrTypes(f.nested)), nil
		}
		return jsonToAttrs(m, f.nested)
	case kindObjectList:
		elemType := types.ObjectType{AttrTypes: specAttrTypes(f.nested)}
		items, ok := v.([]any)
		if !ok {
			return types.ListNull(elemType), nil
		}
		var diags diag.Diagnostics
		elems := make([]attr.Value, 0, len(items))
		for _, it := range items {
			m, _ := it.(map[string]any)
			obj, d := jsonToAttrs(m, f.nested)
			diags.Append(d...)
			elems = append(elems, obj)
		}
		list, d := types.ListValue(elemType, elems)
		diags.Append(d...)
		return list, diags
	case kindJSON:
		if v == nil {
			return types.StringNull(), nil
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return types.StringNull(), diag.Diagnostics{diag.NewErrorDiagnostic("Invalid JSON from app-srv", err.Error())}
		}
		return types.StringValue(string(raw)), nil
	default:
		if s, ok := v.(string); ok && s != "" {
			return types.StringValue(s), nil
		}
		return types.StringNull(), nil
	}
}

// specObjectFromClient flattens a typed client struct pointer into the Terraform object for spec.
func specObjectFromClient(src any, spec []fieldSpec) (types.Object, diag.Diagnostics) {
	m, err := toJSONObject(src)
	if err != nil {
		return types.ObjectNull(specAttrTypes(spec)), diag.Diagnostics{diag.NewErrorDiagnostic("Read app configuration failed", err.Error())}
	}
	return jsonToObject(m, spec)
}

// specObjectToClient decodes a known Terraform object into the typed client struct dst and reports
// whether anything was decoded.
func specObjectToClient(obj types.Object, spec []fieldSpec, dst any) (bool, diag.Diagnostics) {
	m := objectToJSON(obj, spec)
	if m == nil {
		return false, nil
	}
	if err := decodeInto(m, dst); err != nil {
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Invalid app configuration", err.Error())}
	}
	return true, nil
}

// jwksValidator checks that jwks is a JWK Set with at least one key, as app-srv requires.
type jwksValidator struct{}

func (jwksValidator) Description(context.Context) string {
	return `must be a JWK Set: {"keys":[...]} with at least one key`
}
func (v jwksValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (jwksValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || strings.TrimSpace(req.ConfigValue.ValueString()) == "" {
		return
	}
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal([]byte(req.ConfigValue.ValueString()), &set); err != nil || len(set.Keys) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid jwks",
			`jwks must be a JWK Set: {"keys":[...]} with at least one key object, e.g. jsonencode({ keys = [{ kty = "RSA", n = "...", e = "AQAB" }] }).`)
		return
	}
	for i, k := range set.Keys {
		if kty, _ := k["kty"].(string); kty == "" {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid jwks", fmt.Sprintf("key %d has no \"kty\".", i))
		}
	}
}

// keepEquivalent copies prior (plan or state) values into next where app-srv stores the same
// setting in another form, so it shows neither as drift nor as "inconsistent result after apply":
// "" and [] are not stored (omitempty), some flags can't be stored as false / 0 (omitZero), and
// jwks may come back with different JSON formatting.
func keepEquivalent(prior, next *appConfigurationConfig) {
	if prior == nil {
		return
	}
	str := fieldSpec{kind: kindString}
	next.ApplicationType = preferField(prior.ApplicationType, next.ApplicationType, str).(types.String)
	if equivalentEmptySet(prior.AuthorizationDetailsTypes, next.AuthorizationDetailsTypes) {
		next.AuthorizationDetailsTypes = prior.AuthorizationDetailsTypes
	}
	priorObjs, nextObjs := prior.extraObjects(), next.extraObjects()
	for i := range nextObjs {
		*nextObjs[i].value = preferSpec(*priorObjs[i].value, *nextObjs[i].value, nextObjs[i].spec)
	}
	next.ClientAuthConfig = preferSpec(prior.ClientAuthConfig, next.ClientAuthConfig, clientAuthConfigSpec())
	next.OwnershipDetails = preferSubAttribute(prior.OwnershipDetails, next.OwnershipDetails,
		fieldSpec{tf: "contacts", kind: kindStringList})
	next.AuthenticationSetup = preferSubAttribute(prior.AuthenticationSetup, next.AuthenticationSetup, guestLoginGroupsField)
}

func equivalentEmptySet(prior, next types.Set) bool {
	if prior.IsNull() || prior.IsUnknown() {
		return false
	}
	return len(prior.Elements()) == 0 && (next.IsNull() || len(next.Elements()) == 0)
}

// preferSubAttribute applies preferField to one attribute of an object that has other attributes
// with their own handling.
func preferSubAttribute(prior, next types.Object, f fieldSpec) types.Object {
	if prior.IsNull() || prior.IsUnknown() || next.IsNull() || next.IsUnknown() {
		return next
	}
	attrs := maps.Clone(next.Attributes())
	attrs[f.tf] = preferField(prior.Attributes()[f.tf], attrs[f.tf], f)
	obj, d := types.ObjectValue(next.AttributeTypes(context.Background()), attrs)
	if d.HasError() {
		return next
	}
	return obj
}

// preferSpec reconciles an object built from spec (see keepEquivalent).
func preferSpec(prior, next types.Object, spec []fieldSpec) types.Object {
	if prior.IsNull() || prior.IsUnknown() || next.IsUnknown() {
		return next
	}
	if next.IsNull() {
		if specEmpty(prior.Attributes(), spec) {
			return prior
		}
		return next
	}
	attrs := make(map[string]attr.Value, len(spec))
	for _, f := range spec {
		attrs[f.tf] = preferField(prior.Attributes()[f.tf], next.Attributes()[f.tf], f)
	}
	obj, d := types.ObjectValue(specAttrTypes(spec), attrs)
	if d.HasError() {
		return next
	}
	return obj
}

func preferField(p, n attr.Value, f fieldSpec) attr.Value {
	if p == nil || p.IsNull() || p.IsUnknown() || n == nil || n.IsUnknown() {
		return n
	}
	if p.Equal(n) {
		return p
	}
	switch f.kind {
	case kindObject:
		return preferSpec(p.(types.Object), n.(types.Object), f.nested)
	case kindObjectList:
		pl, nl := p.(types.List), n.(types.List)
		if nl.IsNull() {
			if len(pl.Elements()) == 0 {
				return p
			}
			return n
		}
		if len(pl.Elements()) != len(nl.Elements()) {
			return n
		}
		elems := make([]attr.Value, len(nl.Elements()))
		for i, e := range nl.Elements() {
			elems[i] = preferSpec(pl.Elements()[i].(types.Object), e.(types.Object), f.nested)
		}
		list, d := types.ListValue(nl.ElementType(context.Background()), elems)
		if d.HasError() {
			return n
		}
		return list
	case kindJSON:
		if !n.IsNull() && equalJSONStrings(p.(types.String).ValueString(), n.(types.String).ValueString()) {
			return p
		}
	}
	if n.IsNull() && zeroEquivalent(p, f) {
		return p
	}
	return n
}

// specEmpty reports whether every attribute is null or a value app-srv doesn't store.
func specEmpty(attrs map[string]attr.Value, spec []fieldSpec) bool {
	for _, f := range spec {
		v := attrs[f.tf]
		if v == nil || v.IsNull() {
			continue
		}
		if f.kind == kindObject {
			if o, ok := v.(types.Object); ok && !o.IsUnknown() && specEmpty(o.Attributes(), f.nested) {
				continue
			}
			return false
		}
		if !zeroEquivalent(v, f) {
			return false
		}
	}
	return true
}

// zeroEquivalent reports whether p is a value app-srv returns as "not set": "" and [] always,
// false / 0 only for fields app-srv can't store them for (omitZero).
func zeroEquivalent(p attr.Value, f fieldSpec) bool {
	switch v := p.(type) {
	case types.String:
		return v.ValueString() == ""
	case types.List:
		return !v.IsUnknown() && len(v.Elements()) == 0
	case types.Bool:
		return f.omitZero && !v.IsUnknown() && !v.ValueBool()
	case types.Int64:
		return f.omitZero && !v.IsUnknown() && v.ValueInt64() == 0
	}
	return false
}

// equalJSONStrings compares two JSON documents semantically.
func equalJSONStrings(a, b string) bool {
	if a == b {
		return true
	}
	var av, bv any
	if json.Unmarshal([]byte(a), &av) != nil || json.Unmarshal([]byte(b), &bv) != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

// clientAuthConfigSpec is client_auth_config: the auth method plus the client keys / mTLS settings.
func clientAuthConfigSpec() []fieldSpec {
	return append([]fieldSpec{{tf: "token_endpoint_auth_method", json: "token_endpoint_auth_method", kind: kindString}}, clientAuthKeySpec...)
}

var guestLoginGroupsField = fieldSpec{tf: "allow_guest_login_groups", json: "allow_guest_login_groups", kind: kindObjectList,
	nested: guestLoginGroupSpec, description: "Groups and roles a user gets on guest login (requires `allow_guest_login`)."}

func guestLoginGroupsToClient(l types.List) []client.GuestLoginGroup {
	if l.IsNull() || l.IsUnknown() {
		return nil
	}
	items, _ := valueToJSON(l, guestLoginGroupsField)
	var out []client.GuestLoginGroup
	raw, err := json.Marshal(items)
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func guestLoginGroupsValue(groups []client.GuestLoginGroup) (attr.Value, diag.Diagnostics) {
	if len(groups) == 0 {
		return types.ListNull(types.ObjectType{AttrTypes: specAttrTypes(guestLoginGroupSpec)}), nil
	}
	raw, err := json.Marshal(groups)
	if err != nil {
		return nil, diag.Diagnostics{diag.NewErrorDiagnostic("Read app configuration failed", err.Error())}
	}
	var items []any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&items); err != nil {
		return nil, diag.Diagnostics{diag.NewErrorDiagnostic("Read app configuration failed", err.Error())}
	}
	return jsonToValue(items, guestLoginGroupsField)
}

// extraObjects lists the Optional + Computed top-level settings objects, with their client fields.
func (c *appConfigurationConfig) extraObjects() []struct {
	value *types.Object
	spec  []fieldSpec
} {
	return []struct {
		value *types.Object
		spec  []fieldSpec
	}{
		{&c.OIDCClientMetadata, oidcClientMetadataSpec},
		{&c.OptClientSettings, optClientSettingsSpec},
		{&c.PARConfig, parConfigSpec},
		{&c.DPoPConfig, dpopConfigSpec},
		{&c.CibaConfig, cibaConfigSpec},
		{&c.DeepLinkConfig, deepLinkConfigSpec},
		{&c.NativeToWebSSOSettings, nativeToWebSSOSpec},
	}
}

func extraClientTargets(m *client.AppConfigurationModel) []any {
	return []any{&m.OIDCClientMetadata, &m.OptClientSettings, &m.PARConfig, &m.DPoPConfig, &m.CibaConfig,
		&m.DeepLinkConfig, &m.NativeToWebSSOSettings}
}

// extraSettingsToModel copies the settings added for #2610 from plan / state into the request.
func (c *appConfigurationConfig) extraSettingsToModel(m *client.AppConfigurationModel) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ApplicationType = c.ApplicationType.ValueString()
	if !c.JweEnabled.IsNull() && !c.JweEnabled.IsUnknown() {
		v := c.JweEnabled.ValueBool()
		m.JweEnabled = &v
	}
	m.AuthorizationDetailsTypes = util.SetToStrings(c.AuthorizationDetailsTypes)
	targets := extraClientTargets(m)
	for i, o := range c.extraObjects() {
		jm := objectToJSON(*o.value, o.spec)
		if jm == nil {
			continue
		}
		// decodeInto allocates the pointer behind targets[i] (e.g. *client.PARConfig).
		if err := decodeInto(jm, targets[i]); err != nil {
			diags.AddError("Invalid app configuration", err.Error())
		}
	}
	return diags
}

// flattenExtraSettings sets the #2610 settings in state from the app-srv response.
func (c *appConfigurationConfig) flattenExtraSettings(m client.AppConfigurationModel) diag.Diagnostics {
	var diags diag.Diagnostics
	c.ApplicationType = stringOrNull(m.ApplicationType)
	c.JweEnabled = boolValueOrNull(m.JweEnabled)
	c.AuthorizationDetailsTypes = util.SetValueOrEmpty(m.AuthorizationDetailsTypes)
	sources := []any{m.OIDCClientMetadata, m.OptClientSettings, m.PARConfig, m.DPoPConfig, m.CibaConfig,
		m.DeepLinkConfig, m.NativeToWebSSOSettings}
	for i, o := range c.extraObjects() {
		obj, d := specObjectFromClient(sources[i], o.spec)
		diags.Append(d...)
		*o.value = obj
	}
	if isPublicClient(m) {
		// A public client can't have CIBA in app-srv: a stored value is the default the legacy API
		// gives every app (backchannel_token_delivery_mode poll). It's not shown, and the next update
		// removes it (client.dropLeftoverCiba), #2655.
		c.CibaConfig = types.ObjectNull(specAttrTypes(cibaConfigSpec))
	}
	return diags
}

// isPublicClient reports whether the app uses token_endpoint_auth_method none.
func isPublicClient(m client.AppConfigurationModel) bool {
	return m.ClientAuthConfig != nil && m.ClientAuthConfig.TokenEndpointAuthMethod == client.AuthMethodNone
}

// unknownPaths returns the JSON paths (prefix + field) of the attributes of obj that are unknown
// in the plan. The update keeps their stored value (client.AppConfigurationModel.KeepStored).
func unknownPaths(obj types.Object, spec []fieldSpec, prefix string) []string {
	if obj.IsNull() {
		return nil
	}
	if obj.IsUnknown() {
		return []string{strings.TrimSuffix(prefix, ".")}
	}
	var out []string
	for _, f := range spec {
		v, ok := obj.Attributes()[f.tf]
		if !ok || v.IsNull() {
			continue
		}
		if v.IsUnknown() {
			out = append(out, prefix+f.json)
			continue
		}
		if o, isObj := v.(types.Object); isObj && f.kind == kindObject {
			out = append(out, unknownPaths(o, f.nested, prefix+f.json+".")...)
		}
	}
	return out
}

// keepStoredPaths lists the settings unknown in the plan, so the update doesn't remove them.
func (c *appConfigurationConfig) keepStoredPaths() []string {
	var out []string
	out = append(out, unknownPaths(c.ClientAuthConfig, clientAuthConfigSpec(), "client_auth_config.")...)
	jsonNames := []string{"oidc_client_metadata", "opt_client_settings", "par_config", "dpop_config", "ciba_config",
		"deep_link_config", "native_to_web_sso_settings"}
	for i, o := range c.extraObjects() {
		out = append(out, unknownPaths(*o.value, o.spec, jsonNames[i]+".")...)
	}
	if c.AuthorizationDetailsTypes.IsUnknown() {
		out = append(out, "authorizationDetailsTypes")
	}
	if c.ClientDisplayName.IsUnknown() {
		out = append(out, "client_display_name")
	}
	if c.ApplicationMetaData.IsUnknown() {
		out = append(out, "application_meta_data")
	}
	if attrUnknown(c.OwnershipDetails, "description") {
		out = append(out, "owner_ship_details.description")
	}
	if attrUnknown(c.OwnershipDetails, "contacts") {
		out = append(out, "owner_ship_details.contacts")
	}
	if attrUnknown(c.AuthenticationSetup, "allow_guest_login_groups") {
		out = append(out, "authentication_setup.allow_guest_login_groups")
	}
	return out
}

func attrUnknown(obj types.Object, name string) bool {
	if obj.IsNull() || obj.IsUnknown() {
		return false
	}
	v, ok := obj.Attributes()[name]
	return ok && v.IsUnknown()
}
