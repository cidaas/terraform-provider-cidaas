package hostedpages

import (
	"testing"

	"github.com/Cidaas/terraform-provider-cidaas/helpers/cidaas"
)

func page(id, locale, content string) cidaas.HostedPageData {
	return cidaas.HostedPageData{
		HostedPageID: id,
		Locale:       locale,
		Content:      content,
		URL:          "{{cidaas_base_url}}/identity/" + id,
	}
}

func TestDedupeHostedPages(t *testing.T) {
	tests := []struct {
		name string
		in   []cidaas.HostedPageData
		want []cidaas.HostedPageData
	}{
		{
			name: "empty",
			in:   nil,
			want: []cidaas.HostedPageData{},
		},
		{
			name: "no duplicates unchanged",
			in:   []cidaas.HostedPageData{page("login", "en-US", ""), page("register", "en-US", "")},
			want: []cidaas.HostedPageData{page("login", "en-US", ""), page("register", "en-US", "")},
		},
		{
			name: "identical entries are dropped, first occurrence and order kept",
			in: []cidaas.HostedPageData{
				page("login", "en-US", ""), page("status", "en-US", ""), page("error", "en-US", ""),
				page("status", "en-US", ""), page("login", "en-US", ""),
			},
			want: []cidaas.HostedPageData{page("login", "en-US", ""), page("status", "en-US", ""), page("error", "en-US", "")},
		},
		{
			name: "same page in another locale is kept",
			in:   []cidaas.HostedPageData{page("login", "en-US", ""), page("login", "de-DE", "")},
			want: []cidaas.HostedPageData{page("login", "en-US", ""), page("login", "de-DE", "")},
		},
		{
			name: "same page with different content is kept",
			in:   []cidaas.HostedPageData{page("login", "en-US", ""), page("login", "en-US", "<p>x</p>")},
			want: []cidaas.HostedPageData{page("login", "en-US", ""), page("login", "en-US", "<p>x</p>")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := dedupeHostedPages(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("len = %d, want %d: %+v", len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("entry %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// The group web-stg-veenion-de from the customer has 33 entries for 22 pages: the 22 default pages
// followed by 11 repeats. Reading it must not fail with "Duplicate Set Element".
func TestDedupeHostedPages_CustomerGroup(t *testing.T) {
	ids := []string{
		"account_deduplication", "consent_preview", "consent_scopes", "device_init_code", "device_success_page",
		"error", "group_selection", "login", "login_success", "logout_success", "mfa_required", "password_forgot_init",
		"password_set", "password_set_success", "reactivate_verification_method", "register", "register_additional_info",
		"register_success", "status", "suggest_verification_methods", "verification_complete", "verification_init",
	}
	repeats := []string{
		"account_deduplication", "consent_preview", "consent_scopes", "error", "login_success", "logout_success",
		"reactivate_verification_method", "register_success", "device_init_code", "device_success_page", "status",
	}
	var in []cidaas.HostedPageData
	for _, id := range ids {
		in = append(in, page(id, "en-US", ""))
	}
	for _, id := range repeats {
		in = append(in, page(id, "en-US", ""))
	}
	if len(in) != 33 {
		t.Fatalf("test data has %d entries, want 33", len(in))
	}
	got := dedupeHostedPages(in)
	if len(got) != 22 {
		t.Fatalf("got %d entries, want 22", len(got))
	}
}
