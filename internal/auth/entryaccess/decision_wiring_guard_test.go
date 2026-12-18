package entryaccess

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const entryaccessImportPath = "github.com/everstacklabs/everstack/internal/auth/entryaccess"

// decisionNotAttached lists the files outside this package that obtain a
// decision without attaching it to a request context, each with the reason
// it cannot. Everything else that calls Decide* must also call WithDecision.
// An entry that is no longer needed fails the test, so the list cannot rot.
var decisionNotAttached = map[string]string{
	// Background recovery of a durable run. There is no request and so no
	// context a handler will read; recovery keeps its role matrix (design 3.8).
	"internal/agents/openaiapi/recovery_auth.go": "background recovery has no request context",
	// Sign-in admission. The call ends by minting a session; every later
	// request on that session gets its own decision from its own entry site.
	"internal/auth/selfhosted/transport/cloud_connect_http.go": "sign-in mints a session and ends",
	// Auth-service handlers re-check entry for the session they are asked
	// about, keyed by its external identity. The request's own decision is
	// the one its middleware attached; attaching this one would replace it
	// with a decision bound to a different identifier.
	"internal/auth/selfhosted/transport/self_hosted_handler.go": "handler-internal recheck by external identity",
	// The CLI service authenticates inside each handler, after the last
	// context is built. The decision travels on the principal the handler
	// resolves (apiKeyContext.Decision).
	"internal/api/grpc/cli/v1/server.go": "carried on the handler's own principal",
	// EntryDecision returns the decision to the SSH proxy and the shell
	// signature check. Neither has a request context: an SSH connection is
	// not an HTTP request, and the signature branch only reports an error.
	"internal/ssh/keys.go": "returned to callers that have no request context",
}

// These files recheck membership under an existing authorization. Replacing
// the initiating decision with a recheck would lose the original constraints.
// Pin the kind and count of lookups so a new entry site still needs review.
var membershipRechecks = map[string]int{
	"internal/hosting/authority/authority.go": 1, // standing approval for one worker action
	"internal/hosting/buckets/store.go":       1, // injects the post-I/O membership lookup
	"internal/hosting/projects/products.go":   2, // request recheck and its retry
}

// Every entry site outside this package must use Decide* and carry the
// decision to the handler (design 3.1, 3.3). This walks the repository and
// fails when a file, test files included, reaches an Allowed* function of
// this package: a bare bool cannot be carried, so a new Allowed* caller is a
// path with no decision. It also fails when a non-test file calls Decide*
// and never calls WithDecision, except for the documented cases above.
//
// Not covered: a file that calls both but on different paths (the wiring
// tests in each entry package prove the paths), a function value passed
// around under another name, a wrapper package that re-exports Allowed*
// (its own file would trip this test), and generated or vendored code under
// the directories skipped below.
func TestEntrySitesCarryTheDecision(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	skipDirs := map[string]bool{".git": true, "node_modules": true, "dist": true, ".artifacts": true, ".turbo": true, ".worktrees": true, "vendor": true}
	var allowedCallers, dotImports, notAttached []string
	exempted := map[string]bool{}
	importers := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[d.Name()] || rel == "internal/auth/entryaccess" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		// Only the few files that import this package are parsed.
		if !bytes.Contains(body, []byte(entryaccessImportPath)) {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, body, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			return nil
		}
		names := map[string]bool{}
		for _, spec := range file.Imports {
			if p, _ := strconv.Unquote(spec.Path.Value); p != entryaccessImportPath {
				continue
			}
			switch {
			case spec.Name == nil:
				names["entryaccess"] = true
			case spec.Name.Name == ".":
				dotImports = append(dotImports, rel)
			case spec.Name.Name != "_":
				names[spec.Name.Name] = true
			}
		}
		if len(names) == 0 {
			return nil
		}
		importers++
		decides, memberships, attaches := 0, 0, false
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || !names[pkg.Name] {
				return true
			}
			switch name := sel.Sel.Name; {
			case strings.HasPrefix(name, "Allowed"):
				allowedCallers = append(allowedCallers, rel+":"+strconv.Itoa(fset.Position(sel.Pos()).Line)+" "+name)
			case strings.HasPrefix(name, "Decide"):
				decides++
				if name == "DecideMembership" {
					memberships++
				}
			case name == "WithDecision":
				attaches = true
			}
			return true
		})
		if want, ok := membershipRechecks[rel]; ok {
			if decides != want || memberships != want || attaches {
				t.Errorf("%s must only recheck membership (%d lookups) and preserve the initiating decision", rel, want)
			}
			exempted[rel] = true
			return nil
		}
		if strings.HasSuffix(rel, "_test.go") || decides == 0 || attaches {
			return nil
		}
		if _, ok := decisionNotAttached[rel]; ok {
			exempted[rel] = true
			return nil
		}
		notAttached = append(notAttached, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if importers == 0 {
		t.Fatal("no importer of entryaccess found: the walk is not reaching the entry sites")
	}
	if len(dotImports) > 0 {
		t.Errorf("entryaccess must not be dot-imported (its calls could not be told apart): %v", dotImports)
	}
	if len(allowedCallers) > 0 {
		t.Errorf("use the matching Decide* and carry the decision; Allowed* is for this package only:\n  %s", strings.Join(allowedCallers, "\n  "))
	}
	if len(notAttached) > 0 {
		t.Errorf("these files call Decide* and never WithDecision; attach the decision where the handler's context is built, or add the file to decisionNotAttached with the reason it cannot: %v", notAttached)
	}
	for rel := range membershipRechecks {
		if !exempted[rel] {
			t.Errorf("stale membership recheck entry: %s", rel)
		}
	}
	var stale []string
	for rel := range decisionNotAttached {
		if !exempted[rel] {
			stale = append(stale, rel)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("decisionNotAttached entries that are no longer needed (file gone, no Decide* call, or it now attaches): %v", stale)
	}
}
