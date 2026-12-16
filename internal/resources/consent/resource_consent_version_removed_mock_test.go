package consent_test

import (
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/cidaas"
	acctest "github.com/Cidaas/terraform-provider-cidaas/internal/test"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// A version deleted outside Terraform (Admin UI, DB restore) must be removed from state on refresh,
// so the plan creates it again instead of failing with "Consent Version not found" or
// "Invalid consent_id" (empty version list).
func TestConsentVersionMock_RemovedOutsideTerraformIsRecreated(t *testing.T) {
	m, srv := newMockConsentVersionAPI(t)
	cfg := consentVersionMockConfig(srv.URL)
	const name = "cidaas_consent_version.v1"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check:  resource.TestCheckResourceAttrSet(name, "id"),
			},
			{
				PreConfig: func() {
					m.mu.Lock()
					defer m.mu.Unlock()
					m.version = nil
					m.locales = map[string]cidaas.ConsentLocalModel{}
				},
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg,
				Check:  resource.TestCheckResourceAttrSet(name, "id"),
			},
		},
	})
}
