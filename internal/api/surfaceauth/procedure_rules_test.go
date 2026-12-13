package surfaceauth

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// Test-only projection keeps the original scope-validity test unchanged.
// Production has one table and never reads this projection.
var procedurePermissions = keyScopes()

func keyScopes() map[string]string {
	scopes := map[string]string{}
	for procedure, r := range procedureRules {
		if r.Key != "" {
			scopes[procedure] = r.Key
		}
	}
	return scopes
}

func goldenScopes(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile("testdata/key_scopes_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var scopes map[string]string
	if err := json.Unmarshal(data, &scopes); err != nil {
		t.Fatal(err)
	}
	return scopes
}

func TestKeyScopesGolden(t *testing.T) {
	if got, want := keyScopes(), goldenScopes(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("API key scopes changed: got %v, want %v", got, want)
	}
	for proc, r := range procedureRules {
		if r.AlsoKey != additionalScopes[proc] {
			t.Errorf("additional key scope for %s: got %q, want %q", proc, r.AlsoKey, additionalScopes[proc])
		}
	}
}

// Independent of the registry so removing the second grant fails the golden tests.
var additionalScopes = map[string]string{
	"/everstack.datasets.v1.EvalService/GetReviewQuality": "evals.read",
}

func TestKeyBehaviorGolden(t *testing.T) {
	golden := goldenScopes(t)
	cases := map[string][]string{"all": nil, "read_only": {apikey.ReadOnlyPolicy}, "restricted": {apikey.RestrictedPolicy}}
	for _, resource := range apikey.PermissionResources {
		for _, action := range []string{"read", "write"} {
			scope := resource + "." + action
			if apikey.ValidPermission(scope) {
				cases[scope] = []string{apikey.RestrictedPolicy, "api:" + scope}
			}
		}
	}
	for name, caps := range cases {
		t.Run(name, func(t *testing.T) {
			for procedure := range procedureRules {
				scope, present := golden[procedure]
				extra := additionalScopes[procedure]
				want := caps == nil || (present && apikey.Permits(caps, scope) && (extra == "" || apikey.Permits(caps, extra)))
				if got := Procedure(caps, procedure); got != want {
					t.Errorf("%s: got %v, want %v", procedure, got, want)
				}
				// Connect paths must also retain the exact historical key decision.
				if got := HTTP(caps, "POST", procedure); got != want {
					t.Errorf("HTTP POST %s: got %v, want %v", procedure, got, want)
				}
			}
			if Procedure(caps, "/everstack.future.v1.FutureService/NewMethod") != (caps == nil) {
				t.Fatal("unknown method decision changed")
			}
		})
	}
}

type routeTriple struct{ Method, Pattern, Scope string }

// Build the expected route set independently from the captured scopes and the
// protobuf HTTP annotations, including additional bindings and duplicate routes.
func goldenRoutes(t *testing.T) []routeTriple {
	t.Helper()
	var routes []routeTriple
	var add func(*annotations.HttpRule, string)
	add = func(binding *annotations.HttpRule, scope string) {
		method, path := "", ""
		switch p := binding.Pattern.(type) {
		case *annotations.HttpRule_Get:
			method, path = "GET", p.Get
		case *annotations.HttpRule_Post:
			method, path = "POST", p.Post
		case *annotations.HttpRule_Put:
			method, path = "PUT", p.Put
		case *annotations.HttpRule_Patch:
			method, path = "PATCH", p.Patch
		case *annotations.HttpRule_Delete:
			method, path = "DELETE", p.Delete
		}
		if path != "" && !strings.Contains(path, "=") {
			pattern := "^"
			for {
				before, after, found := strings.Cut(path, "{")
				pattern += regexp.QuoteMeta(before)
				if !found {
					break
				}
				_, path, found = strings.Cut(after, "}")
				if !found {
					t.Fatalf("malformed HTTP binding %q", after)
				}
				pattern += "[^/]+"
			}
			routes = append(routes, routeTriple{method, pattern + "$", scope})
		}
		for _, additional := range binding.AdditionalBindings {
			add(additional, scope)
		}
	}
	for procedure, scope := range goldenScopes(t) {
		service, method, _ := strings.Cut(strings.TrimPrefix(procedure, "/"), "/")
		descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service))
		if err != nil {
			t.Fatal(err)
		}
		m := descriptor.(protoreflect.ServiceDescriptor).Methods().ByName(protoreflect.Name(method))
		if m == nil {
			t.Fatal(procedure)
		}
		if proto.HasExtension(m.Options(), annotations.E_Http) {
			add(proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule), scope)
		}
	}
	return routes
}

func TestHTTPRoutesGolden(t *testing.T) {
	// Do not reset the once or the route slice, other existing tests use them.
	permissionRoutesOnce.Do(loadPermissionRoutes)
	var got []routeTriple
	for _, r := range permissionRoutes {
		got = append(got, routeTriple{r.method, r.path.String(), r.access.Key})
	}
	want := goldenRoutes(t)
	sortRoutes := func(routes []routeTriple) {
		slices.SortFunc(routes, func(a, b routeTriple) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	}
	sortRoutes(got)
	sortRoutes(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HTTP key routes changed:\ngot %v\nwant %v", got, want)
	}
	if len(got) == 0 {
		t.Fatal("no protobuf HTTP routes were checked")
	}
}

func classifyFailure(t *testing.T, procedure, detail string) {
	t.Helper()
	t.Errorf("classify %s in internal/api/surfaceauth (see docs/design/org-controls-rbac.md): %s", procedure, detail)
}

func TestGatewayProcedureCoverage(t *testing.T) {
	procedures := map[string]bool{}
	services := map[string]bool{}
	for _, fullName := range GatewayServices {
		if services[fullName] {
			t.Errorf("duplicate gateway service %s", fullName)
		}
		services[fullName] = true
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(fullName))
		if err != nil {
			classifyFailure(t, "/"+fullName+"/*", "missing blank import: "+err.Error())
			continue
		}
		service, ok := d.(protoreflect.ServiceDescriptor)
		if !ok {
			t.Errorf("not a service: %s", fullName)
			continue
		}
		for i := 0; i < service.Methods().Len(); i++ {
			procedure := "/" + fullName + "/" + string(service.Methods().Get(i).Name())
			procedures[procedure] = true
			if _, ok := procedureRules[procedure]; !ok {
				classifyFailure(t, procedure, "missing rule")
			}
		}
	}
	for procedure, r := range procedureRules {
		if !procedures[procedure] {
			classifyFailure(t, procedure, "not a registered gateway method")
		}
		if (r.Access == "") == (r.Exempt == "") {
			classifyFailure(t, procedure, "set exactly one of Access or Exempt")
		}
		if r.Access != "" && !access.Valid(r.Access) {
			classifyFailure(t, procedure, "invalid Access "+r.Access)
		}
		if r.Key != "" && !apikey.ValidPermission(r.Key) {
			classifyFailure(t, procedure, "invalid Key "+r.Key)
		}
		if r.AlsoKey != "" && (r.Key == "" || r.Key == r.AlsoKey || !apikey.ValidPermission(r.AlsoKey)) {
			classifyFailure(t, procedure, "invalid AlsoKey "+r.AlsoKey)
		}
	}
}

func TestDeleteClassification(t *testing.T) {
	for procedure, r := range procedureRules {
		method := procedure[strings.LastIndex(procedure, "/")+1:]
		for _, prefix := range []string{"Delete", "Purge", "Destroy", "Remove", "Clear", "Drop", "Truncate"} {
			if strings.HasPrefix(method, prefix) && !strings.HasSuffix(r.Access, ".delete") {
				classifyFailure(t, procedure, "destructive method must use delete")
			}
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("cannot locate repository root")
		}
		root = parent
	}
}

// Resolve the generated constructor's service-name constant from its import,
// rather than assuming the import alias matches the protobuf package name.
func constructorService(t *testing.T, root, importPath, constructor string) string {
	t.Helper()
	const module = "github.com/everstacklabs/everstack/"
	if !strings.HasPrefix(importPath, module) {
		t.Fatalf("unresolved Connect import %s", importPath)
	}
	directory := filepath.Join(root, strings.TrimPrefix(importPath, module))
	packages, err := parser.ParseDir(token.NewFileSet(), directory, func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	constant := strings.TrimSuffix(strings.TrimPrefix(constructor, "New"), "Handler") + "Name"
	for _, pkg := range packages {
		for _, file := range pkg.Files {
			for _, declaration := range file.Decls {
				gen, ok := declaration.(*ast.GenDecl)
				if !ok || gen.Tok != token.CONST {
					continue
				}
				for _, spec := range gen.Specs {
					value := spec.(*ast.ValueSpec)
					for i, name := range value.Names {
						if name.Name == constant && i < len(value.Values) {
							literal, ok := value.Values[i].(*ast.BasicLit)
							if ok && literal.Kind == token.STRING {
								fullName, err := strconv.Unquote(literal.Value)
								if err != nil {
									t.Fatal(err)
								}
								return fullName
							}
						}
					}
				}
			}
		}
	}
	t.Fatalf("cannot resolve %s in %s", constructor, importPath)
	return ""
}

func TestGatewayMountDrift(t *testing.T) {
	root := repoRoot(t)
	gateway := map[string]bool{}
	for _, name := range GatewayServices {
		gateway[name] = true
		if reason, both := NotGatewayServices[name]; both {
			t.Errorf("%s appears in both inventories (%s)", name, reason)
		}
	}
	for name, reason := range NotGatewayServices {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("missing mount reason for %s", name)
		}
	}
	found := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			alias := filepath.Base(importPath)
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			imports[alias] = importPath
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !strings.HasPrefix(selector.Sel.Name, "New") || !strings.HasSuffix(selector.Sel.Name, "ServiceHandler") {
				return true
			}
			alias, ok := selector.X.(*ast.Ident)
			if !ok {
				return true
			}
			importPath := imports[alias.Name]
			if !strings.HasSuffix(importPath, "connect") {
				return true
			}
			name := constructorService(t, root, importPath, selector.Sel.Name)
			found[name] = true
			if _, excluded := NotGatewayServices[name]; !gateway[name] && !excluded {
				classifyFailure(t, "/"+name+"/*", "handler in "+path+" is absent from service inventories")
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range gateway {
		if !found[name] {
			t.Errorf("gateway inventory has no internal handler: %s", name)
		}
	}
	// The public projection deliberately excludes hosted handlers. Check that
	// boundary in CE while retaining the positive inventory check in platform.
	marker, markerErr := os.ReadFile(filepath.Join(root, ".github", "PUBLIC_PROJECTION"))
	publicProjection := markerErr == nil
	if markerErr != nil && !os.IsNotExist(markerErr) {
		t.Fatal(markerErr)
	}
	if publicProjection && strings.TrimSpace(string(marker)) != "everstack-public-projection-v1" {
		t.Fatal("unrecognized public projection marker")
	}
	for name := range NotGatewayServices {
		if publicProjection && found[name] {
			t.Errorf("hosted handler is present in the public projection: %s", name)
		} else if !publicProjection && !found[name] {
			t.Errorf("non-gateway inventory has no internal handler: %s", name)
		}
	}
}

func TestExplainIssueClassification(t *testing.T) {
	rule, ok := procedureRules["/everstack.issues.v1.IssuesService/ExplainIssue"]
	if !ok || rule.Access != "issues.write" || rule.Key != "" {
		t.Fatalf("ExplainIssue rule: %+v, present %v", rule, ok)
	}
}
