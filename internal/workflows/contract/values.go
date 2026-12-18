// Package contract holds the Studio graph and value rules shared by
// the gateway, authoring tools and CLI without importing a model runtime.
package contract

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var variableName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,63}$")

// ValidateVariableName is for author-defined fields. System variables (for
// example _auth_claims) remain internal to their respective executors.
func ValidateVariableName(name string) error {
	if !variableName.MatchString(name) || name == "constructor" || name == "prototype" {
		return fmt.Errorf("invalid variable name %q: start with a letter and use up to 64 letters, numbers, underscores or hyphens", name)
	}
	return nil
}

// LookupPath also traverses JSON returned as text by HTTP, function and
// model steps. An exact key takes precedence for older dotted field names.
func LookupPath(v any, path string) (any, bool) {
	for depth := 0; path != "" && depth < 48; depth++ {
		if s, ok := v.(string); ok {
			if len(s) > 10<<20 || json.Unmarshal([]byte(s), &v) != nil {
				return nil, false
			}
		}
		switch x := v.(type) {
		case map[string]any:
			if value, exists := x[path]; exists {
				return value, true
			}
			end := strings.IndexAny(path, ".[")
			if end <= 0 {
				return nil, false
			}
			var ok bool
			v, ok = x[path[:end]]
			if !ok {
				return nil, false
			}
			path = path[end:]
		case []any:
			if path[0] != '[' {
				return nil, false
			}
			end := strings.IndexByte(path, ']')
			if end < 2 {
				return nil, false
			}
			index, err := strconv.ParseUint(path[1:end], 10, 31)
			if err != nil || index >= uint64(len(x)) {
				return nil, false
			}
			v = x[index]
			path = path[end+1:]
		default:
			return nil, false
		}
		if path != "" && path[0] == '.' {
			path = path[1:]
			if path == "" || path[0] == '[' {
				return nil, false
			}
		} else if path != "" && path[0] != '[' {
			return nil, false
		}
	}
	return v, path == ""
}
