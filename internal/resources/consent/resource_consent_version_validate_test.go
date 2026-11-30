package consent

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var unknownString = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)

func str(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }

var nullString = tftypes.NewValue(tftypes.String, nil)

// consentVersionValidateConfig builds a cidaas_consent_version configuration for ValidateConfig.
func consentVersionValidateConfig(t *testing.T, consentType tftypes.Value, locales []map[string]tftypes.Value, scopes, requiredFields bool) tfsdk.Config {
	t.Helper()
	ctx := context.Background()
	objType := consentversionSchema.Type().TerraformType(ctx).(tftypes.Object)
	localeType := objType.AttributeTypes["consent_locales"].(tftypes.Set).ElementType
	elems := make([]tftypes.Value, 0, len(locales))
	for _, l := range locales {
		vals := map[string]tftypes.Value{"content": nullString, "locale": nullString, "url": nullString}
		for k, v := range l {
			vals[k] = v
		}
		elems = append(elems, tftypes.NewValue(localeType, vals))
	}
	strSet := func(set bool) tftypes.Value {
		if !set {
			return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, nil)
		}
		return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{str("openid")})
	}
	vals := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(typ, nil)
	}
	vals["version"] = tftypes.NewValue(tftypes.Number, 1)
	vals["consent_id"] = str("consent-1")
	vals["consent_type"] = consentType
	vals["consent_locales"] = tftypes.NewValue(objType.AttributeTypes["consent_locales"], elems)
	vals["scopes"] = strSet(scopes)
	vals["required_fields"] = strSet(requiredFields)
	return tfsdk.Config{Schema: consentversionSchema, Raw: tftypes.NewValue(objType, vals)}
}

// #2676: values not known at validation time (input variables, other resources) must not be
// reported as missing; null / "" and known duplicates still are.
func TestConsentVersionValidateConfig(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		consentType    tftypes.Value
		locales        []map[string]tftypes.Value
		scopes         bool
		requiredFields bool
		wantErr        string // "" = no error
	}{
		{"unknown url", str(URL), []map[string]tftypes.Value{{"locale": str("de"), "content": str("text"), "url": unknownString}}, false, false, ""},
		{"known url", str(URL), []map[string]tftypes.Value{{"locale": str("de"), "content": str("text"), "url": str("https://example.com")}}, false, false, ""},
		{"null url", str(URL), []map[string]tftypes.Value{{"locale": str("de"), "content": str("text")}}, false, false, "consent_locales.url' is required"},
		{"empty url", str(URL), []map[string]tftypes.Value{{"locale": str("de"), "content": str("text"), "url": str("")}}, false, false, "consent_locales.url' is required"},
		{"unknown content (SCOPES)", str(SCOPES), []map[string]tftypes.Value{{"locale": str("de"), "content": unknownString}}, true, true, ""},
		{"null content (SCOPES)", str(SCOPES), []map[string]tftypes.Value{{"locale": str("de")}}, true, true, "consent_locales.content' is required"},
		{"empty content (SCOPES)", str(SCOPES), []map[string]tftypes.Value{{"locale": str("de"), "content": str("")}}, true, true, "consent_locales.content' is required"},
		{"unknown consent_type", unknownString, []map[string]tftypes.Value{{"locale": str("de")}}, false, false, ""},
		{"two unknown locales", str(URL), []map[string]tftypes.Value{
			{"locale": unknownString, "content": str("a"), "url": str("https://a.example.com")},
			{"locale": unknownString, "content": str("b"), "url": str("https://b.example.com")},
		}, false, false, ""},
		{"duplicate known locale", str(URL), []map[string]tftypes.Value{
			{"locale": str("de"), "content": str("a"), "url": str("https://a.example.com")},
			{"locale": str("de"), "content": str("b"), "url": str("https://b.example.com")},
		}, false, false, "Duplicate locale"},
		{"duplicate locale, other casing (#2653)", str(URL), []map[string]tftypes.Value{
			{"locale": str("de-DE"), "content": str("a"), "url": str("https://a.example.com")},
			{"locale": str("de-de"), "content": str("b"), "url": str("https://b.example.com")},
		}, false, false, "Duplicate locale"},
	}
	r := &ConsentVersionResource{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := resource.ValidateConfigRequest{Config: consentVersionValidateConfig(t, tc.consentType, tc.locales, tc.scopes, tc.requiredFields)}
			resp := &resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), req, resp)
			var msgs []string
			for _, d := range resp.Diagnostics.Errors() {
				msgs = append(msgs, d.Summary()+": "+d.Detail())
			}
			got := strings.Join(msgs, "\n")
			switch {
			case tc.wantErr == "" && got != "":
				t.Fatalf("unexpected error: %s", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Fatalf("want error containing %q, got %q", tc.wantErr, got)
			}
		})
	}
}
