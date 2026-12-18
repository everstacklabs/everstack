package contract

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
)

func ValidateTestMetadata(values map[string]string) error {
	total := 0
	for k, v := range values {
		total += len(k) + len(v)
	}
	if len(values) > 128 || total > 64<<10 {
		return errors.New("test metadata supports at most 128 fields and 64 KiB")
	}
	return nil
}

// CredentialForms covers both the supplied metadata and its wire form.
// The CLI also uses this without importing the gateway runtime.
func CredentialForms(kind, value string) []string {
	if value == "" {
		return nil
	}
	forms := []string{value}
	if kind == "basic" {
		forms = append(forms, base64.StdEncoding.EncodeToString([]byte(value)))
		if _, pass, ok := strings.Cut(value, ":"); ok && pass != "" {
			forms = append(forms, pass)
		}
	}
	if scheme, rest, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "bearer") || strings.EqualFold(scheme, "basic") || strings.EqualFold(scheme, "token")) {
		if raw := strings.TrimSpace(rest); raw != "" {
			forms = append(forms, raw)
		}
	}
	return forms
}

// Replace longer credentials before any that prefix them. Never re-scan a
// redaction marker as if it were an input credential.
func Redactor(values []string) *strings.Replacer {
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		if v != "" {
			pairs = append(pairs, v, "[redacted]")
		}
	}
	return strings.NewReplacer(pairs...)
}
