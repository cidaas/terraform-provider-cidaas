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

  ownership_details = {
    company_name    = "Example Corp"
    company_address = "Example Street 1"
    company_website = "https://example.com"
  }

  lifecycle {
    prevent_destroy = true
  }
}
