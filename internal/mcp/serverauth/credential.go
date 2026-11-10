package serverauth

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/everstacklabs/everstack/internal/api/common"
)

// ExtractPresentedKey parses all key transports consistently. Precedence is
// Authorization, canonical API-key header, then the legacy aliases. The first
// present header wins, even when empty or malformed; it never falls through to
// an alias or to anonymous tenant fallback. Duplicate headers are malformed.
// Bearer is case insensitive; surrounding Unicode whitespace and tab separators
// are accepted. A key itself may not contain whitespace, controls or commas.
func ExtractPresentedKey(r *http.Request) (key string, presented, malformed bool) {
	if r == nil {
		return "", false, false
	}
	names := []string{common.Authorization, common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey}
	var selected string
	var authorization bool
	for _, name := range names {
		var values []string
		found := false
		for header, entries := range r.Header {
			if strings.EqualFold(header, name) {
				found = true
				values = append(values, entries...)
			}
		}
		if !found {
			continue
		}
		if len(values) != 1 {
			return "", true, true
		}
		if !presented {
			selected = values[0]
			presented = true
			authorization = name == common.Authorization
		}
	}
	if !presented {
		return "", false, false
	}
	selected = strings.TrimSpace(selected)
	if authorization {
		parts := strings.Fields(selected)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return "", true, true
		}
		selected = parts[1]
	}
	if selected == "" || strings.Contains(selected, ",") || strings.IndexFunc(selected, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", true, true
	}
	return selected, true, false
}
