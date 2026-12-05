package v1

import (
	"testing"

	storagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
)

func TestListObjectsWithoutAPurposeListsEveryPurpose(t *testing.T) {
	if got := listObjectsPurpose(storagepb.ObjectPurpose_OBJECT_PURPOSE_UNSPECIFIED); got != "" {
		t.Fatalf("unspecified purpose filters to %q, want no filter", got)
	}
	if got := listObjectsPurpose(storagepb.ObjectPurpose_OBJECT_PURPOSE_ARTIFACT); got != "artifact" {
		t.Fatalf("artifact filter = %q", got)
	}
}

func TestListObjectsPageTokens(t *testing.T) {
	for token, want := range map[string]int{"": 0, "50": 50, " 100 ": 100} {
		got, err := parseListObjectsPageToken(token)
		if err != nil || got != want {
			t.Errorf("parseListObjectsPageToken(%q) = %d, %v; want %d", token, got, err, want)
		}
	}
	for _, bad := range []string{"-1", "abc", "1e3", "99999999"} {
		if _, err := parseListObjectsPageToken(bad); err == nil {
			t.Errorf("parseListObjectsPageToken(%q) accepted a bad token", bad)
		}
	}
	for requested, want := range map[int32]int{0: 50, -5: 50, 20: 20, 100: 100, 101: 50} {
		if got := listObjectsPageSize(requested); got != want {
			t.Errorf("listObjectsPageSize(%d) = %d, want %d", requested, got, want)
		}
	}
}
