package serve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestDirectSandboxHandlersRequireOwnership(t *testing.T) {
	expected := map[string]bool{
		"sandboxLogsHandler":                false,
		"sandboxStatsHandler":               false,
		"sandboxEventsHandler":              false,
		"sandboxFilesHandler":               false,
		"sandboxFileSearchHandler":          false,
		"sandboxSSHInfoHandler":             false,
		"sandboxCommandHandler":             false,
		"sandboxExecuteCodeHandler":         false,
		"sandboxMetricsWatchHandler":        false,
		"sandboxPingHandler":                false,
		"sandboxCommandInterruptHandler":    false,
		"sandboxCommandStatusHandler":       false,
		"sandboxCommandLogsHandler":         false,
		"sandboxCreateCodeCtxHandler":       false,
		"sandboxListCodeCtxHandler":         false,
		"sandboxGetCodeCtxHandler":          false,
		"sandboxDeleteCodeCtxHandler":       false,
		"sandboxDeleteCodeCtxByLangHandler": false,
		"sandboxInterruptCodeHandler":       false,
		"sandboxFileInfoHandler":            false,
		"sandboxDeleteFilesHandler":         false,
		"sandboxFilePermissionsHandler":     false,
		"sandboxMoveFilesHandler":           false,
		"sandboxSearchFilesExecdHandler":    false,
		"sandboxBulkUploadHandler":          false,
		"sandboxReplaceFileHandler":         false,
		"sandboxUploadFileHandler":          false,
		"sandboxDownloadFileHandler":        false,
		"sandboxCreateDirsHandler":          false,
		"sandboxDeleteDirsHandler":          false,
		"sandboxMetricsHandler":             false,
		"sandboxRenewExpirationHandler":     false,
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "start_api.go", nil, 0)
	if err != nil {
		t.Fatalf("parse start_api.go: %v", err)
	}

	ast.Inspect(file, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range assign.Lhs {
			identifier, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			if _, tracked := expected[identifier.Name]; !tracked {
				continue
			}
			expected[identifier.Name] = true
			if i >= len(assign.Rhs) || !callsRequireSandboxOwnership(assign.Rhs[i]) {
				t.Errorf("%s assignment at %s does not call RequireSandboxOwnership", identifier.Name, fset.Position(assign.Pos()))
			}
		}
		return true
	})

	for name, found := range expected {
		if !found {
			t.Errorf("%s assignment was not found", name)
		}
	}
	t.Logf("covered %d direct sandbox handler bindings", len(expected))
}

func callsRequireSandboxOwnership(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "RequireSandboxOwnership"
}
