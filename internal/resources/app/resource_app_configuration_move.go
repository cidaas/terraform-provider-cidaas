package app

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

const (
	providerName           = "cidaas"
	providerNamespace      = "cidaas"
	inProcessTestNamespace = "hashicorp"
	legacyAppResourceType  = "cidaas_app"
	clientIDAttr           = "client_id"
)

// MoveState registers the state mover from legacy cidaas_app to cidaas_app_configuration.
func (r *appConfigurationResource) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{
		{
			SourceSchema: &resourceAppSchema,
			StateMover:   r.moveFromLegacyApp,
		},
	}
}

// isCidaasProviderAddress reports whether addr is this provider.
// Published installs use registry.terraform.io/cidaas/cidaas.
// terraform-plugin-testing ProtoV6 factories use registry.terraform.io/hashicorp/<name>
// (Terraform's default namespace for in-process providers). Both must move.
func isCidaasProviderAddress(addr string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(addr)), "/")
	if len(parts) < 3 {
		return false
	}
	name, ns := parts[len(parts)-1], parts[len(parts)-2]
	return name == providerName && (ns == providerNamespace || ns == inProcessTestNamespace)
}

func (r *appConfigurationResource) moveFromLegacyApp(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	if req.SourceTypeName != legacyAppResourceType {
		return
	}
	if !isCidaasProviderAddress(req.SourceProviderAddress) {
		return
	}

	var src AppConfig
	resp.Diagnostics.Append(req.SourceState.Get(ctx, &src)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clientID := strings.TrimSpace(src.ClientID.ValueString())
	if src.ClientID.IsNull() || src.ClientID.IsUnknown() || clientID == "" {
		resp.Diagnostics.AddError(
			"Cannot move cidaas_app state",
			"Source cidaas_app state has an empty or null client_id.",
		)
		return
	}

	// Copy client_id only. MoveResourceState runs without resource Configure(), so no API client
	// is available here. Read() verifies the app exists and errors on 404/403 instead of planning a create.
	resp.Diagnostics.Append(resp.TargetState.SetAttribute(ctx, path.Root(clientIDAttr), clientID)...)
}
