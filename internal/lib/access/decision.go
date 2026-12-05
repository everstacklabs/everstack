package access

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// AdminOnly permissions cannot be assigned through custom roles.
var AdminOnly = []string{"api_keys.write", "api_keys.delete", "providers.write", "providers.delete"}

// BuiltinPermissions returns a fresh set of explicit permissions. Unknown org
// roles fall back to viewer; the caller is responsible for logging them.
func BuiltinPermissions(orgRole string) []string {
	permissions := []string{}
	for _, resource := range Resources {
		for _, action := range []Action{View, Read, Write, Delete} {
			p := resource + "." + string(action)
			switch orgRole {
			case "owner", "admin":
			case "member":
				if slices.Contains(AdminOnly, p) {
					continue
				}
			default:
				if action != View && action != Read {
					continue
				}
			}
			permissions = append(permissions, p)
		}
	}
	return permissions
}

// Binding grants a role to one user or all members, on one or all workspaces.
type Binding struct {
	UserID      string // Empty means all members.
	BuiltinRole string
	RoleID      string
	WorkspaceID string // Empty means all workspaces.
}

// Exclusion removes all-members grants, never direct user grants.
type Exclusion struct{ UserID, WorkspaceID string }

// Role is a custom role stored in the cloud database.
type Role struct {
	ID          string
	Permissions []string
}

// Set is a permission set. A non-empty set permits workspace entry.
type Set map[string]struct{}

func (s Set) Has(p string) bool { _, ok := s[p]; return ok }
func (s Set) Empty() bool       { return len(s) == 0 }
func (s Set) Sorted() []string {
	result := make([]string, 0, len(s))
	for p := range s {
		result = append(result, p)
	}
	sort.Strings(result)
	return result
}

// Effective unions applicable grants. No action implies any other action.
func Effective(userID, orgRole string, bindings []Binding, exclusions []Exclusion, roles map[string]Role, workspaceID string) Set {
	result := Set{}
	add := func(perms []string) {
		for _, p := range perms {
			if Valid(p) {
				result[p] = struct{}{}
			}
		}
	}
	if orgRole == "owner" || orgRole == "admin" {
		add(BuiltinPermissions(orgRole))
		return result
	}
	// IDs are compared in canonical form, so a caller passing an uppercase or
	// padded UUID cannot slip past a workspace-scoped exclusion.
	userID, workspaceID = canonID(userID), canonID(workspaceID)
	excluded := false
	for _, e := range exclusions {
		if canonID(e.UserID) == userID && (e.WorkspaceID == "" || canonID(e.WorkspaceID) == workspaceID) {
			excluded = true
		}
	}
	for _, b := range bindings {
		if b.WorkspaceID != "" && canonID(b.WorkspaceID) != workspaceID {
			continue
		}
		if b.UserID == "" {
			if excluded {
				continue
			}
		} else if canonID(b.UserID) != userID {
			continue
		}
		switch b.BuiltinRole {
		case "org_role":
			add(BuiltinPermissions(orgRole))
		case "member", "viewer":
			add(BuiltinPermissions(b.BuiltinRole))
		case "none":
		case "":
			add(roles[b.RoleID].Permissions)
		}
	}
	return result
}

func canonID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// ValidCustomRolePermissions refuses unknown, admin-only or duplicate entries.
func ValidCustomRolePermissions(perms []string) error {
	seen := Set{}
	for _, p := range perms {
		if !Valid(p) {
			return fmt.Errorf("unknown permission %q", p)
		}
		if slices.Contains(AdminOnly, p) {
			return fmt.Errorf("permission %q is admins only", p)
		}
		if seen.Has(p) {
			return fmt.Errorf("duplicate permission %q", p)
		}
		seen[p] = struct{}{}
	}
	return nil
}
