# Example: hand an app managed by the deprecated cidaas_app over to cidaas_app_configuration
# (Terraform 1.8+, cidaas_version = "4.x"). Terraform keeps managing the same app: client_id,
# client_secret and all settings stay unchanged, and nothing is deleted or created.
#
# 1. Replace the `resource "cidaas_app" "sample"` block with the block below (v4 schema, see the
#    v3 to v4 migration guide for the attribute mapping).
# 2. Add the moved block.
# 3. `terraform plan` must show "has moved to" and no changes; adjust the HCL until it does.
# 4. `terraform apply` (only the state changes).

moved {
  from = cidaas_app.sample
  to   = cidaas_app_configuration.sample
}

resource "cidaas_app_configuration" "sample" {
  client_type    = "NON_INTERACTIVE"
  client_name    = "sample-app"
  scopes         = { allowed_scopes = ["openid"] }
  response_types = []
  grant_types    = ["client_credentials"]

  # client_secret is left out: the current secret is read from cidaas, nothing is rotated.

  ownership_details = {
    company_name    = "Example Corp"
    company_address = "Example Street 1"
    company_website = "https://example.com"
  }

  # Keep while migrating: Terraform refuses any plan that would delete the app.
  lifecycle {
    prevent_destroy = true
  }
}
