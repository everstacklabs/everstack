package serve

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	agentsv1 "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

// The inventory is independent of the production declarations. A new
// endpoint must be classified here and exercised by the policy matrix.
const machineRouteInventory = `* /v1/sandbox/instances/{sandbox_id}/browser/stream sandboxes.write
* /v1/sandbox/instances/{sandbox_id}/shell sandboxes.write
* /v1/sandbox/{sandbox_id}/events/stream sandboxes.read
* /v1/sandbox/{session_id}/browser/stream sandboxes.write
* /v1/sandbox/{session_id}/logs/stream sandboxes.read
* /v1/sandbox/{session_id}/shell sandboxes.write
* /v1/sandbox/{session_id}/stats/stream sandboxes.read
DELETE /v1/sandbox/instances/{sandbox_id} sandboxes.delete
DELETE /v1/sandbox/instances/{sandbox_id}/process/sessions/{exec_session_id} sandboxes.delete
DELETE /v1/sandbox/instances/{sandbox_id}/shell-sessions/{shell_session_id} sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/code sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/code/contexts sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/code/contexts/{context_id} sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/command sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/directories sandboxes.delete
DELETE /v1/sandbox/{sandbox_id}/files sandboxes.delete
DELETE /v1/sandbox/{session_id}/shell-sessions/{shell_session_id} sandboxes.delete
GET /v1/sandbox/instances/{sandbox_id}/fs/download sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/fs/list sandboxes.view
GET /v1/sandbox/instances/{sandbox_id}/process/sessions sandboxes.view
GET /v1/sandbox/instances/{sandbox_id}/process/sessions/{exec_session_id}/commands/{command_id} sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/process/sessions/{exec_session_id}/commands/{command_id}/logs sandboxes.read
GET /v1/sandbox/instances/{sandbox_id}/shell-sessions sandboxes.view
GET /v1/sandbox/instances/{sandbox_id}/ssh-info sandboxes.read
GET /v1/sandbox/{sandbox_id}/code/contexts sandboxes.view
GET /v1/sandbox/{sandbox_id}/code/contexts/{context_id} sandboxes.read
GET /v1/sandbox/{sandbox_id}/command/status/{cmd_id} sandboxes.read
GET /v1/sandbox/{sandbox_id}/command/{cmd_id}/logs sandboxes.read
GET /v1/sandbox/{sandbox_id}/files/download sandboxes.read
GET /v1/sandbox/{sandbox_id}/files/info sandboxes.read
GET /v1/sandbox/{sandbox_id}/files/search sandboxes.read
GET /v1/sandbox/{sandbox_id}/logs/history sandboxes.read
GET /v1/sandbox/{sandbox_id}/metrics sandboxes.read
GET /v1/sandbox/{sandbox_id}/metrics/watch sandboxes.read
GET /v1/sandbox/{sandbox_id}/ping sandboxes.read
GET /v1/sandbox/{session_id}/files sandboxes.read
GET /v1/sandbox/{session_id}/files/search sandboxes.read
GET /v1/sandbox/{session_id}/shell-sessions sandboxes.view
POST /v1/sandbox/instances/{sandbox_id}/archive sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/fs/delete sandboxes.delete
POST /v1/sandbox/instances/{sandbox_id}/fs/mkdir sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/fs/move sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/fs/permissions sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/fs/upload sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/process/sessions sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/process/sessions/{exec_session_id}/exec sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/recover sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/restore sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/start sandboxes.write
POST /v1/sandbox/instances/{sandbox_id}/stop sandboxes.write
POST /v1/sandbox/{sandbox_id}/code sandboxes.write
POST /v1/sandbox/{sandbox_id}/code/context sandboxes.write
POST /v1/sandbox/{sandbox_id}/command sandboxes.write
POST /v1/sandbox/{sandbox_id}/directories sandboxes.write
POST /v1/sandbox/{sandbox_id}/files/bulk-upload sandboxes.write
POST /v1/sandbox/{sandbox_id}/files/mv sandboxes.write
POST /v1/sandbox/{sandbox_id}/files/permissions sandboxes.write
POST /v1/sandbox/{sandbox_id}/files/replace sandboxes.write
POST /v1/sandbox/{sandbox_id}/files/upload sandboxes.write
POST /v1/sandbox/{sandbox_id}/renew-expiration sandboxes.write`

type machineRoute struct{ method, path, permission string }

func machineRoutes(t *testing.T, router *mux.Router) (func(*agentsv1.Server, func(http.HandlerFunc) http.Handler), []machineRoute) {
	t.Helper()
	permissions := map[*mux.Route]string{}
	bind := registerMachineRoutes(func(pattern, permission string, h http.HandlerFunc) *mux.Route {
		route := router.Handle(pattern, withRawPermission(nil, pattern, permission, h))
		permissions[route] = permission
		return route
	})
	var routes []machineRoute
	var inventory []string
	require.NoError(t, router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, err := route.GetPathTemplate()
		if err != nil {
			return err
		}
		methods, err := route.GetMethods()
		if err != nil {
			methods = []string{"*"}
		}
		for _, method := range methods {
			perm := permissions[route]
			inventory = append(inventory, fmt.Sprintf("%s %s %s", method, path, perm))
			if method == "*" {
				method = "GET"
			}
			routes = append(routes, machineRoute{method, path, perm})
		}
		return nil
	}))
	sort.Strings(inventory)
	require.Equal(t, machineRouteInventory, strings.Join(inventory, "\n"))
	return bind, routes
}

func TestMachineRouteInventory(t *testing.T) {
	machineRoutes(t, mux.NewRouter())
}
