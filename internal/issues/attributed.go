package issues

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/cityhash102"
	"github.com/jmoiron/sqlx"
)

// signatureFingerprint mirrors chFingerprint for server-generated error
// signatures. ClickHouse hex(UInt64) suppresses leading zero bytes.
func signatureFingerprint(signature string) string {
	fp := fmt.Sprintf("%016x", cityhash102.CityHash64([]byte(signature), uint32(len(signature))))
	for len(fp) > 2 && strings.HasPrefix(fp, "00") {
		fp = fp[2:]
	}
	return fp
}

// CountAttributedOpen applies the Issues timeline's triage rules to the
// last occurrence of each error signature inside a verified resource scope.
// The optional alerts registry is not required to count a new issue.
func CountAttributedOpen(ctx context.Context, q sqlx.QueryerContext, tenant string, latest map[string]time.Time) (int, error) {
	seen := make(map[string]time.Time, len(latest))
	ids := make([]string, 0, len(latest))
	for signature, last := range latest {
		id := signatureFingerprint(signature)
		if prev, ok := seen[id]; !ok {
			ids = append(ids, id)
		} else if !last.After(prev) {
			continue
		}
		seen[id] = last
	}
	states, err := ReadStates(ctx, q, tenant, ids)
	if err != nil {
		return 0, err
	}
	count := 0
	for id, last := range seen {
		status := StatusUnresolved
		if st, ok := states[id]; ok {
			status, _, _, _ = deriveStatus(&st, last)
		}
		if matchesStatus(StatusUnresolved, status) {
			count++
		}
	}
	return count, nil
}
