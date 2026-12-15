package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func newMoveTestClient(t *testing.T, status int, body string) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token-srv/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"test-token","expires_in":3600,"token_type":"Bearer"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return &client.Client{
		AppConfiguration: client.NewAppConfigurationService(client.Config{
			BaseURL:     srv.URL,
			AccessToken: "test-token",
		}),
	}
}

func makeLegacyAppSourceState(t *testing.T, clientID *string) *tfsdk.State {
	t.Helper()
	ctx := context.Background()
	objType := resourceAppSchema.Type().TerraformType(ctx)
	vals := map[string]tftypes.Value{}
	for name, attr := range resourceAppSchema.Attributes {
		vals[name] = tftypes.NewValue(attr.GetType().TerraformType(ctx), nil)
	}
	if clientID != nil {
		vals["client_id"] = tftypes.NewValue(tftypes.String, *clientID)
	}
	return &tfsdk.State{
		Raw:    tftypes.NewValue(objType, vals),
		Schema: resourceAppSchema,
	}
}

func makeEmptyTargetState(t *testing.T, r *appConfigurationResource) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var sResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sResp)
	objType := sResp.Schema.Type().TerraformType(ctx)
	return tfsdk.State{
		Raw:    tftypes.NewValue(objType, nil),
		Schema: sResp.Schema,
	}
}

func TestMoveFromLegacyApp_Success(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{
		client: newMoveTestClient(t, http.StatusOK, `{"success":true,"status":200,"data":{"client_id":"app-123","client_name":"demo"}}`),
	}

	cid := "app-123"
	req := resource.MoveStateRequest{
		SourceTypeName:        "cidaas_app",
		SourceProviderAddress: "REGISTRY.TERRAFORM.IO/CIDAAS/CIDAAS",
		SourceState:           makeLegacyAppSourceState(t, &cid),
	}
	resp := resource.MoveStateResponse{
		TargetState: makeEmptyTargetState(t, r),
	}

	r.moveFromLegacyApp(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}

	var got appConfigurationConfig
	diags := resp.TargetState.Get(ctx, &got)
	if diags.HasError() {
		t.Fatalf("TargetState.Get: %v", diags)
	}
	if got.ClientID.ValueString() != "app-123" {
		t.Fatalf("expected client_id app-123, got %q", got.ClientID.ValueString())
	}
	if !got.ClientSecret.IsNull() {
		t.Fatalf("expected client_secret to remain null, got %v", got.ClientSecret)
	}
	if !got.ClientName.IsNull() {
		t.Fatalf("expected client_name to remain null before Read, got %v", got.ClientName)
	}
}

func TestMoveFromLegacyApp_WrongSourceIgnored(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "app-123"

	cases := []struct {
		name     string
		typeName string
		provider string
	}{
		{name: "wrong type", typeName: "cidaas_role", provider: "registry.terraform.io/cidaas/cidaas"},
		{name: "wrong provider", typeName: "cidaas_app", provider: "registry.terraform.io/other/cidaas"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := resource.MoveStateRequest{
				SourceTypeName:        tc.typeName,
				SourceProviderAddress: tc.provider,
				SourceState:           makeLegacyAppSourceState(t, &cid),
			}
			resp := resource.MoveStateResponse{
				TargetState: makeEmptyTargetState(t, r),
			}
			r.moveFromLegacyApp(ctx, req, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			if !resp.TargetState.Raw.IsNull() {
				t.Fatalf("expected TargetState to remain untouched, got %v", resp.TargetState.Raw)
			}
		})
	}
}

func TestMoveFromLegacyApp_EmptyClientIDError(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}

	for _, cid := range []*string{nil, strPtr("")} {
		req := resource.MoveStateRequest{
			SourceTypeName:        "cidaas_app",
			SourceProviderAddress: "registry.terraform.io/cidaas/cidaas",
			SourceState:           makeLegacyAppSourceState(t, cid),
		}
		resp := resource.MoveStateResponse{
			TargetState: makeEmptyTargetState(t, r),
		}
		r.moveFromLegacyApp(ctx, req, &resp)
		if !resp.Diagnostics.HasError() {
			t.Fatalf("expected error diagnostic for empty/null client_id")
		}
	}
}

func TestMoveFromLegacyApp_APIErrors(t *testing.T) {
	ctx := context.Background()
	cid := "missing-app"

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "404 not found", status: http.StatusNotFound, body: `{"success":false,"status":404,"error":{"code":"APP10001","message":"not found"}}`},
		{name: "403 APP10023", status: http.StatusForbidden, body: `{"success":false,"status":403,"error":{"code":"APP10023","message":"forbidden"}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &appConfigurationResource{
				client: newMoveTestClient(t, tc.status, tc.body),
			}
			req := resource.MoveStateRequest{
				SourceTypeName:        "cidaas_app",
				SourceProviderAddress: "registry.terraform.io/cidaas/cidaas",
				SourceState:           makeLegacyAppSourceState(t, &cid),
			}
			resp := resource.MoveStateResponse{
				TargetState: makeEmptyTargetState(t, r),
			}
			r.moveFromLegacyApp(ctx, req, &resp)
			if !resp.Diagnostics.HasError() {
				t.Fatalf("expected error diagnostic for %s", tc.name)
			}
		})
	}
}

func TestAppConfigurationSchema_NoRequiresReplace(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	var sResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sResp)

	for name, attr := range sResp.Schema.Attributes {
		if hasRequiresReplace(attr) {
			t.Fatalf("attribute %q must not use RequiresReplace", name)
		}
	}
}

func hasRequiresReplace(attr schema.Attribute) bool {
	v := reflect.ValueOf(attr)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return false
	}
	f := v.FieldByName("PlanModifiers")
	if !f.IsValid() {
		return false
	}
	for i := 0; i < f.Len(); i++ {
		pm := f.Index(i).Interface()
		if strings.Contains(reflect.TypeOf(pm).String(), "RequiresReplace") {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }
