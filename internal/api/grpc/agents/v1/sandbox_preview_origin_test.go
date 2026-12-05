package v1

import "testing"

func TestConsoleFrameOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin, host string
		want         bool
	}{
		{"https://tenant.example", "tenant.example", true},
		{"http://localhost:18191", "localhost:18191", true},
		{"http://tenant.example", "tenant.example", false},
		{"https://other.example", "tenant.example", false},
		{"https://*.example", "*.example", false},
		{"https://tenant.example; script-src *", "tenant.example", false},
	} {
		if validPreviewConsoleOrigin(tc.origin, tc.host) != tc.want {
			t.Errorf("unexpected result for %q", tc.origin)
		}
	}
}
