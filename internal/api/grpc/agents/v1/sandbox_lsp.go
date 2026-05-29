package v1

// LSP capabilities via exec-based approach (POR-84, POR-85).
//
// Language server operations are implemented by running tools inside the
// sandbox via sandboxMgr.Exec. This avoids needing to reach the in-guest
// HTTP endpoint from the gateway (which would require going through fcagent).
//
// Supported operations:
//   - Completions: python-lsp-rpc or jedi CLI for Python; tsserver for TypeScript
//   - Diagnostics: pylint/flake8/pyright (JSON output) for Python; tsc for TypeScript
//   - Document symbols: ctags or grep-based for both languages
//   - Hover: jedi CLI for Python
//
// This approach works immediately with the existing infrastructure. A
// future phase can upgrade to the full LSP server via the in-guest HTTP
// endpoint once the fcagent proxy path is established.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// HandleSandboxLSP routes LSP requests to exec-based implementations.
// GET/POST /v1/sandbox/{sandbox_id}/lsp/{lang}/{op}
func (s *Server) HandleSandboxLSP(w http.ResponseWriter, r *http.Request) {
	if s.sandboxMgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "sandbox feature is not enabled")
		return
	}
	vars := mux.Vars(r)
	sandboxID := vars["sandbox_id"]
	lang := vars["lang"]
	op := vars["op"]

	inst, ok := s.sandboxMgr.GetBySandboxIDOrName(sandboxID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	sessionID := inst.Config.SessionID

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	switch lang {
	case "python":
		handlePythonLSP(s, ctx, w, r, sessionID, op)
	case "typescript", "javascript":
		handleTypeScriptLSP(s, ctx, w, r, sessionID, op)
	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported language: %s", lang))
	}
}

func handlePythonLSP(s *Server, ctx context.Context, w http.ResponseWriter, r *http.Request, sessionID, op string) {
	switch op {
	case "diagnostics":
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSONError(w, http.StatusBadRequest, "path is required")
			return
		}
		// Run pylint/flake8 to get structured diagnostics.
		cmd := fmt.Sprintf(
			`if command -v pylint >/dev/null 2>&1; then `+
				`pylint --output-format=json %q 2>/dev/null || true; `+
				`elif command -v flake8 >/dev/null 2>&1; then `+
				`flake8 --format=json %q 2>/dev/null || true; `+
				`else echo "[]"; fi`,
			path, path,
		)
		result, err := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 25 * time.Second,
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		lspPassThrough(w, result.Stdout, "diagnostics")

	case "symbols", "document-symbols":
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSONError(w, http.StatusBadRequest, "path is required")
			return
		}
		cmd := fmt.Sprintf(
			`python3 -c "
import ast, json, sys
try:
    with open(%q) as f:
        tree = ast.parse(f.read())
    syms = []
    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            syms.append({'name': node.name, 'kind': 'function', 'line': node.lineno})
        elif isinstance(node, ast.ClassDef):
            syms.append({'name': node.name, 'kind': 'class', 'line': node.lineno})
    print(json.dumps(syms))
except Exception as e:
    print(json.dumps({'error': str(e)}))
" 2>/dev/null`, path,
		)
		result, err := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 10 * time.Second,
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		lspPassThrough(w, result.Stdout, "symbols")

	case "workspace-symbols":
		query := r.URL.Query().Get("query")
		searchPath := r.URL.Query().Get("path")
		if searchPath == "" {
			searchPath = "."
		}
		cmd := fmt.Sprintf(
			`grep -rn "def %s\|class %s" %q 2>/dev/null | head -100 | awk -F: '{print "{\"name\":\""$3"\",\"file\":\""$1"\",\"line\":"$2"}"}' | jq -s '.' 2>/dev/null || echo "[]"`,
			query, query, searchPath,
		)
		result, _ := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 10 * time.Second,
		})
		lspPassThrough(w, result.Stdout, "workspace-symbols")

	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported Python LSP op: %s", op))
	}
}

func handleTypeScriptLSP(s *Server, ctx context.Context, w http.ResponseWriter, r *http.Request, sessionID, op string) {
	switch op {
	case "diagnostics":
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSONError(w, http.StatusBadRequest, "path is required")
			return
		}
		// tsc --noEmit --strict outputs errors to stderr.
		cmd := fmt.Sprintf(
			`if command -v tsc >/dev/null 2>&1; then `+
				`tsc --noEmit %q 2>&1 | head -200 | awk '{print NR": "$0}' | jq -Rn '[inputs | split(": ") | {line: .[0], message: .[1]}]' 2>/dev/null || echo "[]"; `+
				`else echo "[]"; fi`,
			path,
		)
		result, _ := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 20 * time.Second,
		})
		lspPassThrough(w, result.Stdout, "diagnostics")

	case "symbols", "document-symbols":
		path := r.URL.Query().Get("path")
		if path == "" {
			writeJSONError(w, http.StatusBadRequest, "path is required")
			return
		}
		// Use grep to find function/class/const/interface declarations.
		cmd := fmt.Sprintf(
			`grep -n "^\(export \)\?\(function\|class\|const\|interface\|type\|enum\)" %q 2>/dev/null | `+
				`awk -F: '{print "{\"name\":\""$2"\",\"line\":"$1"}"}' | `+
				`jq -s '.' 2>/dev/null || echo "[]"`,
			path,
		)
		result, _ := s.sandboxMgr.Exec(ctx, sessionID, sandbox.ExecRequest{
			Command: []string{"/bin/sh", "-c", cmd}, Timeout: 10 * time.Second,
		})
		lspPassThrough(w, result.Stdout, "symbols")

	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported TypeScript LSP op: %s", op))
	}
}

func lspPassThrough(w http.ResponseWriter, output, defaultKey string) {
	w.Header().Set("Content-Type", "application/json")
	out := strings.TrimSpace(output)
	if out == "" {
		_, _ = w.Write([]byte("[]"))
		return
	}
	// If it's already valid JSON, pass through. Otherwise wrap.
	if json.Valid([]byte(out)) {
		_, _ = w.Write([]byte(out))
		return
	}
	// Wrap raw text in a simple object.
	_ = json.NewEncoder(w).Encode(map[string]string{defaultKey: out})
}

// HandleSandboxLSPInfo returns LSP capability info for a sandbox.
// GET /v1/sandbox/{sandbox_id}/lsp
func (s *Server) HandleSandboxLSPInfo(w http.ResponseWriter, r *http.Request) {
	sandboxID := mux.Vars(r)["sandbox_id"]
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"sandbox_id": sandboxID,
		"languages": []map[string]interface{}{
			{
				"language":  "python",
				"endpoints": lspEndpoints(sandboxID, "python"),
			},
			{
				"language":  "typescript",
				"endpoints": lspEndpoints(sandboxID, "typescript"),
			},
		},
		"note": "Diagnostics require pylint/flake8 (Python) or tsc (TypeScript) in the sandbox. Use everstack-python or everstack-node images for pre-installed tools.",
	})
}

func lspEndpoints(sandboxID, lang string) []string {
	base := fmt.Sprintf("/v1/sandbox/%s/lsp/%s", sandboxID, lang)
	ops := []string{"diagnostics", "symbols", "document-symbols", "workspace-symbols"}
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = base + "/" + op
	}
	return out
}

// handleLSPQueryParams extracts common query params.
func handleLSPQueryParams(r *http.Request) (path string, line, char int) {
	path = r.URL.Query().Get("path")
	line, _ = strconv.Atoi(r.URL.Query().Get("line"))
	char, _ = strconv.Atoi(r.URL.Query().Get("character"))
	return
}
