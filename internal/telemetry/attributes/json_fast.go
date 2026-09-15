//go:build linux && amd64 && cgo && !purego

package attributes

import "github.com/bytedance/sonic"

// platformMarshal serializes to stdlib-compatible JSON using sonic's
// JIT-compiled marshaler on Linux/amd64 with CGO (~3000 MB/s vs ~500 MB/s
// for encoding/json). Output must remain byte-identical to encoding/json —
// json_fast_test.go enforces this on representative telemetry payloads.
// Non-matching platforms use json_fallback.go (goccy/go-json).
//
// Release builds set CGO_ENABLED=0, so production gateway binaries take the
// goccy path (~2x stdlib); CI and cgo-enabled builds take the sonic path.
var platformMarshal = sonic.Marshal
