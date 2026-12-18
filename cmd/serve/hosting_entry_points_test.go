package serve

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/stretchr/testify/require"
)

// Catch new registrations outside registerMachineRoutes as well. Generated
// RPC bindings have a separate descriptor-based inventory in each service.
const otherSandboxRoutes = `DELETE /v1/hosting/projects/{project_id} sandboxes.delete
DELETE /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id} storage.delete
DELETE /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id}/files/{object_id} storage.delete
DELETE /v1/hosting/projects/{project_id}/environments/{environment_id}/placements/{component_id} sandboxes.write
DELETE /v1/hosting/scopes/places/pins/{kind}/{ref_id} sandboxes.read
DELETE /v1/sandbox-webhooks/{webhook_id} sandboxes.delete
DELETE /v1/sandbox/app-services/{service_id} sandboxes.delete
DELETE /v1/sandbox/instances/{sandbox_id}/app sandboxes.delete
DELETE /v1/snapshots/{snapshot_id} sandboxes.delete
GET /v1/agents/capabilities agents.read
GET /v1/agents/capabilities manual
GET /v1/agents/sessions/{session_id}/events/subscribe manual
GET /v1/agents/skills/registry/browse manual
GET /v1/agents/skills/registry/search manual
GET /v1/agents/{agent_id}/lifecycle/subscribe manual
GET /v1/gateway/status manual
GET /v1/hosting/apps/{sandbox_id}/push-deploy sandboxes.read
GET /v1/hosting/capabilities sandboxes.read
GET /v1/hosting/prices sandboxes.read
GET /v1/hosting/projects sandboxes.read
GET /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id} storage.read
GET /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id}/files storage.read
GET /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id}/files/{object_id} storage.read
GET /v1/hosting/projects/{project_id}/usage sandboxes.read
GET /v1/hosting/projects/{project_slug}/environments/{environment_slug} sandboxes.read
GET /v1/hosting/scopes/nav sandboxes.read
GET /v1/hosting/scopes/overview sandboxes.read
GET /v1/hosting/scopes/places sandboxes.read
GET /v1/hosting/scopes/resolve sandboxes.read
GET /v1/hosting/unplaced sandboxes.read
GET /v1/hosting/usage sandboxes.read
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
POST /v1/agents/sessions/{session_id}/turns/stop agents.write
POST /v1/agents/sessions/{session_id}/turns/stop manual
POST /v1/agents/sessions/{session_id}/turns/stream manual
POST /v1/agents/sessions/{session_id}/user-input agents.write
POST /v1/agents/skills/resolve manual
POST /v1/hosting/me/visit sandboxes.read
POST /v1/hosting/projects sandboxes.write
POST /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets storage.write
POST /v1/hosting/projects/{project_id}/environments/{environment_id}/placements sandboxes.write
POST /v1/hosting/projects/{project_id}/environments/{environment_id}/placements/{component_id}/move sandboxes.write
POST /v1/hosting/scopes/activity/list sandboxes.read
POST /v1/hosting/scopes/instance-logs/count observability.read
POST /v1/hosting/scopes/instance-logs/list observability.read
POST /v1/hosting/scopes/logs/count observability.read
POST /v1/hosting/scopes/logs/list observability.read
POST /v1/hosting/scopes/logs/stream observability.read
POST /v1/hosting/scopes/metrics/series sandboxes.read
POST /v1/hosting/scopes/places/recents/{kind}/{ref_id} sandboxes.read
POST /v1/hosting/scopes/usage/list sandboxes.read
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
POST /v1/triggers/webhook/{path} direct
POST /v1/troopers/sessions/{session_id}/turns/stream manual
POST /v1/troopers/{trooper_id}/sessions/stream manual
POST,OPTIONS /v1/deploy/{agent_id}/invoke direct
POST,OPTIONS /v1/deploy/{agent_id}/stream direct
PUT /v1/hosting/apps/{sandbox_id}/push-deploy sandboxes.write
PUT /v1/hosting/projects/{project_id}/environments/{environment_id}/buckets/{bucket_id}/files storage.write
PUT /v1/hosting/scopes/places/pins/{kind}/{ref_id} sandboxes.read
PUT /v1/hosting/scopes/places/recents/{kind}/{ref_id} sandboxes.read`

func TestOtherMachineEntryPoints(t *testing.T) {
	var routes, channels, forwarded []string
	for _, dir := range []string{".", "../../internal/api", "../../internal/api/grpc/agents/v1", "../../internal/api/grpc/cli/v1", "../../internal/ssh", "../../internal/gateway"} {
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
				if !ok {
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
										verb := routeLiteral(arg)
										if verb == "" && !(filepath.Base(path) == "start_api.go" && f.Name.Name == "startAPI" && routeExpr(arg) == "method") {
											t.Fatalf("unreadable HTTP method in %s.%s: %s", path, f.Name, routeExpr(arg))
										}
										verbs = append(verbs, verb)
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
						case "RegisterHandlerPrefixes", "MountGRPCGatewayPrefixes", "RegisterHandlerOnPrefix", "registerProxy":
							// Prefix handlers can claim an entire route family. Pin every
							// literal and every source, even outside today's machine paths.
							first, last := 0, len(v.Args)
							switch name {
							case "RegisterHandlerPrefixes":
								first = 1
							case "RegisterHandlerOnPrefix":
								last = 1
							case "registerProxy":
								first, last = 1, 2
							}
							for _, arg := range v.Args[first:last] {
								forwarded = append(forwarded, fmt.Sprintf("%s %s %s(%s)", filepath.Base(path), f.Name, routeExpr(v.Fun), routeExpr(arg)))
							}
						case "HandlePath":
							require.NotEmpty(t, a, "unreadable verb in %s.%s", path, f.Name)
							require.NotEmpty(t, b, "unreadable route in %s.%s", path, f.Name)
							routes = append(routes, a+" "+b+" manual")
						case "registerRaw", "register", "Handle", "HandleFunc", "Path", "PathPrefix", "registerOptionalRoute", "registerOptional":
							if a == "" {
								forwarded = append(forwarded, fmt.Sprintf("%s %s %s(%s)", filepath.Base(path), f.Name, routeExpr(v.Fun), routeExpr(v.Args[0])))
								return true
							}
							if f.Name.Name == "registerMachineRoutes" && name == "register" {
								// These declarations also run against a real mux in TestMachineRouteInventory.
								return true
							}
							if !machineRoutePath(a) && !strings.HasPrefix(b, "sandboxes.") {
								return true
							}
							switch name {
							case "registerRaw":
								require.NotEmpty(t, b, "unreadable permission for %s", a)
								routes = append(routes, method[v]+" "+a+" "+b)
							case "register", "registerOptionalRoute", "registerOptional":
								require.GreaterOrEqual(t, len(v.Args), 3, "review %s", a)
								routes = append(routes, b+" "+a+" "+routeLiteral(v.Args[2]))
							default:
								routes = append(routes, method[v]+" "+a+" direct")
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
	// Hosting's dynamic forwarding site below is fed only by this table.
	// Pin the complete runtime inventory, including per-method permissions.
	for _, route := range agents.NewHostingRoutes().Freeze() {
		routes = append(routes, route.Method+" "+route.Template+" "+route.Permission)
	}
	// Count each forwarding site, including non-HTTP calls named Handle.
	// A new computed path, even with the same expression, changes this set.
	wantForwarded := []string{
		"proxy.go wireReverseProxies registerProxy(s.prefix)",
		"proxy.go registerProxy apis.RegisterHandlerPrefixes(prefix)",
		"start_api.go startAPI apis.RegisterHandlerPrefixes(\"/api/model-metrics/v1\")",
		"start_api.go startAPI apis.RegisterHandlerOnPrefix(path)",
		"start_api.go startAPI apis.RegisterHandlerPrefixes(\"/everstack.auth.v1.AuthService/\")",
		"api.go NewAPI api.RegisterHandlerOnPrefix(\"/debug\")",
		"api.go NewAPI api.RegisterHandlerPrefixes(\"/v1\")",
		"api.go NewAPI api.RegisterHandlerPrefixes(\"/openai/v1\")",
		"api.go NewAPI api.RegisterHandlerOnPrefix(\"/openapi\")",
		"api.go serverReflection a.RegisterHandlerPrefixes(v1Pattern)",
		"api.go serverReflection a.RegisterHandlerPrefixes(v1aPattern)",
		"api.go registerConnectServer a.RegisterHandlerPrefixes(prefix)",
		"api.go HandleFunc a.router.HandleFunc(path)",
		"api.go RegisterHandlerOnPrefix a.router.PathPrefix(prefix)",
		"api.go RegisterHandlerOnPrefix subRouter.PathPrefix(\"\")",
		"api.go RegisterHandlerPrefixes a.router.PathPrefix(prefix)",
		"api.go RegisterHandlerPrefixes subRouter.PathPrefix(\"\")",
		"api.go MountGRPCGatewayPrefixes a.RegisterHandlerPrefixes(prefixes)",
		"start_api.go startAPI router.Handle(template)",
		"start_api.go startAPI router.Handle(pattern)",
		"start_api.go startAPI registerOptional(pattern)",
		"hosting_projects.go registerHostingRoutes route.Handle(server)",
		"hosting_projects.go registerHostingRoutes register(route.Template)",
		"start_api.go registerMachineRoutes registerRaw(path)",
		"start_api.go startAPI router.Handle(path)",
		"start_api.go startAPI router.Handle(rt.Path)",
		"server.go resolveAPIKeyContext apikeyq.NewApiKeyByHashQueryHandler(s.db).Handle(ctx)",
	}
	// The inventory scans source files regardless of build tags. Only the
	// public export omits hosted tenant readiness and service proxies.
	marker, err := os.ReadFile("../../.github/PUBLIC_PROJECTION")
	if os.IsNotExist(err) {
		wantForwarded = append(wantForwarded,
			"tenant_readiness_ee.go registerTenantReadiness router.HandleFunc(controlplane.TenantReadinessPath)",
			"start_api.go startAPI apis.RegisterHandlerPrefixes(prefix)",
			"start_api.go startAPI apis.RegisterHandlerPrefixes(billingPrefix)",
		)
	} else {
		require.NoError(t, err)
		require.Equal(t, "everstack-public-projection-v1", strings.TrimSpace(string(marker)))
		_, err = os.Lstat("tenant_readiness_ee.go")
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.ElementsMatch(t, wantForwarded, forwarded, "unreviewed dynamic path or route forwarding site")
	sort.Strings(routes)
	require.Equal(t, otherSandboxRoutes, strings.Join(routes, "\n"))
	require.ElementsMatch(t, []string{"WS serveDatabaseClient", "WS openBrowserStreamWebSocket", "WS openShellWebSocket",
		"SSH AuthLogCallback", "SSH KeyboardInteractiveCallback", "SSH PublicKeyCallback", "SSH channel session",
		"SSH request pty-req", "SSH request window-change", "SSH request shell", "SSH request env", "hook Resolve"}, channels)
}

func routeLiteral(expr ast.Expr) string {
	if parts, ok := expr.(*ast.BinaryExpr); ok && parts.Op == token.ADD {
		left, right := routeLiteral(parts.X), routeLiteral(parts.Y)
		if left == "" || right == "" {
			return ""
		}
		return left + right
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "http" {
			switch sel.Sel.Name {
			case "MethodOptions":
				return "OPTIONS"
			case "MethodGet":
				return "GET"
			case "MethodPost":
				return "POST"
			}
		}
	}
	if l, ok := expr.(*ast.BasicLit); ok && l.Kind == token.STRING {
		s, _ := strconv.Unquote(l.Value)
		return s
	}
	return ""
}

func routeExpr(expr ast.Expr) string {
	var b strings.Builder
	if err := format.Node(&b, token.NewFileSet(), expr); err != nil {
		panic(err)
	}
	return b.String()
}

func machineRoutePath(path string) bool {
	for _, prefix := range []string{"/v1/sandbox", "/v1/snapshots", "/v1/hosting", "/v1/agents", "/v1/troopers", "/v1/deploy/", "/v1/triggers/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return strings.Contains(path, "{sandbox_id}")
}

func TestMachineRouteLiterals(t *testing.T) {
	for _, src := range []string{`"/v1/agents/"+suffix`, `prefix+"/v1/sandbox"`, `route()`, `"/v1/"+prefix+"/restart"`} {
		e, err := parser.ParseExpr(src)
		require.NoError(t, err)
		require.Empty(t, routeLiteral(e))
	}
	e, err := parser.ParseExpr(`"/v1/"+"agents/"+ "sessions"`)
	require.NoError(t, err)
	require.True(t, machineRoutePath(routeLiteral(e)))
}
