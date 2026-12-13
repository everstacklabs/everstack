package apikey

import (
	"context"
	"slices"
	"testing"
)

func TestEvaluationReadsRequireOptIn(t *testing.T) {
	scopes := []string{"evals.read", "annotations.read"}
	caps, err := PermissionCapabilities("restricted", append(slices.Clone(scopes), "evals.read"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCapabilities(caps); err != nil {
		t.Fatal(err)
	}
	if mode, got := PermissionDescription(caps); mode != "restricted" || !slices.Equal(got, scopes) {
		t.Fatalf("stored scopes did not round trip: %s %v", mode, got)
	}
	for _, scope := range scopes {
		if !Permits(caps, scope) || !Permits(nil, scope) {
			t.Fatalf("%s missing from explicit or unrestricted access", scope)
		}
		if Permits([]string{ReadOnlyPolicy}, scope) || Permits([]string{RestrictedPolicy, "api:observability.read", "api:eval_checks.write"}, scope) {
			t.Fatalf("existing keys gained %s", scope)
		}
	}
	for _, scope := range []string{"evals.write", "annotations.write", "evals.delete", "annotations.delete"} {
		if _, err := PermissionCapabilities("restricted", []string{scope}); err == nil {
			t.Errorf("granted %s", scope)
		}
	}
	if _, err := PermissionCapabilities("read_only", scopes); err == nil {
		t.Fatal("read-only preset accepted individual grants")
	}
}

func TestPermissionProfiles(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		scopes []string
		scope  string
		want   bool
	}{
		{"all", nil, "anything", true},
		{"read_only", nil, "models.read", true}, {"read_only", nil, "inference.write", false},
		{"restricted", nil, "models.read", false},
		{"restricted", []string{"agents.write"}, "agents.write", true},
		{"restricted", []string{"agents.write"}, "agents.read", false},
	} {
		caps, err := PermissionCapabilities(tc.mode, tc.scopes)
		if err != nil {
			t.Fatal(err)
		}
		if got := Permits(caps, tc.scope); got != tc.want {
			t.Fatalf("%s %v %s got %v", tc.mode, tc.scopes, tc.scope, got)
		}
		if IsBotKey(caps) {
			t.Fatal("ordinary permission policy classified as bot")
		}
		if err := ValidateCapabilities(caps); err != nil {
			t.Fatal(err)
		}
		if caps != nil && StoredHash("digest", caps) == "digest" {
			t.Fatal("old gateway could authenticate scoped key")
		}
	}
	for _, scopes := range [][]string{{"api_keys.write"}, {"inference.read"}, {"models.write"}, {"*.write"}, {"agents.admin"}, {"mcp"}} {
		if _, err := PermissionCapabilities("restricted", scopes); err == nil {
			t.Fatalf("accepted %v", scopes)
		}
	}
	if !IsBotKey([]string{}) || !IsBotKey([]string{"mcp"}) {
		t.Fatal("lost existing bot ownership")
	}
}

func TestScopedKeysCannotEnterUnclassifiedRawSurfaces(t *testing.T) {
	readonly, _ := PermissionCapabilities("read_only", nil)
	restricted, _ := PermissionCapabilities("restricted", []string{"mcp.write"})
	if Allowed(readonly, SurfaceMCP) || Allowed(restricted, SurfaceA2A) || Allowed(restricted, "") {
		t.Fatal("ungranted raw surface allowed")
	}
	if !Allowed(restricted, SurfaceMCP) {
		t.Fatal("explicit tool capability denied")
	}
}

type permissionActivity struct{ calls int }

func (r *permissionActivity) Record(keyID, tenantID string, surface Surface) { r.calls++ }
func TestOrdinaryKeyActivityIsRecordedOnceAcrossForwarding(t *testing.T) {
	for _, caps := range [][]string{nil, {ReadOnlyPolicy}, {RestrictedPolicy, "api:inference.write"}} {
		recorder := &permissionActivity{}
		previous := SetRuntime(NewRuntime(nil, recorder))
		ctx := Accept(context.Background(), "key-a", "tenant-a", caps, SurfaceInference, nil)
		Accept(ctx, "key-a", "tenant-a", caps, SurfaceInference, nil)
		SetRuntime(previous)
		if recorder.calls != 1 {
			t.Fatalf("policy %v counted %d times", caps, recorder.calls)
		}
	}
}
