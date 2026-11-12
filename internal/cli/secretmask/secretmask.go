// Package secretmask masks credential-bearing CLI configuration values.
package secretmask

import (
	"math"
	"net/url"
	"strings"
	"unicode"
)

// Value is the fixed replacement used for secret values.
const Value = "***"

// StringMap masks every value while retaining names.
func StringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	masked := make(map[string]string, len(values))
	for key := range values {
		masked[key] = Value
	}
	return masked
}

// URL removes user information, query parameters, and fragments while keeping
// the scheme, host, and path.
func URL(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return value
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

// StdioArgs masks secret-looking command arguments and high-entropy values.
func StdioArgs(args []string) []string {
	masked := append([]string(nil), args...)
	maskNext := false
	for index, arg := range masked {
		if maskNext {
			masked[index] = Value
			maskNext = false
			continue
		}
		trimmed := strings.TrimLeft(arg, "-")
		if key, value, ok := strings.Cut(trimmed, "="); ok {
			if secretKey(key) {
				prefix := arg[:len(arg)-len(trimmed)]
				masked[index] = prefix + key + "=" + Value
				continue
			}
			if highEntropy(value) {
				masked[index] = Value
				continue
			}
		}
		if secretKey(trimmed) {
			maskNext = true
			continue
		}
		if highEntropy(arg) {
			masked[index] = Value
		}
	}
	return masked
}

func secretKey(key string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	for _, marker := range []string{"token", "api_key", "key", "secret", "password", "cookie", "credential", "authorization", "database_url", "dsn"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func highEntropy(value string) bool {
	if len(value) <= 40 {
		return false
	}
	counts := make(map[rune]int)
	total := 0
	classes := 0
	hasLower, hasUpper, hasDigit, hasSymbol := false, false, false, false
	for _, char := range value {
		counts[char]++
		total++
		switch {
		case unicode.IsLower(char):
			hasLower = true
		case unicode.IsUpper(char):
			hasUpper = true
		case unicode.IsDigit(char):
			hasDigit = true
		default:
			hasSymbol = true
		}
	}
	for _, present := range []bool{hasLower, hasUpper, hasDigit, hasSymbol} {
		if present {
			classes++
		}
	}
	if classes < 3 || len(counts) < 12 {
		return false
	}
	entropy := 0.0
	for _, count := range counts {
		probability := float64(count) / float64(total)
		entropy -= probability * math.Log2(probability)
	}
	return entropy >= 3.5
}
