package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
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

func (r *appConfigurationResource) moveFromLegacyApp(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	if req.SourceTypeName != "cidaas_app" {
		return
	}
	if !strings.EqualFold(req.SourceProviderAddress, "registry.terraform.io/cidaas/cidaas") {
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

	// Verify the app exists when the provider client is available so a 404/403 does not silently become a create.
	// Note: Terraform Core may invoke MoveState before Configure(); in that case Read() performs the GET.
	if r.client != nil {
		if _, err := r.client.AppConfiguration.Get(ctx, clientID); err != nil {
			resp.Diagnostics.AddError(
				"Cannot move cidaas_app state",
				fmt.Sprintf("Failed to verify app %q via GET /app-srv/apps/%s: %s", clientID, clientID, err.Error()),
			)
			return
		}
	}

	resp.Diagnostics.Append(resp.TargetState.SetAttribute(ctx, path.Root("client_id"), clientID)...)
}
