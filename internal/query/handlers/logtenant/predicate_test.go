package logtenant

import (
	"reflect"
	"strings"
	"testing"
)

func TestPredicate(t *testing.T) {
	tenant := "tenant-'?"
	clause, args := Predicate(tenant)
	want := "(LogAttributes['tenant.id'] = ? OR (LogAttributes['tenant.id'] = '' AND LogAttributes['tenant_id'] = ?))"
	if clause != want || !reflect.DeepEqual(args, []interface{}{tenant, tenant}) {
		t.Fatalf("got %q, %v", clause, args)
	}
	if strings.Contains(clause, tenant) {
		t.Fatal("tenant interpolated into SQL")
	}
}

func TestPredicateTenantPrecedence(t *testing.T) {
	_, args := Predicate("B")
	// Evaluate the SQL shape asserted in TestPredicate using its bound values.
	// Missing map entries read as empty strings in both Go and ClickHouse.
	matches := func(attrs map[string]string) bool {
		return attrs["tenant.id"] == args[0] ||
			(attrs["tenant.id"] == "" && attrs["tenant_id"] == args[1])
	}
	for _, tc := range []struct {
		name  string
		attrs map[string]string
		want  bool
	}{
		{"spoofed legacy tenant", map[string]string{"tenant.id": "A", "tenant_id": "B"}, false},
		{"canonical tenant wins", map[string]string{"tenant.id": "B", "tenant_id": "A"}, true},
		{"canonical only", map[string]string{"tenant.id": "B"}, true},
		{"legacy only", map[string]string{"tenant_id": "B"}, true},
		{"empty canonical uses legacy", map[string]string{"tenant.id": "", "tenant_id": "B"}, true},
		{"other legacy tenant", map[string]string{"tenant_id": "A"}, false},
		{"missing attributes", nil, false},
		{"empty attributes", map[string]string{}, false},
		{"empty tenant keys", map[string]string{"tenant.id": "", "tenant_id": ""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := matches(tc.attrs); got != tc.want {
				t.Fatalf("tenant B matched %v: got %v, want %v", tc.attrs, got, tc.want)
			}
		})
	}
}

func TestEmptyTenantFailsClosed(t *testing.T) {
	clause, args := Predicate("")
	if clause != "0 = 1" || len(args) != 0 {
		t.Fatalf("empty tenant could match missing attributes: %q, %v", clause, args)
	}
}
