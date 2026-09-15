//go:build !linux || !amd64 || !cgo || purego

package attributes

import json "github.com/goccy/go-json"

// platformMarshal serializes to stdlib-compatible JSON using goccy/go-json
// on platforms without sonic support (non-Linux/amd64, CGO disabled — which
// includes the CGO_ENABLED=0 release builds — or purego). Output must remain
// byte-identical to encoding/json — json_fast_test.go enforces this.
// Linux/amd64+cgo builds use json_fast.go (sonic) instead.
var platformMarshal = json.Marshal
