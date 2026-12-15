package app

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	providerName          = "cidaas"
	providerNamespace     = "cidaas"
	legacyAppResourceType = "cidaas_app"
	clientIDAttr          = "client_id"
	// movedFromLegacyAppKey marks, in private state, a cidaas_app_configuration that a `moved`
	// block took over from cidaas_app and that has not been read from app-srv yet. Read uses it to
	// fail instead of planning a create when the app is missing, and clears it after the first
	// successful read. Resources that were never moved don't carry the key, so their behaviour is
	// unchanged.
	movedFromLegacyAppKey = "moved_from_legacy_app"
)

var movedFromLegacyAppValue = []byte(`true`)

// extraProviderNamespaces are further accepted source namespaces besides providerNamespace. It is
// empty in the provider binary; the package's tests add "hashicorp", the namespace
// terraform-plugin-testing gives in-process providers (resource_app_configuration_move_hooks_test.go).
// Test-only: never set it in non-test code, or other providers' resources could be moved.
var extraProviderNamespaces []string

type privateStateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

// isMovedFromLegacyApp reports whether the state was moved from cidaas_app and not read since.
func isMovedFromLegacyApp(ctx context.Context, private privateStateGetter) bool {
	if private == nil {
		return false
	}
	v, _ := private.GetKey(ctx, movedFromLegacyAppKey)
	return len(v) > 0
}

// legacyAppMoveSourceSchema reads only client_id from a cidaas_app state. The framework ignores
// attributes that are not in this schema, so legacy states written by any older provider version
// decode, even when other attributes changed type since (with the full resourceAppSchema the
// framework would drop SourceState on such a mismatch).
var legacyAppMoveSourceSchema = schema.Schema{
	Attributes: map[string]schema.Attribute{
		clientIDAttr: schema.StringAttribute{Optional: true},
	},
}

// MoveState registers the state mover from legacy cidaas_app to cidaas_app_configuration (#2655).
func (r *appConfigurationResource) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{
		{
			SourceSchema: &legacyAppMoveSourceSchema,
			StateMover:   r.moveFromLegacyApp,
		},
	}
}

// isCidaasProviderAddress reports whether addr is this provider.
// Published installs use registry.terraform.io/cidaas/cidaas (mirrors and private registries keep
// the namespace/name). Other namespaces only when listed in extraProviderNamespaces (tests).
func isCidaasProviderAddress(addr string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(addr)), "/")
	if len(parts) < 3 {
		return false
	}
	name, ns := parts[len(parts)-1], parts[len(parts)-2]
	return name == providerName && (ns == providerNamespace || slices.Contains(extraProviderNamespaces, ns))
}

// moveFromLegacyApp copies only client_id. MoveResourceState runs without the resource's
// Configure, so there is no API client here: the following Read loads the full state from
// GET /app-srv/apps/{client_id}, and fails if the app is missing (see movedFromLegacyAppKey).
func (r *appConfigurationResource) moveFromLegacyApp(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	if req.SourceTypeName != legacyAppResourceType || !isCidaasProviderAddress(req.SourceProviderAddress) {
		return // not ours: Terraform reports the move as unsupported
	}

	if req.SourceState == nil {
		resp.Diagnostics.AddError(
			"Cannot move cidaas_app state",
			"The cidaas_app state could not be read, so the move was stopped and nothing was changed. "+
				"Migrate without the moved block instead: run `terraform state rm cidaas_app.<name>`, then "+
				"`terraform import cidaas_app_configuration.<name> <client_id>`.",
		)
		return
	}

	var clientID types.String
	resp.Diagnostics.Append(req.SourceState.GetAttribute(ctx, path.Root(clientIDAttr), &clientID)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := strings.TrimSpace(clientID.ValueString())
	if clientID.IsNull() || clientID.IsUnknown() || id == "" {
		resp.Diagnostics.AddError(
			"Cannot move cidaas_app state",
			"The cidaas_app state has no client_id. Import the app instead: "+
				"`terraform import cidaas_app_configuration.<name> <client_id>`.",
		)
		return
	}

	resp.Diagnostics.Append(resp.TargetState.SetAttribute(ctx, path.Root(clientIDAttr), id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Without the marker a missing app would become a planned create, so fail loudly if it can't be set.
	resp.Diagnostics.Append(resp.TargetPrivate.SetKey(ctx, movedFromLegacyAppKey, movedFromLegacyAppValue)...)
}
