package cloudinstances

import (
	"encoding/base64"
	"testing"
)

func TestReadOrganizationClaims(t *testing.T) {
	for _, tc := range []struct {
		name    string
		token   string
		want    organizationClaims
		wantErr bool
	}{
		{
			name:  "reads payload without a signature check",
			token: "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"organization_id":"org-id","organization_slug":"example"}`)) + ".unsigned-fixture",
			want:  organizationClaims{ID: "org-id", Slug: "example"},
		},
		{name: "invalid structure", token: "fixture", wantErr: true},
		{name: "invalid base64", token: "header.%.fixture", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readOrganizationClaims(tc.token)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got claims %+v and error %v, want %+v and error %t", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
