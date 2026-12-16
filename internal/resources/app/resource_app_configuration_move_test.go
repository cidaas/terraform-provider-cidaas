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

const (
	legacyProvider    = "registry.terraform.io/cidaas/cidaas"
	appNotFoundBody   = `{"success":false,"status":404,"error":{"code":"APP10001","message":"not found"}}`
	appForbiddenBody  = `{"success":false,"status":403,"error":{"code":"APP10023","message":"forbidden"}}`
	appMovedReadError = "App moved from cidaas_app not found"
)

// newPrivate returns an initialized private-state value for a framework request/response field
// (the framework's type lives in an internal package; inference lets the test create one).
func newPrivate[T any](_ *T) *T { return new(T) }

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

// makeLegacyAppSourceState builds the SourceState the framework passes to the mover: the raw
// cidaas_app state decoded with the mover's SourceSchema (client_id only).
func makeLegacyAppSourceState(t *testing.T, clientID *string) *tfsdk.State {
	t.Helper()
	ctx := context.Background()
	objType := legacyAppMoveSourceSchema.Type().TerraformType(ctx)
	val := tftypes.NewValue(tftypes.String, nil)
	if clientID != nil {
		val = tftypes.NewValue(tftypes.String, *clientID)
	}
	return &tfsdk.State{
		Raw:    tftypes.NewValue(objType, map[string]tftypes.Value{"client_id": val}),
		Schema: legacyAppMoveSourceSchema,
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

func newMoveResponse(t *testing.T, r *appConfigurationResource) resource.MoveStateResponse {
	t.Helper()
	resp := resource.MoveStateResponse{TargetState: makeEmptyTargetState(t, r)}
	resp.TargetPrivate = newPrivate(resp.TargetPrivate)
	return resp
}

func moveRequest(t *testing.T, typeName, provider string, clientID *string) resource.MoveStateRequest {
	t.Helper()
	return resource.MoveStateRequest{
		SourceTypeName:        typeName,
		SourceProviderAddress: provider,
		SourceState:           makeLegacyAppSourceState(t, clientID),
	}
}

// readAfter runs Read with the state and private data of a previous step (move or read).
func readAfter(t *testing.T, r *appConfigurationResource, state tfsdk.State, private privateData) resource.ReadResponse {
	t.Helper()
	ctx := context.Background()
	req := resource.ReadRequest{State: state}
	req.Private = newPrivate(req.Private)
	if private != nil {
		for _, key := range []string{movedFromLegacyAppKey, settingsReadKey} {
			if v, _ := private.GetKey(ctx, key); len(v) > 0 {
				if d := req.Private.SetKey(ctx, key, v); d.HasError() {
					t.Fatalf("SetKey %s: %v", key, d)
				}
			}
		}
	}
	resp := resource.ReadResponse{State: state, Private: req.Private}
	r.Read(ctx, req, &resp)
	return resp
}

func hasKey(t *testing.T, p privateData, key string) bool {
	t.Helper()
	v, _ := p.GetKey(context.Background(), key)
	return len(v) > 0
}

func TestMoveFromLegacyApp_Success(t *testing.T) {
	ctx := context.Background()
	cid := "app-123"
	// Published Registry address (any case) + terraform-plugin-testing default (hashicorp/<name>).
	for _, provider := range []string{
		"REGISTRY.TERRAFORM.IO/CIDAAS/CIDAAS",
		legacyProvider,
		"registry.terraform.io/hashicorp/cidaas",
	} {
		t.Run(provider, func(t *testing.T) {
			r := &appConfigurationResource{}
			resp := newMoveResponse(t, r)
			r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", provider, &cid), &resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			var got appConfigurationConfig
			if diags := resp.TargetState.Get(ctx, &got); diags.HasError() {
				t.Fatalf("TargetState.Get: %v", diags)
			}
			if got.ClientID.ValueString() != cid {
				t.Fatalf("client_id = %q, want %q", got.ClientID.ValueString(), cid)
			}
			// Only client_id is moved; Read loads the rest. The secret is never written by the mover.
			if !got.ClientSecret.IsNull() || !got.ClientSecrets.IsNull() {
				t.Fatalf("client_secret(s) must stay null, got %v / %v", got.ClientSecret, got.ClientSecrets)
			}
			if !got.ClientName.IsNull() || !got.ClientType.IsNull() {
				t.Fatalf("other attributes must stay null before Read, got %v / %v", got.ClientName, got.ClientType)
			}
			if !hasKey(t, resp.TargetPrivate, movedFromLegacyAppKey) {
				t.Fatalf("private key %q must be set by the mover", movedFromLegacyAppKey)
			}
			// Without app_settings_read, a -refresh=false plan can't plan nulls over stored settings.
			if hasKey(t, resp.TargetPrivate, settingsReadKey) {
				t.Fatalf("private key %q must not be set by the mover", settingsReadKey)
			}
		})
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

func TestMoveFromLegacyApp_TrimsClientID(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "  app-123 "
	resp := newMoveResponse(t, r)
	r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", legacyProvider, &cid), &resp)
	var got appConfigurationConfig
	resp.Diagnostics.Append(resp.TargetState.Get(ctx, &got)...)
	if resp.Diagnostics.HasError() || got.ClientID.ValueString() != "app-123" {
		t.Fatalf("client_id = %q, diags %v", got.ClientID.ValueString(), resp.Diagnostics)
	}
}

func TestIsCidaasProviderAddress(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"registry.terraform.io/cidaas/cidaas", true},
		{"REGISTRY.TERRAFORM.IO/CIDAAS/CIDAAS", true},
		{"terraform.example.com/cidaas/cidaas", true},    // mirror / private registry
		{"registry.terraform.io/hashicorp/cidaas", true}, // only via extraProviderNamespaces (test hook)
		{"registry.terraform.io/other/cidaas", false},
		{"registry.terraform.io/cidaas/other", false},
		{"cidaas", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isCidaasProviderAddress(tc.addr); got != tc.want {
			t.Fatalf("isCidaasProviderAddress(%q)=%v want %v", tc.addr, got, tc.want)
		}
	}
}

// TestIsCidaasProviderAddress_ProductionNamespaces: the provider binary (no test hook) only accepts
// the cidaas namespace, not the in-process test namespace.
func TestIsCidaasProviderAddress_ProductionNamespaces(t *testing.T) {
	saved := extraProviderNamespaces
	extraProviderNamespaces = nil
	t.Cleanup(func() { extraProviderNamespaces = saved })
	if isCidaasProviderAddress("registry.terraform.io/hashicorp/cidaas") {
		t.Fatal("hashicorp/cidaas must not be accepted without the test hook")
	}
	if !isCidaasProviderAddress("registry.terraform.io/cidaas/cidaas") {
		t.Fatal("cidaas/cidaas must be accepted")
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
		{name: "wrong type", typeName: "cidaas_role", provider: legacyProvider},
		{name: "wrong provider", typeName: "cidaas_app", provider: "registry.terraform.io/other/cidaas"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := newMoveResponse(t, r)
			r.moveFromLegacyApp(ctx, moveRequest(t, tc.typeName, tc.provider, &cid), &resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			if !resp.TargetState.Raw.IsNull() {
				t.Fatalf("expected TargetState to remain untouched, got %v", resp.TargetState.Raw)
			}
			if hasKey(t, resp.TargetPrivate, movedFromLegacyAppKey) {
				t.Fatal("private marker must not be set for a source the mover doesn't handle")
			}
		})
	}
}

func TestMoveFromLegacyApp_EmptyClientIDError(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}

	for _, cid := range []*string{nil, strPtr(""), strPtr("   ")} {
		resp := newMoveResponse(t, r)
		r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", legacyProvider, cid), &resp)
		if !resp.Diagnostics.HasError() {
			t.Fatalf("expected error diagnostic for empty/null client_id %v", cid)
		}
		if !resp.TargetState.Raw.IsNull() {
			t.Fatal("TargetState must stay empty on error")
		}
	}
}

// TestMoveFromLegacyApp_NilSourceState: when the framework can't decode the legacy state with the
// SourceSchema it passes SourceState == nil. The mover must return an error, not panic.
func TestMoveFromLegacyApp_NilSourceState(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	resp := newMoveResponse(t, r)
	req := resource.MoveStateRequest{SourceTypeName: "cidaas_app", SourceProviderAddress: legacyProvider}

	r.moveFromLegacyApp(ctx, req, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected an error diagnostic for a nil SourceState")
	}
	if !strings.Contains(resp.Diagnostics[0].Detail(), "terraform import cidaas_app_configuration") {
		t.Fatalf("error should point to state rm + import, got %q", resp.Diagnostics[0].Detail())
	}
	if !resp.TargetState.Raw.IsNull() {
		t.Fatal("TargetState must stay empty on error")
	}
}

// TestLegacyAppMoveSourceSchema_ClientIDOnly guards the decoding contract: only client_id is
// read, so a type change of any other legacy attribute can't drop SourceState.
func TestLegacyAppMoveSourceSchema_ClientIDOnly(t *testing.T) {
	if got := len(legacyAppMoveSourceSchema.Attributes); got != 1 {
		t.Fatalf("source schema must only contain client_id, has %d attributes", got)
	}
	if _, ok := legacyAppMoveSourceSchema.Attributes["client_id"].(schema.StringAttribute); !ok {
		t.Fatal("source schema client_id must be a string attribute")
	}
}

// TestRead_NotFoundRemovesResource: without a move, a missing app is removed from state as before
// (Terraform then plans a create). The move must not change this for existing resources.
func TestRead_NotFoundRemovesResource(t *testing.T) {
	r := &appConfigurationResource{client: newAppTestClient(t, http.StatusNotFound, appNotFoundBody)}
	resp := readAfter(t, r, makeReadState(t, r, "missing-app"), nil)
	if resp.Diagnostics.HasError() {
		t.Fatalf("404 without a move must not error, got %v", resp.Diagnostics)
	}
	if !resp.State.Raw.IsNull() {
		t.Fatal("404 without a move must remove the resource from state")
	}
}

// TestMoveThenRead_MissingAppErrors is the production seam: MoveState (no client) then Read 404.
func TestMoveThenRead_MissingAppErrors(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "missing-after-move"
	moveResp := newMoveResponse(t, r)
	r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", legacyProvider, &cid), &moveResp)
	if moveResp.Diagnostics.HasError() {
		t.Fatalf("move: %v", moveResp.Diagnostics)
	}

	r.client = newAppTestClient(t, http.StatusNotFound, appNotFoundBody)
	readResp := readAfter(t, r, moveResp.TargetState, moveResp.TargetPrivate)
	if !readResp.Diagnostics.HasError() {
		t.Fatal("expected Read error after move when app is missing")
	}
	if got := readResp.Diagnostics[0].Summary(); got != appMovedReadError {
		t.Fatalf("unexpected summary %q", got)
	}
	if readResp.State.Raw.IsNull() {
		t.Fatal("404 after move must not RemoveResource (that would plan a create)")
	}
	if !hasKey(t, readResp.Private, movedFromLegacyAppKey) {
		t.Fatal("marker must stay set so the next plan checks again")
	}
}

// TestMoveThenRead_ForbiddenErrors: 403 APP10023 after a move fails too (no create).
func TestMoveThenRead_ForbiddenErrors(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "forbidden-app"
	moveResp := newMoveResponse(t, r)
	r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", legacyProvider, &cid), &moveResp)

	r.client = newAppTestClient(t, http.StatusForbidden, appForbiddenBody)
	readResp := readAfter(t, r, moveResp.TargetState, moveResp.TargetPrivate)
	if !readResp.Diagnostics.HasError() {
		t.Fatal("expected error diagnostic for 403")
	}
	if readResp.State.Raw.IsNull() {
		t.Fatal("expected state to remain on 403")
	}
}

// TestMoveThenRead_FoundClearsMarker: the first successful Read after the move loads the app and
// clears the marker, so later 404s behave like for any other resource.
func TestMoveThenRead_FoundClearsMarker(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	cid := "app-123"
	moveResp := newMoveResponse(t, r)
	r.moveFromLegacyApp(ctx, moveRequest(t, "cidaas_app", legacyProvider, &cid), &moveResp)

	r.client = newAppTestClient(t, http.StatusOK, `{"success":true,"status":200,"data":{
		"client_id":"app-123","client_name":"Moved App","client_type":"NON_INTERACTIVE",
		"grant_types":["client_credentials"],
		"owner_ship_details":{"company_name":"Co","company_address":"Addr","company_website":"https://example.com"},
		"client_auth_config":{"token_endpoint_auth_method":"client_secret_basic"},
		"client_secrets":[{"secret_id":"s1","client_secret":"legacy-secret","client_secret_issued_at":"2026-01-01T00:00:00Z"}]}}`)
	readResp := readAfter(t, r, moveResp.TargetState, moveResp.TargetPrivate)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", readResp.Diagnostics)
	}
	if hasKey(t, readResp.Private, movedFromLegacyAppKey) {
		t.Fatal("marker must be cleared after a successful Read")
	}
	if !hasKey(t, readResp.Private, settingsReadKey) {
		t.Fatalf("%q must be set after Read", settingsReadKey)
	}
	var got appConfigurationConfig
	readResp.Diagnostics.Append(readResp.State.Get(ctx, &got)...)
	if got.ClientName.ValueString() != "Moved App" || got.ClientSecret.ValueString() != "legacy-secret" {
		t.Fatalf("Read must load the app from app-srv, got name %q secret %q", got.ClientName.ValueString(), got.ClientSecret.ValueString())
	}

	// After the marker is gone, a 404 is handled like for any other resource.
	r.client = newAppTestClient(t, http.StatusNotFound, appNotFoundBody)
	again := readAfter(t, r, readResp.State, readResp.Private)
	if again.Diagnostics.HasError() || !again.State.Raw.IsNull() {
		t.Fatalf("404 after a completed move must remove the resource, diags %v", again.Diagnostics)
	}
}

func TestRead_ForbiddenErrors(t *testing.T) {
	r := &appConfigurationResource{client: newAppTestClient(t, http.StatusForbidden, appForbiddenBody)}
	resp := readAfter(t, r, makeReadState(t, r, "forbidden-app"), nil)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected error diagnostic for 403")
	}
	if resp.State.Raw.IsNull() {
		t.Fatal("expected state to remain on 403")
	}
}

// TestAppConfigurationSchema_NoRequiresReplace: a RequiresReplace on any attribute (nested ones
// included) would turn a diff after the move into destroy + create of the app.
func TestAppConfigurationSchema_NoRequiresReplace(t *testing.T) {
	r := &appConfigurationResource{}
	var sResp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &sResp)

	var walk func(prefix string, attrs map[string]schema.Attribute)
	walk = func(prefix string, attrs map[string]schema.Attribute) {
		for name, attr := range attrs {
			if hasRequiresReplace(attr) {
				t.Errorf("attribute %q must not use RequiresReplace", prefix+name)
			}
			if nested := nestedAttributes(attr); nested != nil {
				walk(prefix+name+".", nested)
			}
		}
	}
	walk("", sResp.Schema.Attributes)
}

func hasRequiresReplace(attr schema.Attribute) bool {
	v := reflect.Indirect(reflect.ValueOf(attr))
	if v.Kind() != reflect.Struct {
		return false
	}
	f := v.FieldByName("PlanModifiers")
	if !f.IsValid() {
		return false
	}
	for i := 0; i < f.Len(); i++ {
		if strings.Contains(strings.ToLower(reflect.TypeOf(f.Index(i).Interface()).String()), "requiresreplace") {
			return true
		}
	}
	return false
}

// nestedAttributes returns the child attributes of a nested attribute, or nil.
func nestedAttributes(attr schema.Attribute) map[string]schema.Attribute {
	switch a := attr.(type) {
	case schema.SingleNestedAttribute:
		return a.Attributes
	case schema.ListNestedAttribute:
		return a.NestedObject.Attributes
	case schema.SetNestedAttribute:
		return a.NestedObject.Attributes
	case schema.MapNestedAttribute:
		return a.NestedObject.Attributes
	}
	return nil
}

func strPtr(s string) *string { return &s }

// TestRead_AppWithoutOwnershipDetails: Read (and so import) of an app without owner_ship_details
// works and leaves ownership_details null. It used to fail with a value conversion error.
func TestRead_AppWithoutOwnershipDetails(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{client: newAppTestClient(t, http.StatusOK, `{"success":true,"status":200,"data":{
		"client_id":"no-owner","client_name":"No Owner","client_type":"NON_INTERACTIVE",
		"grant_types":["client_credentials"],
		"client_auth_config":{"token_endpoint_auth_method":"client_secret_basic"},
		"client_secrets":[{"secret_id":"s1","client_secret":"sec","client_secret_issued_at":"2026-01-01T00:00:00Z"}]}}`)}
	resp := readAfter(t, r, makeReadState(t, r, "no-owner"), nil)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
	var got appConfigurationConfig
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if resp.Diagnostics.HasError() || !got.OwnershipDetails.IsNull() || got.ClientName.ValueString() != "No Owner" {
		t.Fatalf("state: ownership %v name %q diags %v", got.OwnershipDetails, got.ClientName.ValueString(), resp.Diagnostics)
	}
}

// TestModifyPlan_RefreshRequiredAfterMove: with -refresh=false right after a move, Read hasn't run
// and the marker is still set; the plan must stop with a clear error instead of planning a guessed
// update (live test on test-qc-prod: "inconsistent result after apply" for owner / signing_key_config).
func TestModifyPlan_RefreshRequiredAfterMove(t *testing.T) {
	ctx := context.Background()
	r := &appConfigurationResource{}
	state := makeReadState(t, r, "moved-app")
	for _, moved := range []bool{true, false} {
		req := resource.ModifyPlanRequest{
			State:  state,
			Plan:   tfsdk.Plan{Raw: state.Raw, Schema: state.Schema},
			Config: tfsdk.Config{Raw: state.Raw, Schema: state.Schema},
		}
		req.Private = newPrivate(req.Private)
		if moved {
			if d := req.Private.SetKey(ctx, movedFromLegacyAppKey, movedFromLegacyAppValue); d.HasError() {
				t.Fatal(d)
			}
		}
		resp := resource.ModifyPlanResponse{Plan: req.Plan}
		r.ModifyPlan(ctx, req, &resp)
		found := false
		for _, d := range resp.Diagnostics {
			if d.Summary() == "Refresh required after moving from cidaas_app" {
				found = true
			}
		}
		if found != moved {
			t.Fatalf("moved=%v: refresh-required error present = %v (diags %v)", moved, found, resp.Diagnostics)
		}
	}
}
