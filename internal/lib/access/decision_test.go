package access

import (
	"reflect"
	"slices"
	"testing"
)

func TestEffective(t *testing.T) {
	defaultBinding := Binding{BuiltinRole: "org_role"}
	roles := map[string]Role{
		"writer": {ID: "writer", Permissions: []string{"agents.write"}},
		"empty":  {ID: "empty"},
		"future": {ID: "future", Permissions: []string{"future.read", "agents.read"}},
	}
	type testCase struct {
		name, orgRole, workspace string
		bindings                 []Binding
		exclusions               []Exclusion
		want                     []string
	}
	tests := []testCase{}
	for _, orgRole := range []string{"owner", "admin", "member", "viewer"} {
		tests = append(tests, testCase{name: "default " + orgRole, orgRole: orgRole, workspace: "a", bindings: []Binding{defaultBinding}, want: BuiltinPermissions(orgRole)})
	}
	tests = append(tests,
		testCase{"excluded here", "member", "a", []Binding{defaultBinding}, []Exclusion{{UserID: "u", WorkspaceID: "a"}}, []string{}},
		testCase{"excluded elsewhere", "member", "b", []Binding{defaultBinding}, []Exclusion{{UserID: "u", WorkspaceID: "a"}}, BuiltinPermissions("member")},
		testCase{"excluded globally", "viewer", "b", []Binding{defaultBinding}, []Exclusion{{UserID: "u"}}, []string{}},
		testCase{"direct adds to default", "viewer", "a", []Binding{defaultBinding, {UserID: "u", RoleID: "writer"}}, nil, append(BuiltinPermissions("viewer"), "agents.write")},
		testCase{"direct survives exclusion", "member", "a", []Binding{defaultBinding, {UserID: "u", RoleID: "writer"}}, []Exclusion{{UserID: "u"}}, []string{"agents.write"}},
		testCase{"none with scoped direct", "member", "a", []Binding{{BuiltinRole: "none"}, {UserID: "u", RoleID: "writer", WorkspaceID: "a"}}, nil, []string{"agents.write"}},
		testCase{"none outside scope", "member", "b", []Binding{{BuiltinRole: "none"}, {UserID: "u", RoleID: "writer", WorkspaceID: "a"}}, nil, []string{}},
		testCase{"empty does not enter", "member", "a", []Binding{{RoleID: "empty"}}, nil, []string{}},
		testCase{"unknown org role", "future", "a", []Binding{defaultBinding}, nil, BuiltinPermissions("viewer")},
		testCase{"unknown permission ignored", "member", "a", []Binding{{RoleID: "future"}}, nil, []string{"agents.read"}},
		testCase{"other workspace", "member", "b", []Binding{{RoleID: "writer", WorkspaceID: "a"}}, nil, []string{}},
		testCase{"other user", "member", "a", []Binding{{UserID: "other", RoleID: "writer"}}, nil, []string{}},
		testCase{"exclusion removes all member rows", "member", "a", []Binding{{BuiltinRole: "viewer", WorkspaceID: "a"}, {RoleID: "writer", WorkspaceID: "a"}}, []Exclusion{{UserID: "u", WorkspaceID: "a"}}, []string{}},
		testCase{"other user exclusion", "viewer", "a", []Binding{defaultBinding}, []Exclusion{{UserID: "other"}}, BuiltinPermissions("viewer")},
	)
	for _, orgRole := range []string{"owner", "admin"} {
		tests = append(tests, testCase{orgRole + " ignores exclusion", orgRole, "a", nil, []Exclusion{{UserID: "u"}}, BuiltinPermissions(orgRole)})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Effective("u", tt.orgRole, tt.bindings, tt.exclusions, roles, tt.workspace)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !reflect.DeepEqual(got.Sorted(), want) {
				t.Fatalf("permissions=%v want=%v", got.Sorted(), want)
			}
			if got.Empty() != (len(want) == 0) {
				t.Fatal("entry must depend only on non-empty permissions")
			}
			for _, p := range want {
				if !got.Has(p) {
					t.Fatal("missing", p)
				}
			}
		})
	}
}
func TestBuiltinPermissionSets(t *testing.T) {
	for _, role := range []string{"owner", "admin", "member", "viewer", "unknown"} {
		got := Set{}
		for _, p := range BuiltinPermissions(role) {
			got[p] = struct{}{}
		}
		for _, resource := range Resources {
			for _, action := range []Action{View, Read, Write, Delete} {
				p := resource + "." + string(action)
				want := role == "owner" || role == "admin" || (role == "member" && !slices.Contains(AdminOnly, p)) || ((role == "viewer" || role == "unknown") && (action == View || action == Read))
				if got.Has(p) != want {
					t.Errorf("%s %s=%v want=%v", role, p, got.Has(p), want)
				}
			}
		}
	}
	if !Set(nil).Empty() || Set(nil).Has("agents.read") {
		t.Fatal("zero set")
	}
}
func TestValidCustomRolePermissions(t *testing.T) {
	tests := []struct {
		name  string
		perms []string
		valid bool
	}{
		{"empty", nil, true}, {"known", []string{"agents.write", "agents.view"}, true},
		{"duplicate", []string{"agents.read", "agents.read"}, false},
		{"unknown", []string{"future.read"}, false},
	}
	for _, p := range AdminOnly {
		tests = append(tests, struct {
			name  string
			perms []string
			valid bool
		}{p, []string{p}, false})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidCustomRolePermissions(tt.perms); (err == nil) != tt.valid {
				t.Fatalf("err=%v valid=%v", err, tt.valid)
			}
		})
	}
}

func TestEffectiveComparesCanonicalIDs(t *testing.T) {
	ws := "6F9619FF-8B86-D011-B42D-00C04FC964FF"
	bindings := []Binding{{BuiltinRole: "org_role"}}
	exclusions := []Exclusion{{UserID: "user-a", WorkspaceID: "6f9619ff-8b86-d011-b42d-00c04fc964ff"}}
	if got := Effective(" USER-A ", "member", bindings, exclusions, nil, ws); !got.Empty() {
		t.Fatalf("non-canonical IDs slipped past the exclusion: %v", got.Sorted())
	}
}
