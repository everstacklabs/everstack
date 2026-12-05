package entryaccess

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// organizations.access_enforcement decides whether an organization's role
// permissions are applied. A customer who could write it could switch their
// own enforcement off, so nothing customer-reachable may name it. This walks
// the repository (as billingidentity does for plan_limit_exempt) and fails if
// anything but the gateway's read and the migration mentions the column: a
// proto field, an RPC handler, a repository UPDATE, a frontend form.
//
// The staff-only RPC that sets it (design section 3.2) must be added to the
// allow-list here on purpose, by the change that introduces it.
//
// Not covered: SQL assembled from fragments that never spell the name whole,
// direct database access, and generated code under directories skipped below.
func TestAccessEnforcementColumnIsNotCustomerReachable(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	column := regexp.MustCompile(`(?i)access_?enforcement`)
	// access_enforcement_capable (design 3.9) is a different, read-only
	// signal reported by instances; it is not this column.
	capable := regexp.MustCompile(`(?i)access_?enforcement_?capable`)
	allowed := []string{
		"internal/auth/entryaccess/", // the read
		"services/cloud/internal/database/migrations/postgres/organizations_access_enforcement_",
	}
	skipDirs := map[string]bool{".git": true, "node_modules": true, "dist": true, ".artifacts": true, ".turbo": true, ".worktrees": true}
	scanned := map[string]bool{".go": true, ".proto": true, ".sql": true, ".ts": true, ".tsx": true, ".yaml": true, ".yml": true, ".json": true}
	var offenders []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !scanned[filepath.Ext(path)] || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		for _, prefix := range allowed {
			if strings.HasPrefix(rel, prefix) {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > 4<<20 {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		// Cheap pre-filter: the regexps only run on the few files that
		// mention enforcement at all (this walk is slow under -race).
		if !bytes.Contains(body, []byte("nforcement")) && !bytes.Contains(body, []byte("NFORCEMENT")) {
			return nil
		}
		if column.Match(capable.ReplaceAll(body, nil)) {
			offenders = append(offenders, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("organizations.access_enforcement must be written only by staff tooling, but these files name it: %v", offenders)
	}
}
