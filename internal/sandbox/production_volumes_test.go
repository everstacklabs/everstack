package sandbox

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/stretchr/testify/require"
)

func TestManagedMountUnicodeKeys(t *testing.T) {
	bucket := volstore.BucketName("instance")
	mount := func(fields string) string {
		return fmt.Sprintf(`[{"type":"r2","bucket":%q,%s}]`, bucket, fields)
	}
	raw := mount(`"subpath":"volumes/a","ſubpath":"volumes/b"`)
	var guest []StorageMountConfig
	require.NoError(t, json.Unmarshal([]byte(raw), &guest))
	require.Equal(t, "volumes/b", guest[0].SubPath)
	require.Equal(t, []string{""}, ManagedMountIDs("instance", "", raw))
	require.Equal(t, []string{"b"}, ManagedMountIDs("instance", "", mount(`"ſubpath":"volumes/b"`)))
	require.Equal(t, []string{""}, ManagedMountIDs("instance", "", mount(`"bucKet":"other"`)))
}
