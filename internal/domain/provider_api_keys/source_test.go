package provider_api_keys

import "testing"

func TestBillingSourceDerivesFromOwnership(t *testing.T) {
	tenant := "org-123"
	empty := ""

	cases := []struct {
		name     string
		ownerOrg *string
		label    string
		want     string
	}{
		// Tenant-owned rows are BYOK whatever the label says. The unnamed key
		// written by HandleConfigureProvider lands with source='config'; that
		// label is a key-management marker, not billing provenance.
		{"tenant-owned, labelled config", &tenant, SourcePlatform, SourceBYOK},
		{"tenant-owned, labelled manual", &tenant, SourceBYOK, SourceBYOK},
		{"tenant-owned, unlabelled", &tenant, "", SourceBYOK},
		// Platform-owned rows (organization_id IS NULL: seeded from gateway
		// YAML/env by the operator) keep their label.
		{"platform-owned, labelled config", nil, SourcePlatform, SourcePlatform},
		{"platform-owned, labelled manual", nil, SourceBYOK, SourceBYOK},
		{"platform-owned, unlabelled", nil, "", ""},
		// An empty owner string is not an owner.
		{"empty owner, labelled config", &empty, SourcePlatform, SourcePlatform},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BillingSource(tc.ownerOrg, tc.label); got != tc.want {
				t.Fatalf("BillingSource(%v, %q) = %q, want %q", tc.ownerOrg, tc.label, got, tc.want)
			}
		})
	}
}
