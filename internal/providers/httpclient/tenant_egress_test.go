package httpclient

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
)

func TestValidateEgressURLShape(t *testing.T) {
	cases := []struct {
		name, url string
		ok        bool
	}{
		{"https", "https://hooks.customer.example/alert", true},
		{"http", "http://hooks.customer.example/alert", true},
		{"query kept on a full URL", "https://hooks.customer.example/alert?token=abc", true},
		{"empty", "", false},
		{"unparseable", "http://[::1", false},
		{"no scheme", "hooks.customer.example/alert", false},
		{"ftp", "ftp://hooks.customer.example/", false},
		{"file", "file:///etc/passwd", false},
		{"gopher", "gopher://hooks.customer.example/", false},
		{"empty host", "https:///path", false},
		{"port only", "https://:443/path", false},
		{"leading space", " https://hooks.customer.example/", false},
		{"trailing newline", "https://hooks.customer.example/\n", false},
	}
	for _, mode := range []bool{false, true} {
		restore := SetPublicEndpointsForTest(mode)
		for _, tc := range cases {
			err := ValidateEgressURL(tc.url)
			if tc.ok && err != nil {
				t.Errorf("managed=%v ValidateEgressURL(%q) = %v, want nil", mode, tc.url, err)
			}
			if !tc.ok && !errors.Is(err, ErrInvalidEgressURL) {
				t.Errorf("managed=%v ValidateEgressURL(%q) = %v, want ErrInvalidEgressURL", mode, tc.url, err)
			}
		}
		restore()
	}
}

func TestValidateEgressBaseURLRefusesQueryAndFragment(t *testing.T) {
	for _, raw := range []string{
		"https://otlp.customer.example?x=",
		"https://otlp.customer.example/?",
		"https://otlp.customer.example/otlp?x=1",
		"https://otlp.customer.example/#",
		"https://otlp.customer.example#frag",
	} {
		if err := ValidateEgressBaseURL(raw); !errors.Is(err, ErrInvalidEgressURL) {
			t.Errorf("ValidateEgressBaseURL(%q) = %v, want ErrInvalidEgressURL", raw, err)
		}
	}
	for _, raw := range []string{"https://otlp.customer.example", "https://otlp.customer.example/otlp"} {
		if err := ValidateEgressBaseURL(raw); err != nil {
			t.Errorf("ValidateEgressBaseURL(%q) = %v, want nil", raw, err)
		}
	}
}

// Internal literal hosts are refused at save time only when public endpoints
// are required; self-hosted gateways keep pointing at private services.
func TestValidateEgressURLInternalHosts(t *testing.T) {
	internal := []string{
		"http://127.0.0.1:8080/hook",
		"http://10.43.0.1/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]:8080/hook",
		"http://[::ffff:10.0.0.1]/hook",
		"http://[fe80::1%25eth0]/hook",
		"http://localhost:8080/hook",
		"http://LOCALHOST./hook",
		"http://api.localhost/hook",
		"http://2130706433/hook",
		"http://0x7f000001/hook",
	}

	restore := SetPublicEndpointsForTest(true)
	for _, raw := range internal {
		err := ValidateEgressURL(raw)
		if !errors.Is(err, ErrInvalidEgressURL) {
			t.Errorf("managed: ValidateEgressURL(%q) = %v, want ErrInvalidEgressURL", raw, err)
		}
	}
	for _, raw := range []string{"http://93.184.216.34/hook", "https://[2606:4700::1111]/hook", "https://localhost.example.com/hook"} {
		if err := ValidateEgressURL(raw); err != nil {
			t.Errorf("managed: ValidateEgressURL(%q) = %v, want nil", raw, err)
		}
	}
	restore()

	defer SetPublicEndpointsForTest(false)()
	for _, raw := range internal {
		if err := ValidateEgressURL(raw); err != nil {
			t.Errorf("self-hosted: ValidateEgressURL(%q) = %v, want nil", raw, err)
		}
	}
}

func TestTenantEgressErrorHidesDetailOnlyWhenManaged(t *testing.T) {
	cause := fmt.Errorf("dial: %w: non-public address 10.43.0.1", outboundguard.ErrBlocked)

	restore := SetPublicEndpointsForTest(true)
	got := TenantEgressError(cause)
	if got.Error() != EgressFailedMessage {
		t.Fatalf("managed: TenantEgressError text = %q, want %q", got.Error(), EgressFailedMessage)
	}
	if !errors.Is(got, outboundguard.ErrBlocked) || !EgressBlocked(got) {
		t.Fatalf("managed: TenantEgressError lost the cause for errors.Is")
	}
	if TenantEgressError(nil) != nil {
		t.Fatalf("TenantEgressError(nil) != nil")
	}
	restore()

	defer SetPublicEndpointsForTest(false)()
	if got := TenantEgressError(cause); got != cause {
		t.Fatalf("self-hosted: TenantEgressError = %v, want the cause unchanged", got)
	}
}

func TestRefuseRedirects(t *testing.T) {
	if err := RefuseRedirects(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("RefuseRedirects = %v, want http.ErrUseLastResponse", err)
	}
	for code, want := range map[int]bool{200: false, 299: false, 301: true, 302: true, 307: true, 308: true, 399: true, 400: false} {
		if got := IsRedirectStatus(code); got != want {
			t.Errorf("IsRedirectStatus(%d) = %v, want %v", code, got, want)
		}
	}
}

func TestValidateEgressURLPreservesSelfHostedBasicAuth(t *testing.T) {
	for _, managed := range []bool{true, false} {
		restore := SetPublicEndpointsForTest(managed)
		err := ValidateEgressURL("https://user:pass@hooks.customer.example/hook")
		if managed && !errors.Is(err, ErrInvalidEgressURL) {
			t.Errorf("managed userinfo must be rejected: %v", err)
		}
		if !managed && err != nil {
			t.Errorf("self-hosted Basic authentication must remain available: %v", err)
		}
		restore()
	}
}
