package otelstatus

import "testing"

func TestCanonical(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"Ok", "OK"}, {"OK", "OK"}, {"ok", "OK"}, {" StAtUs_CoDe_Ok ", "OK"},
		{"Error", "ERROR"}, {"ERROR", "ERROR"}, {"error", "ERROR"}, {"status_CODE_error", "ERROR"},
		{"Unset", "UNSET"}, {"UNSET", "UNSET"}, {"unset", "UNSET"}, {"STATUS_CODE_UNSET", "UNSET"},
		{"", "UNSET"}, {"  ", "UNSET"}, {"unknown", "UNSET"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := Canonical(tc.input); got != tc.want {
				t.Fatalf("Canonical(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}
