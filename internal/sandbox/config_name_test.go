package sandbox

import (
	"errors"
	"testing"
)

func TestParseSandboxConfigNameRule(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{name: "frontend"},
		{name: "database"},
		{name: "postgres"},
		{name: "notebook"},
		{name: "AbCdEf23"},
		{name: "sbx_x", wantErr: true},
		{name: "WKS_x", wantErr: true},
		{name: "fn-runtime"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := ParseSandboxConfig(map[string]interface{}{
				"sandbox": map[string]interface{}{"enabled": true, "name": test.name},
			})
			if errors.Is(err, ErrReservedSandboxName) != test.wantErr {
				t.Fatalf("ParseSandboxConfig(%q) error = %v, wantErr = %v", test.name, err, test.wantErr)
			}
			if !test.wantErr && cfg.Name != test.name {
				t.Fatalf("ParseSandboxConfig(%q) name = %q", test.name, cfg.Name)
			}
		})
	}
}
