package loghistory

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The ClickHouse query masking rules ship as several copies because each
// deployment bundle must be self-contained (the public repo does not carry
// infra/). They must stay byte-identical.
func TestClickHouseQueryMaskingCopiesMatch(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	copies := []string{
		"infra/clickhouse-query-masking.xml",
		"infra/bare-metal/helm/everstack/files/clickhouse-query-masking.xml",
		"infra/reliability/helm/ha-data/files/clickhouse-query-masking.xml",
		"examples/docker-compose-with-otel/clickhouse-query-masking.xml",
	}
	var want []byte
	var wantPath string
	for _, rel := range copies {
		got, err := os.ReadFile(filepath.Join(root, rel))
		if os.IsNotExist(err) {
			continue // not every copy exists in every projection of the repo
		}
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if want == nil {
			want, wantPath = got, rel
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from %s; keep every masking copy identical", rel, wantPath)
		}
	}
	if want == nil {
		t.Skip("no masking config in this checkout")
	}
}
