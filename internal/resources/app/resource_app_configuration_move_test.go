package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func newAppTestClient(t *testing.T, status int, body string) *client.Client {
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

func makeReadState(t *testing.T, r *appConfigurationResource, clientID string) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	state := makeEmptyTargetState(t, r)
	diags := state.SetAttribute(ctx, path.Root("client_id"), clientID)
	if diags.HasError() {
		t.Fatalf("state.SetAttribute: %v", diags)
	}
	return state
}

func TestMoveFromLegacyApp_Success(t *testing.T) {
	ctx := context.Background()
	cid := "app-123"
	// Published Registry address + terraform-plugin-testing default (hashicorp/<name>).
	for _, provider := range []string{
		"REGISTRY.TERRAFORM.IO/CIDAAS/CIDAAS",
		"registry.terraform.io/hashicorp/cidaas",
	} {
		t.Run(provider, func(t *testing.T) {
			r := &appConfigurationResource{}
			req := resource.MoveStateRequest{
				SourceTypeName:        "cidaas_app",
				SourceProviderAddress: provider,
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
		})
	}
}

func TestIsCidaasProviderAddress(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"registry.terraform.io/cidaas/cidaas", true},
		{"REGISTRY.TERRAFORM.IO/CIDAAS/CIDAAS", true},
		{"registry.terraform.io/hashicorp/cidaas", true},
		{"registry.terraform.io/other/cidaas", false},
		{"cidaas", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isCidaasProviderAddress(tc.addr); got != tc.want {
			t.Fatalf("isCidaasProviderAddress(%q)=%v want %v", tc.addr, got, tc.want)
		}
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

	for _, cid := range []*string{nil, strPtr(""), strPtr("   ")} {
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

func TestRead_NotFoundErrors(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{
		client: newAppTestClient(t, http.StatusNotFound, `{"success":false,"status":404,"error":{"code":"APP10001","message":"not found"}}`),
	}
	state := makeReadState(t, r, "missing-app")
	resp := resource.ReadResponse{State: state}

	r.Read(ctx, resource.ReadRequest{State: state}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected error diagnostic for non-moved 404: %v", resp.Diagnostics)
	}
	if !resp.State.Raw.IsNull() {
		t.Fatal("expected non-moved 404 to RemoveResource from state")
	}
}

func TestDelete_NotFoundSucceeds(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{
		client: newAppTestClient(t, http.StatusNotFound, `{"success":false,"status":404,"error":"Invalid clientId Info","code":"APP10012"}`),
	}
	state := makeReadState(t, r, "already-gone")
	resp := resource.DeleteResponse{}

	r.Delete(ctx, resource.DeleteRequest{State: state}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Delete must treat 404 as success, got: %v", resp.Diagnostics)
	}
}

type stubPrivateState map[string][]byte

func (s stubPrivateState) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return s[key], nil
}

func TestIsMovedFromLegacyApp(t *testing.T) {
	ctx := context.Background()
	if isMovedFromLegacyApp(ctx, nil) {
		t.Fatal("expected false for nil private state")
	}
	if isMovedFromLegacyApp(ctx, stubPrivateState{}) {
		t.Fatal("expected false when key is absent")
	}
	if !isMovedFromLegacyApp(ctx, stubPrivateState{movedFromLegacyAppKey: []byte("true")}) {
		t.Fatal("expected true when moved_from_legacy_app key is set")
	}
}

// TestMoveThenRead_MissingAppErrors verifies MoveState succeeds with client_id only when no API client is configured.
func TestMoveThenRead_MissingAppErrors(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "missing-after-move"
	moveReq := resource.MoveStateRequest{
		SourceTypeName:        "cidaas_app",
		SourceProviderAddress: "registry.terraform.io/cidaas/cidaas",
		SourceState:           makeLegacyAppSourceState(t, &cid),
	}
	moveResp := resource.MoveStateResponse{TargetState: makeEmptyTargetState(t, r)}
	r.moveFromLegacyApp(ctx, moveReq, &moveResp)
	if moveResp.Diagnostics.HasError() {
		t.Fatalf("move: %v", moveResp.Diagnostics)
	}
	if moveResp.TargetState.Raw.IsNull() {
		t.Fatal("expected TargetState to be set with client_id")
	}
}

func TestRead_ForbiddenErrors(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{
		client: newAppTestClient(t, http.StatusForbidden, `{"success":false,"status":403,"error":{"code":"APP10023","message":"forbidden"}}`),
	}
	state := makeReadState(t, r, "forbidden-app")
	resp := resource.ReadResponse{State: state}

	r.Read(ctx, resource.ReadRequest{State: state}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected error diagnostic for 403")
	}
	if resp.State.Raw.IsNull() {
		t.Fatal("expected state to remain on 403")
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
	if f.IsValid() {
		for i := 0; i < f.Len(); i++ {
			pm := f.Index(i).Interface()
			if strings.Contains(reflect.TypeOf(pm).String(), "RequiresReplace") {
				return true
			}
		}
	}
	if hasRequiresReplaceInAttrMap(v.FieldByName("Attributes")) {
		return true
	}
	if nestedObj := v.FieldByName("NestedObject"); nestedObj.IsValid() && nestedObj.Kind() == reflect.Struct {
		if hasRequiresReplaceInAttrMap(nestedObj.FieldByName("Attributes")) {
			return true
		}
	}
	return false
}

func hasRequiresReplaceInAttrMap(attrs reflect.Value) bool {
	if !attrs.IsValid() || attrs.Kind() != reflect.Map {
		return false
	}
	iter := attrs.MapRange()
	for iter.Next() {
		if child, ok := iter.Value().Interface().(schema.Attribute); ok && hasRequiresReplace(child) {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }
