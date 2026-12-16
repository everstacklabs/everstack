package serve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Catch new registrations outside registerMachineRoutes as well. Generated
// RPC bindings have a separate descriptor-based inventory in each service.
const otherSandboxRoutes = `DELETE /v1/hosting/projects/{project_id} sandboxes.delete
DELETE /v1/hosting/projects/{project_id}/environments/{environment_id}/placements/{component_id} sandboxes.write
DELETE /v1/sandbox-webhooks/{webhook_id} sandboxes.delete
DELETE /v1/sandbox/app-services/{service_id} sandboxes.delete
DELETE /v1/sandbox/instances/{sandbox_id}/app sandboxes.delete
DELETE /v1/snapshots/{snapshot_id} sandboxes.delete
GET /v1/agents/capabilities manual
GET /v1/agents/sessions/{session_id}/events/subscribe manual
GET /v1/agents/skills/registry/browse manual
GET /v1/agents/skills/registry/search manual
GET /v1/agents/{agent_id}/lifecycle/subscribe manual
GET /v1/gateway/status manual
GET /v1/hosting/capabilities sandboxes.read
GET /v1/hosting/projects sandboxes.read
GET /v1/hosting/projects/{project_slug}/environments/{environment_slug} sandboxes.read
GET /v1/hosting/unplaced sandboxes.read
GET /v1/integrations/github/tree manual
GET /v1/sandbox-webhooks sandboxes.view
GET /v1/sandbox-webhooks/{webhook_id}/deliveries sandboxes.view
GET /v1/sandbox/app-services sandboxes.read
GET /v1/sandbox/app-services/{service_id}/connect sandboxes.write
GET /v1/sandbox/egress/events manual
GET /v1/sandbox/egress/policy manual
GET /v1/sandbox/instances/{sandbox_id}/app sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/app/releases/{release_id} sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/icon sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/logs sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/preview sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/app/variables sandboxes.read
GET /v1/sandbox/templates manual
GET /v1/sandbox/templates/{template_id} manual
GET /v1/sandbox/traffic manual
GET /v1/sandboxes/events sandboxes.read
GET /v1/snapshots sandboxes.view
GET /v1/snapshots/{snapshot_id} sandboxes.read
PATCH /v1/hosting/projects/{project_id} sandboxes.write
POST /v1/agents/crons/{cron_id}/run manual
POST /v1/agents/memory/setup manual
POST /v1/agents/sessions/{session_id}/turns/stop manual
POST /v1/agents/sessions/{session_id}/turns/stream manual
POST /v1/agents/skills/resolve manual
POST /v1/hosting/projects sandboxes.write
POST /v1/hosting/projects/{project_id}/environments/{environment_id}/placements sandboxes.write
POST /v1/images/build sandboxes.write
POST /v1/sandbox-webhooks sandboxes.write
POST /v1/sandbox-webhooks/{webhook_id}/test sandboxes.write
POST /v1/sandbox/app-services sandboxes.write
POST /v1/sandbox/app-services/{service_id}/inspect sandboxes.write
POST /v1/sandbox/app-services/{service_id}/probe sandboxes.write
POST /v1/sandbox/app-services/{service_id}/restore sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/app sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/app/variables/detach sandboxes.write
POST /v1/snapshots sandboxes.write
POST /v1/troopers/sessions/{session_id}/turns/stream manual
POST /v1/troopers/{trooper_id}/sessions/stream manual`

func TestOtherMachineEntryPoints(t *testing.T) {
	var routes, channels []string
	for _, dir := range []string{".", "../../internal/api/grpc/agents/v1", "../../internal/api/grpc/cli/v1", "../../internal/ssh", "../../internal/gateway"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			require.NoError(t, err)
			for _, decl := range file.Decls {
				f, ok := decl.(*ast.FuncDecl)
				if !ok || f.Name.Name == "registerMachineRoutes" {
					continue
				}
				method := map[*ast.CallExpr]string{}
				ast.Inspect(f.Body, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.CallExpr:
						name := ""
						switch fn := v.Fun.(type) {
						case *ast.Ident:
							name = fn.Name
						case *ast.SelectorExpr:
							name = fn.Sel.Name
							if name == "Methods" && len(v.Args) > 0 {
								if parent, ok := fn.X.(*ast.CallExpr); ok {
									var verbs []string
									for _, arg := range v.Args {
										verbs = append(verbs, routeLiteral(arg))
									}
									method[parent] = strings.Join(verbs, ",")
								}
							}
							if name == "Upgrade" || (name == "Accept" && len(v.Args) > 1) {
								channels = append(channels, "WS "+f.Name.Name)
							}
						}
						if len(v.Args) == 0 {
							return true
						}
						a, b := routeLiteral(v.Args[0]), ""
						if len(v.Args) > 1 {
							b = routeLiteral(v.Args[1])
						}
						switch name {
						case "HandlePath":
							routes = append(routes, a+" "+b+" manual")
						case "registerRaw", "register", "Handle", "HandleFunc", "Path", "PathPrefix", "registerOptionalRoute":
							if a == "" {
								return true
							}
							if strings.HasPrefix(b, "sandboxes.") {
								routes = append(routes, method[v]+" "+a+" "+b)
							} else if strings.HasPrefix(a, "/v1/sandbox") || strings.HasPrefix(a, "/v1/snapshots") || strings.HasPrefix(a, "/v1/hosting") || strings.Contains(a, "{sandbox_id}") {
								require.GreaterOrEqual(t, len(v.Args), 3, "review %s", a)
								routes = append(routes, b+" "+a+" "+routeLiteral(v.Args[2]))
							}
						case "HasPrefix":
							if b == "/wh/" {
								channels = append(channels, "hook "+f.Name.Name)
							}
						}
					case *ast.KeyValueExpr:
						if id, ok := v.Key.(*ast.Ident); ok && strings.HasSuffix(id.Name, "Callback") && strings.HasSuffix(dir, "/ssh") {
							channels = append(channels, "SSH "+id.Name)
						}
					case *ast.CaseClause:
						if f.Name.Name == "handleSession" && strings.HasSuffix(dir, "/ssh") {
							for _, item := range v.List {
								channels = append(channels, "SSH request "+routeLiteral(item))
							}
						}
					case *ast.BinaryExpr:
						if f.Name.Name == "handleConnection" && strings.HasSuffix(dir, "/ssh") {
							if call, ok := v.X.(*ast.CallExpr); ok {
								if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ChannelType" {
									channels = append(channels, "SSH channel "+routeLiteral(v.Y))
								}
							}
						}
					}
					return true
				})
			}
		}
	}
	sort.Strings(routes)
	require.Equal(t, otherSandboxRoutes, strings.Join(routes, "\n"))
	require.ElementsMatch(t, []string{"WS serveDatabaseClient", "WS openBrowserStreamWebSocket", "WS openShellWebSocket",
		"SSH AuthLogCallback", "SSH KeyboardInteractiveCallback", "SSH PublicKeyCallback", "SSH channel session",
		"SSH request pty-req", "SSH request window-change", "SSH request shell", "SSH request env", "hook Resolve"}, channels)
}

func routeLiteral(expr ast.Expr) string {
	if parts, ok := expr.(*ast.BinaryExpr); ok && parts.Op == token.ADD {
		return routeLiteral(parts.X) + routeLiteral(parts.Y)
	}
	if l, ok := expr.(*ast.BasicLit); ok && l.Kind == token.STRING {
		s, _ := strconv.Unquote(l.Value)
		return s
	}
	return ""
}
