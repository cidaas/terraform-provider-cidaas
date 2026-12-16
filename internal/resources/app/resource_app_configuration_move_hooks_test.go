package app

// inProcessTestNamespace is the namespace terraform-plugin-testing gives in-process providers
// (registry.terraform.io/hashicorp/<name>). Accepting it as a move source only in the test binary
// lets the mock and acceptance tests run `moved` blocks; the provider binary only accepts
// registry.terraform.io/cidaas/cidaas.
const inProcessTestNamespace = "hashicorp"

func init() {
	extraProviderNamespaces = []string{inProcessTestNamespace}
}
