package app_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"
	"math/big"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/internal/acctest"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccAppConfiguration_AdditionalSettings covers #2610 on a live tenant: the app settings that
// were only kept on update (OIDC client metadata, client keys, JWE, PAR, DPoP, CIBA, native-to-web
// SSO, contacts) can be set with Terraform, an Admin UI change shows as drift and is reset, and the
// values stay on the app when the attributes are removed from the configuration.
func TestAccAppConfiguration_AdditionalSettings(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"
	modulus := testAccRSAModulus(t)
	var clientID string

	full := testAccAppConfigurationSettingsConfig(name, "TF settings", modulus, true)
	stored := func(_ *terraform.State) error {
		app, err := testAccGetApp(clientID)
		if err != nil {
			return err
		}
		d := app.Data
		switch {
		case d.ApplicationType != "WEB" || d.JweEnabled == nil || !*d.JweEnabled:
			return fmt.Errorf("application_type / jwe_enabled not stored: %q / %v", d.ApplicationType, d.JweEnabled)
		case d.OIDCClientMetadata == nil || d.OIDCClientMetadata.InitiateLoginURI != "https://"+name+".example.com/login" ||
			d.OIDCClientMetadata.BackchannelLogoutURI != "https://"+name+".example.com/bc-logout":
			return fmt.Errorf("oidc_client_metadata not stored: %+v", d.OIDCClientMetadata)
		case d.ClientAuthConfig == nil || d.ClientAuthConfig.TokenEndpointAuthMethod != "private_key_jwt" ||
			d.ClientAuthConfig.TokenEndpointAuthSigningAlg != "RS256" || len(d.ClientAuthConfig.Jwks) == 0:
			return fmt.Errorf("client_auth_config not stored: %+v", d.ClientAuthConfig)
		case d.PARConfig == nil || d.PARConfig.Enabled == nil || !*d.PARConfig.Enabled:
			return fmt.Errorf("par_config not stored: %+v", d.PARConfig)
		case d.CibaConfig == nil || d.CibaConfig.BackchannelTokenDeliveryMode != "poll":
			return fmt.Errorf("ciba_config not stored: %+v", d.CibaConfig)
		case d.NativeToWebSSOSettings == nil || len(d.NativeToWebSSOSettings.AllowedNativeClients) != 1:
			return fmt.Errorf("native_to_web_sso_settings not stored: %+v", d.NativeToWebSSOSettings)
		case d.OwnershipDetails == nil || len(d.OwnershipDetails.Contacts) != 1:
			return fmt.Errorf("contacts not stored: %+v", d.OwnershipDetails)
		}
		return nil
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: full,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						clientID = s.RootModule().Resources[resourceName].Primary.Attributes["client_id"]
						return nil
					},
					stored,
					resource.TestCheckResourceAttr(resourceName, "jwe_enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "par_config.require_pushed_authorization_requests", "false"),
					resource.TestCheckResourceAttr(resourceName, "dpop_config.dpop_bound_access_tokens", "false"),
					resource.TestCheckResourceAttr(resourceName, "ownership_details.contacts.0", "owner@example.com"),
				),
			},
			// No drift after apply (false values app-srv doesn't store, jwks JSON formatting).
			{Config: full, PlanOnly: true},
			{
				// Simulate an Admin UI change of a managed value: it shows as a diff and apply resets it.
				PreConfig: func() {
					ctx := context.Background()
					c, err := accClient(ctx)
					if err != nil {
						t.Fatal(err)
					}
					app, err := c.AppConfiguration.Get(ctx, clientID)
					if err != nil {
						t.Fatal(err)
					}
					model := app.Data
					model.OIDCClientMetadata.InitiateLoginURI = "https://" + name + ".example.com/ui-login"
					if _, err := c.AppConfiguration.Update(ctx, clientID, model); err != nil {
						t.Fatal(err)
					}
				},
				Config: full,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate)},
				},
				Check: stored,
			},
			{
				// Removed from the configuration plus an unrelated change: the values stay on the app.
				Config: testAccAppConfigurationSettingsConfig(name, "TF settings renamed", modulus, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					stored,
					resource.TestCheckResourceAttr(resourceName, "client_display_name", "TF settings renamed"),
					resource.TestCheckResourceAttr(resourceName, "oidc_client_metadata.initiate_login_uri", "https://"+name+".example.com/login"),
				),
			},
			{
				ResourceName:                         resourceName,
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateIdFunc:                    func(*terraform.State) (string, error) { return clientID, nil },
				ImportStateVerifyIdentifierAttribute: "client_id",
			},
		},
	})
}

func testAccGetApp(clientID string) (*client.AppConfigurationResponse, error) {
	ctx := context.Background()
	c, err := accClient(ctx)
	if err != nil {
		return nil, err
	}
	return c.AppConfiguration.Get(ctx, clientID)
}

// testAccRSAModulus returns the base64url modulus of a fresh RSA key (app-srv may check the key).
func testAccRSAModulus(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(new(big.Int).Set(key.N).Bytes())
}

// testAccAppConfigurationSettingsConfig is a REGULAR_WEB app using private_key_jwt. With settings,
// it also sets the #2610 attributes; without, they are left out (kept on the app).
func testAccAppConfigurationSettingsConfig(name, display, modulus string, settings bool) string {
	authHCL := `client_auth_config = { token_endpoint_auth_method = "private_key_jwt" }`
	extra := ""
	contacts := ""
	if settings {
		authHCL = fmt.Sprintf(`client_auth_config = {
    token_endpoint_auth_method      = "private_key_jwt"
    token_endpoint_auth_signing_alg = "RS256"
    jwks = jsonencode({ keys = [
      { kty = "RSA", kid = "sig", use = "sig", alg = "RS256", e = "AQAB", n = %[1]q },
      { kty = "RSA", kid = "enc", use = "enc", alg = "RSA-OAEP-256", e = "AQAB", n = %[1]q },
    ] })
  }`, modulus)
		contacts = `contacts        = ["owner@example.com"]`
		extra = fmt.Sprintf(`
  application_type = "WEB"
  jwe_enabled      = true
  oidc_client_metadata = {
    initiate_login_uri                  = "https://%[1]s.example.com/login"
    client_uri                          = "https://%[1]s.example.com"
    backchannel_logout_uri              = "https://%[1]s.example.com/bc-logout"
    backchannel_logout_session_required = true
  }
  opt_client_settings = {
    subject_type                 = "public"
    id_token_signed_response_alg = "RS256"
    require_auth_time            = true
  }
  par_config = {
    enabled                               = true
    require_pushed_authorization_requests = false
    par_lifetime_in_seconds               = 600
  }
  dpop_config                = { dpop_bound_access_tokens = false }
  ciba_config                = { backchannel_token_delivery_mode = "poll" }
  native_to_web_sso_settings = { allowed_native_clients = ["%[1]s-native"] }`, name)
	}
	return fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name         = %q
  client_display_name = %q
  client_type         = "REGULAR_WEB"
  grant_types         = ["authorization_code", "refresh_token"]
  response_types      = ["code"]
  redirect_uris       = { redirect_uris = ["https://example.com/callback"] }
  scopes              = { allowed_scopes = ["openid", "profile"] }
  %s
  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
    %s
  }
  %s
}
`, acctest.ProviderConfig(), name, display, authHCL, contacts, extra)
}
