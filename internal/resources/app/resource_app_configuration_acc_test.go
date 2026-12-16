package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/internal/acctest"
	"github.com/Cidaas/terraform-provider-cidaas/internal/client"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccAppConfiguration_Basic(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigurationConfig(name, []string{"openid"}, []string{"openid"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_name", name),
					resource.TestCheckResourceAttrSet(resourceName, "client_id"),
					resource.TestCheckResourceAttr(resourceName, "client_type", "NON_INTERACTIVE"),
					resource.TestCheckResourceAttr(resourceName, "owner", "client"),
					resource.TestCheckResourceAttr(resourceName, "enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "scopes.allowed_scopes.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "scopes.allowed_scopes.0", "openid"),
					resource.TestCheckResourceAttrSet(resourceName, "signing_key_config.active_kid"),
				),
			},
			{
				ResourceName: resourceName,
				ImportState:  true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources[resourceName]
					if !ok {
						return "", fmt.Errorf("resource %s not found in state", resourceName)
					}
					id := rs.Primary.Attributes["client_id"]
					if id == "" {
						return "", fmt.Errorf("client_id not in state for %s", resourceName)
					}
					return id, nil
				},
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "client_id",
			},
			{
				Config: testAccAppConfigurationConfig(name, []string{"openid", "profile"}, []string{"openid"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "scopes.allowed_scopes.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "scopes.allowed_scopes.1", "profile"),
				),
			},
		},
	})
}

func TestAccAppConfiguration_AdditionalAccessTokenPayload(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigurationPayloadConfig(name, []string{"email"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "additional_access_token_payload.#", "1"),
					resource.TestCheckTypeSetElemAttr(resourceName, "additional_access_token_payload.*", "email"),
				),
			},
			{
				// Omitting the attribute keeps the value on the app.
				Config: testAccAppConfigurationPayloadConfig(name, nil),
				Check:  resource.TestCheckResourceAttr(resourceName, "additional_access_token_payload.#", "1"),
			},
			{
				Config: testAccAppConfigurationPayloadConfig(name, []string{}),
				Check:  resource.TestCheckResourceAttr(resourceName, "additional_access_token_payload.#", "0"),
			},
		},
	})
}

// TestAccAppConfiguration_PreservesFieldsSetOutsideTerraform checks that values set outside
// Terraform (Admin UI / API) survive an unrelated apply, although app-srv's PUT is a full replace.
func TestAccAppConfiguration_PreservesFieldsSetOutsideTerraform(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"
	var clientID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigurationPayloadConfig(name, nil),
				Check: func(s *terraform.State) error {
					clientID = s.RootModule().Resources[resourceName].Primary.Attributes["client_id"]
					return nil
				},
			},
			{
				// Simulate the Admin UI, then change an unrelated attribute in Terraform.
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
					model.ClientDisplayName = "Shown In Login"
					model.ApplicationMetadata = map[string]any{"team": "payments"}
					if _, err := c.AppConfiguration.Update(ctx, clientID, model); err != nil {
						t.Fatal(err)
					}
				},
				Config: testAccAppConfigurationPayloadConfig(name, []string{"email"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "additional_access_token_payload.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "client_display_name", "Shown In Login"),
					resource.TestCheckResourceAttr(resourceName, "application_meta_data.team", "payments"),
					func(_ *terraform.State) error {
						c, err := accClient(context.Background())
						if err != nil {
							return err
						}
						app, err := c.AppConfiguration.Get(context.Background(), clientID)
						if err != nil {
							return err
						}
						if app.Data.ClientDisplayName != "Shown In Login" || app.Data.ApplicationMetadata["team"] != "payments" {
							return fmt.Errorf("fields set outside Terraform were reset: display_name=%q meta=%v",
								app.Data.ClientDisplayName, app.Data.ApplicationMetadata)
						}
						return nil
					},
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

// testAccAppConfigurationPayloadConfig omits additional_access_token_payload when payload is nil.
func testAccAppConfigurationPayloadConfig(name string, payload []string) string {
	payloadHCL := ""
	if payload != nil {
		payloadHCL = "additional_access_token_payload = " + hclStringList(payload)
	}
	return fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "SINGLE_PAGE"

  grant_types    = ["authorization_code"]
  response_types = ["code"]

  pkce = {
    require_pkce          = true
    code_challenge_method = ["S256"]
  }

  # require_pkce mandates a public client (app-srv APP10015).
  client_auth_config = {
    token_endpoint_auth_method = "none"
  }

  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }

  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }

  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["openid", "email"]
  }

  %s
}
`, acctest.ProviderConfig(), name, payloadHCL)
}

func testAccAppConfigurationConfig(name string, allowed, defaults []string) string {
	allowedHCL := hclStringList(allowed)
	defaultsHCL := hclStringList(defaults)
	return fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "NON_INTERACTIVE"
  enabled     = true

  grant_types = ["client_credentials"]

  client_auth_config = {
    token_endpoint_auth_method = "none"
  }

  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = %s
    default_scopes = %s
  }
}
`, acctest.ProviderConfig(), name, allowedHCL, defaultsHCL)
}

func hclStringList(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	out := "["
	for i, v := range values {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("%q", v)
	}
	out += "]"
	return out
}

func testCheckAppConfigurationDestroyed(resourceName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("resource %s not found", resourceName)
		}
		c, err := accClient(context.Background())
		if err != nil {
			return err
		}
		_, err = c.AppConfiguration.Get(context.Background(), rs.Primary.Attributes["client_id"])
		if err == nil {
			return fmt.Errorf("app configuration %s still exists", rs.Primary.Attributes["client_id"])
		}
		if !errors.Is(err, client.ErrNotFound) {
			return fmt.Errorf("expected not found for %s, got: %w", rs.Primary.Attributes["client_id"], err)
		}
		return nil
	}
}

func accClient(ctx context.Context) (*client.Client, error) {
	return client.NewClient(ctx, client.Config{
		ClientID:     os.Getenv("TERRAFORM_PROVIDER_CIDAAS_CLIENT_ID"),
		ClientSecret: os.Getenv("TERRAFORM_PROVIDER_CIDAAS_CLIENT_SECRET"),
		BaseURL:      acctest.BaseURL(),
	})
}

// #5744: confidential web clients must be creatable with Terraform, and an existing public client
// must be switchable to a secret-based auth method (app-srv doesn't generate a secret on PUT).
func TestAccAppConfiguration_ConfidentialClient(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-secret-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigurationWebConfig(name, "client_secret_post"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_auth_config.token_endpoint_auth_method", "client_secret_post"),
					resource.TestCheckResourceAttrSet(resourceName, "client_secret"),
					resource.TestCheckResourceAttr(resourceName, "client_secrets.#", "1"),
				),
			},
			{
				Config: testAccAppConfigurationWebConfig(name, "client_secret_basic"),
				Check:  resource.TestCheckResourceAttr(resourceName, "client_secrets.#", "1"),
			},
		},
	})

	switchName := "tf-app-switch-" + acctest.RandString(8)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigurationWebConfig(switchName, "none"),
				Check:  resource.TestCheckNoResourceAttr(resourceName, "client_secret"),
			},
			{
				Config: testAccAppConfigurationWebConfig(switchName, "client_secret_post"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_auth_config.token_endpoint_auth_method", "client_secret_post"),
					resource.TestCheckResourceAttrSet(resourceName, "client_secret"),
					resource.TestCheckResourceAttr(resourceName, "client_secrets.#", "1"),
				),
			},
		},
	})
}

func testAccAppConfigurationWebConfig(name, authMethod string) string {
	return fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "REGULAR_WEB"

  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  client_auth_config = {
    token_endpoint_auth_method = %q
  }

  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }

  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }

  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["openid", "email"]
  }
}
`, acctest.ProviderConfig(), name, authMethod)
}

// #5744 / auth#3809: own client secret on create (app-srv v2.14.0+). A different value on the
// existing app fails at plan time; removing the attribute keeps the secret.
func TestAccAppConfiguration_OwnClientSecret(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-app-own-secret-" + acctest.RandString(8)
	secret := "own-" + acctest.RandString(32)
	resourceName := "cidaas_app_configuration.test"
	withSecret := func(s string) string {
		return strings.Replace(testAccAppConfigurationWebConfig(name, "client_secret_post"),
			`client_type = "REGULAR_WEB"`, fmt.Sprintf("client_type = \"REGULAR_WEB\"\n  client_secret = %q", s), 1)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: withSecret(secret),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_secret", secret),
					resource.TestCheckResourceAttr(resourceName, "client_secrets.#", "1"),
					resource.TestCheckResourceAttrSet(resourceName, "token_lifetimes.token_lifetime_in_seconds"),
				),
			},
			{Config: withSecret(secret), PlanOnly: true},
			{
				Config:      withSecret("other-" + acctest.RandString(32)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`client_secret can't be changed on an existing app`),
			},
			{
				Config: testAccAppConfigurationWebConfig(name, "client_secret_post"),
				Check:  resource.TestCheckResourceAttr(resourceName, "client_secret", secret),
			},
		},
	})
}

// TestAccAppConfiguration_MoveFromLegacyApp covers #2655: moved block from cidaas_app →
// cidaas_app_configuration with matching HCL yields an empty plan (no destroy/create).
// Legacy create must set token_endpoint_auth_method = "none": apps-srv otherwise creates a
// confidential SPA, and the moved HCL (also none) would plan an update instead of a noop.
func TestAccAppConfiguration_MoveFromLegacyApp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-move-" + acctest.RandString(8)
	legacyName := "cidaas_app.test"
	resourceName := "cidaas_app_configuration.test"
	var clientID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccLegacyAppForMoveConfigExtra(name, `token_endpoint_auth_method = "none"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(legacyName, "client_id"),
					resource.TestCheckResourceAttr(legacyName, "token_endpoint_auth_method", "none"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources[legacyName]
						if !ok {
							return fmt.Errorf("resource %s not found", legacyName)
						}
						clientID = rs.Primary.Attributes["client_id"]
						if clientID == "" {
							return fmt.Errorf("empty client_id after create")
						}
						return nil
					},
				),
			},
			{
				Config: testAccAppConfigurationMovedFromLegacyConfig(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(resourceName, "client_secret"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources[resourceName]
						if !ok {
							return fmt.Errorf("resource %s not found after move", resourceName)
						}
						if got := rs.Primary.Attributes["client_id"]; got != clientID {
							return fmt.Errorf("client_id changed after move: got %q want %q", got, clientID)
						}
						return nil
					},
				),
			},
		},
	})
}

func testAccLegacyAppForMoveConfig(name string) string {
	return testAccLegacyAppForMoveConfigExtra(name, "")
}

func testAccLegacyAppForMoveConfigExtra(name, extra string) string {
	return fmt.Sprintf(`
%s
resource "cidaas_app" "test" {
  client_name         = %q
  client_type         = "SINGLE_PAGE"
  company_name        = "Terraform Acc Test Corp"
  company_address     = "1 Test Way"
  company_website     = "https://example.com"
  redirect_uris       = ["https://example.com/callback"]
  allowed_logout_urls = ["https://example.com"]
  allowed_scopes      = ["openid"]
  response_types      = ["code"]
  grant_types         = ["authorization_code"]
  initiate_login_uri  = "https://example.com/login"
  %s
}
`, acctest.ProviderConfig(), name, extra)
}

func testAccAppConfigurationMovedFromLegacyConfig(name string) string {
	return testAccAppConfigurationMovedFromLegacyConfigAuth(name, "none", "")
}

func testAccAppConfigurationMovedFromLegacyConfigAuth(name, authMethod, extra string) string {
	pkce := ""
	if authMethod == "none" {
		pkce = `
  pkce = {
    require_pkce          = true
    code_challenge_method = ["S256"]
  }`
	}
	return fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "SINGLE_PAGE"

  grant_types    = ["authorization_code"]
  response_types = ["code"]
  %s

  client_auth_config = {
    token_endpoint_auth_method = %q
  }

  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }

  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }

  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["openid"]
  }
  %s
}

moved {
  from = cidaas_app.test
  to   = cidaas_app_configuration.test
}
`, acctest.ProviderConfig(), name, pkce, authMethod, extra)
}

// TestAccAppConfiguration_MoveFromLegacyApp_MissingApp: delete the app after create, then moved
// must fail closed (Read 404), not plan a create.
func TestAccAppConfiguration_MoveFromLegacyApp_MissingApp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-move-miss-" + acctest.RandString(8)
	legacyName := "cidaas_app.test"
	var clientID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccLegacyAppForMoveConfig(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(legacyName, "client_id"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources[legacyName]
						if !ok {
							return fmt.Errorf("resource %s not found in state", legacyName)
						}
						clientID = rs.Primary.Attributes["client_id"]
						return nil
					},
				),
			},
			{
				PreConfig: func() {
					c, err := accClient(context.Background())
					if err != nil {
						t.Fatalf("acc client: %v", err)
					}
					if err := c.AppConfiguration.Delete(context.Background(), clientID); err != nil {
						t.Fatalf("delete app %s before move: %v", clientID, err)
					}
				},
				Config:      testAccAppConfigurationMovedFromLegacyConfig(name),
				ExpectError: regexp.MustCompile(`App moved from cidaas_app not found`),
			},
			{
				// Cleanup: the app is gone, so drop the leftover cidaas_app from state without an API call.
				Config: acctest.ProviderConfig() + `
removed {
  from = cidaas_app.test
  lifecycle {
    destroy = false
  }
}
`,
			},
		},
	})
}

// TestAccAppConfiguration_MoveFromLegacyApp_PublicClient: auth method none → client_secret null after move.
func TestAccAppConfiguration_MoveFromLegacyApp_PublicClient(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-move-pub-" + acctest.RandString(8)
	resourceName := "cidaas_app_configuration.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccLegacyAppForMoveConfigExtra(name, `token_endpoint_auth_method = "none"`),
				Check:  resource.TestCheckResourceAttr("cidaas_app.test", "token_endpoint_auth_method", "none"),
			},
			{
				Config: testAccAppConfigurationMovedFromLegacyConfig(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_auth_config.token_endpoint_auth_method", "none"),
					resource.TestCheckNoResourceAttr(resourceName, "client_secret"),
					// The legacy API gave the app backchannel_token_delivery_mode poll; not shown for a public client.
					resource.TestCheckNoResourceAttr(resourceName, "ciba_config.backchannel_token_delivery_mode"),
				),
			},
			{
				// First real change after the move: app-srv rejects a public client with any CIBA
				// setting, so this only works because the update removes the legacy default.
				Config: testAccAppConfigurationMovedFromLegacyConfig(name + "-renamed"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "client_name", name+"-renamed"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources[resourceName]
						if !ok {
							return fmt.Errorf("resource %s not found", resourceName)
						}
						c, err := accClient(context.Background())
						if err != nil {
							return err
						}
						app, err := c.AppConfiguration.Get(context.Background(), rs.Primary.Attributes["client_id"])
						if err != nil {
							return err
						}
						if app.Data.CibaConfig != nil && app.Data.CibaConfig.BackchannelTokenDeliveryMode != "" {
							return fmt.Errorf("the update must remove the legacy CIBA default, app has %+v", *app.Data.CibaConfig)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccAppConfiguration_MoveFromLegacyApp_CustomSecret: own client_secret on legacy app is kept after move.
func TestAccAppConfiguration_MoveFromLegacyApp_CustomSecret(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	name := "tf-move-sec-" + acctest.RandString(8)
	secret := "own-" + acctest.RandString(32)
	resourceName := "cidaas_app_configuration.test"
	// REGULAR_WEB + client_secret_post matches confidential create with a supplied secret.
	legacy := fmt.Sprintf(`
%s
resource "cidaas_app" "test" {
  client_name                   = %q
  client_type                   = "REGULAR_WEB"
  company_name                  = "Terraform Acc Test Corp"
  company_address               = "1 Test Way"
  company_website               = "https://example.com"
  redirect_uris                 = ["https://example.com/callback"]
  allowed_logout_urls           = ["https://example.com"]
  allowed_scopes                = ["openid"]
  response_types                = ["code"]
  grant_types                   = ["authorization_code", "refresh_token"]
  token_endpoint_auth_method    = "client_secret_post"
  client_secret                 = %q
  initiate_login_uri            = "https://example.com/login"
}
`, acctest.ProviderConfig(), name, secret)

	moved := fmt.Sprintf(`
%s
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "REGULAR_WEB"

  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  client_auth_config = {
    token_endpoint_auth_method = "client_secret_post"
  }

  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }

  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }

  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }

  scopes = {
    allowed_scopes = ["openid"]
  }
}

moved {
  from = cidaas_app.test
  to   = cidaas_app_configuration.test
}
`, acctest.ProviderConfig(), name)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: legacy,
				Check:  resource.TestCheckResourceAttr("cidaas_app.test", "client_secret", secret),
			},
			{
				Config: moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr(resourceName, "client_secret", secret),
			},
		},
	})
}

// TestAccAppConfiguration_MoveFromLegacyApp_References covers ticket task 3 and Yael's plan: the moved
// cidaas_app_configuration references a cidaas_hosted_page_layout and a cidaas_user_setup. Read
// loads their IDs from app-srv, Terraform Core resolves the references, and the plan is empty.
// client_id and client_secret stay the same, and a later change is an in-place update.
func TestAccAppConfiguration_MoveFromLegacyApp_References(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping acceptance test in short mode")
	}
	t.Parallel()
	acctest.SkipIfV3(t)

	suffix := acctest.RandString(8)
	name := "tf-move-ref-" + suffix
	legacyName := "cidaas_app.test"
	resourceName := "cidaas_app_configuration.test"
	var clientID, secret, layoutID, userSetupID string

	deps := fmt.Sprintf(`
resource "cidaas_hosted_page" "grp" {
  hosted_page_group_name = "tf-move-hp-%[1]s"
  default_locale         = "en"
  hosted_pages = [
    {
      hosted_page_id = "login"
      locale         = "en"
      url            = "%[2]s/login-%[1]s"
    }
  ]
}

resource "cidaas_theme" "css" {
  filename    = "tf-move-%[1]s.css"
  css_content = "body { background-color: #ffffff; }"
}

resource "cidaas_hosted_page_layout" "layout" {
  description = "tf-move-layout-%[1]s"
  layout = {
    hosted_page_group = cidaas_hosted_page.grp.hosted_page_group_name
    theme             = cidaas_theme.css.filename
    primary_color     = "#123456"
    accent_color      = "#abcdef"
    content_align     = "CENTER"
    media_type        = "IMAGE"
  }
  resources = {
    "default-hosted-pages-webapp" = {
      translation_set = "default"
      theme           = cidaas_theme.css.filename
    }
  }
}

resource "cidaas_user_setup" "setup" {
  name = "tf-move-us-%[1]s"
  user_setup = {
    allowed_fields  = ["email", "given_name"]
    required_fields = ["email"]
  }
}
`, suffix, acctest.BaseURL())

	legacy := acctest.ProviderConfig() + deps + fmt.Sprintf(`
resource "cidaas_app" "test" {
  client_name                = %q
  client_type                = "REGULAR_WEB"
  company_name               = "Terraform Acc Test Corp"
  company_address            = "1 Test Way"
  company_website            = "https://example.com"
  redirect_uris              = ["https://example.com/callback"]
  allowed_logout_urls        = ["https://example.com"]
  allowed_scopes             = ["openid"]
  response_types             = ["code"]
  grant_types                = ["authorization_code", "refresh_token"]
  token_endpoint_auth_method = "client_secret_post"
  initiate_login_uri         = "https://example.com/login"
}
`, name)

	moved := func(clientName string) string {
		return acctest.ProviderConfig() + deps + fmt.Sprintf(`
resource "cidaas_app_configuration" "test" {
  client_name = %q
  client_type = "REGULAR_WEB"

  grant_types    = ["authorization_code", "refresh_token"]
  response_types = ["code"]

  hosted_pages_layout_id = cidaas_hosted_page_layout.layout.id
  user_setup_id          = cidaas_user_setup.setup.id

  client_auth_config = {
    token_endpoint_auth_method = "client_secret_post"
  }
  redirect_uris = {
    redirect_uris       = ["https://example.com/callback"]
    allowed_logout_urls = ["https://example.com"]
  }
  oidc_client_metadata = {
    initiate_login_uri = "https://example.com/login"
  }
  ownership_details = {
    company_name    = "Terraform Acc Test Corp"
    company_address = "1 Test Way"
    company_website = "https://example.com"
  }
  scopes = {
    allowed_scopes = ["openid"]
  }
}

moved {
  from = cidaas_app.test
  to   = cidaas_app_configuration.test
}
`, clientName)
	}

	capture := func(name, key string, dst *string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs, ok := s.RootModule().Resources[name]
			if !ok {
				return fmt.Errorf("resource %s not found", name)
			}
			*dst = rs.Primary.Attributes[key]
			if *dst == "" {
				return fmt.Errorf("%s.%s is empty", name, key)
			}
			return nil
		}
	}
	unchanged := func(key string, want *string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			rs, ok := s.RootModule().Resources[resourceName]
			if !ok {
				return fmt.Errorf("resource %s not found after move", resourceName)
			}
			if got := rs.Primary.Attributes[key]; got != *want {
				return fmt.Errorf("%s changed by the move: got %q want %q", key, got, *want)
			}
			return nil
		}
	}
	noReplace := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		CheckDestroy: testCheckAppConfigurationDestroyed(resourceName),
		Steps: []resource.TestStep{
			{
				Config: legacy,
				Check: resource.ComposeAggregateTestCheckFunc(
					capture(legacyName, "client_id", &clientID),
					capture(legacyName, "client_secret", &secret),
					capture("cidaas_hosted_page_layout.layout", "id", &layoutID),
					capture("cidaas_user_setup.setup", "id", &userSetupID),
				),
			},
			{
				// The app uses this layout and user setup (as assigned in the Admin UI).
				PreConfig: func() {
					ctx := context.Background()
					c, err := accClient(ctx)
					if err != nil {
						t.Fatalf("acc client: %v", err)
					}
					app, err := c.AppConfiguration.Get(ctx, clientID)
					if err != nil {
						t.Fatalf("get app %s: %v", clientID, err)
					}
					app.Data.HostedPagesLayoutID = layoutID
					app.Data.UserSetupID = userSetupID
					if _, err := c.AppConfiguration.Update(ctx, clientID, app.Data); err != nil {
						t.Fatalf("assign layout/user setup to app %s: %v", clientID, err)
					}
				},
				Config: moved(name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					unchanged("client_id", &clientID),
					unchanged("client_secret", &secret),
					resource.TestCheckResourceAttrPair(resourceName, "hosted_pages_layout_id", "cidaas_hosted_page_layout.layout", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "user_setup_id", "cidaas_user_setup.setup", "id"),
				),
			},
			{
				// A real change after the move updates the same app in place.
				Config:           moved(name + "-renamed"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: noReplace},
				Check: resource.ComposeAggregateTestCheckFunc(
					unchanged("client_id", &clientID),
					unchanged("client_secret", &secret),
					resource.TestCheckResourceAttr(resourceName, "client_name", name+"-renamed"),
				),
			},
		},
	})
}
