package identity_provider

import (
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/cidaas"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// identity-provider-srv returns oauth2.client_secret masked ("********"); the configured secret must
// stay in state, and on import the secret stays null instead of storing the mask.
func TestFlattenFederationOAuth2_MaskedSecret(t *testing.T) {
	t.Parallel()
	masked := &cidaas.FederationOAuth2Config{ClientID: "c", ClientSecret: federationSecretMask}

	got := flattenFederationOAuth2(masked, &federationOAuth2Model{ClientSecret: types.StringValue("real-secret")}, false)
	if got.ClientSecret.ValueString() != "real-secret" {
		t.Fatalf("managed secret: got %v, want the prior value", got.ClientSecret)
	}
	if got := flattenFederationOAuth2(masked, nil, true); !got.ClientSecret.IsNull() {
		t.Fatalf("import: got %v, want null (the mask must not be stored)", got.ClientSecret)
	}
	if got := flattenFederationOAuth2(masked, &federationOAuth2Model{ClientSecret: types.StringNull()}, false); !got.ClientSecret.IsNull() {
		t.Fatalf("unmanaged secret: got %v, want null", got.ClientSecret)
	}
	// An unmasked response (older identity-provider-srv) is still stored as before.
	plain := &cidaas.FederationOAuth2Config{ClientID: "c", ClientSecret: "server-secret"}
	if got := flattenFederationOAuth2(plain, nil, true); got.ClientSecret.ValueString() != "server-secret" {
		t.Fatalf("import unmasked: got %v", got.ClientSecret)
	}
}
