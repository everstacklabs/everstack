package surfaceauth

import (
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func permissionProcedure(capabilities []string, procedure string) bool {
	return procedureRules[procedure].permitsKey(capabilities)
}

// A review agreement joins two resources. Machine credentials do not go
// through the dashboard member checks, so enforce every grant at the edge.
func (r rule) permitsKey(capabilities []string) bool {
	return r.Key != "" && apikey.Permits(capabilities, r.Key) &&
		(r.AlsoKey == "" || apikey.Permits(capabilities, r.AlsoKey))
}

type permissionRoute struct {
	procedure string
	method    string
	path      *regexp.Regexp
	access    rule
}

var permissionRoutes, sandboxRoutes []permissionRoute
var permissionRoutesOnce sync.Once

// Reuse the protobuf's actual HTTP bindings, never HTTP verb/name guessing.
// Machine credentials and CLI logins consult separate grants on each binding.
func loadPermissionRoutes() {
	var add func(*annotations.HttpRule, rule, string)
	add = func(binding *annotations.HttpRule, access rule, procedure string) {
		if binding == nil {
			return
		}
		method, path := "", ""
		switch p := binding.Pattern.(type) {
		case *annotations.HttpRule_Get:
			method, path = http.MethodGet, p.Get
		case *annotations.HttpRule_Post:
			method, path = http.MethodPost, p.Post
		case *annotations.HttpRule_Put:
			method, path = http.MethodPut, p.Put
		case *annotations.HttpRule_Patch:
			method, path = http.MethodPatch, p.Patch
		case *annotations.HttpRule_Delete:
			method, path = http.MethodDelete, p.Delete
		}
		if path != "" && (access.Key != "" || sandboxPath(path)) {
			// Complex wildcard bindings require an explicit classification.
			if !strings.Contains(path, "=") {
				parts := regexp.MustCompile(`\{[^}]+\}`).Split(path, -1)
				pattern := "^"
				for i, part := range parts {
					if i > 0 {
						pattern += `[^/]+`
					}
					pattern += regexp.QuoteMeta(part)
				}
				route := permissionRoute{procedure, method, regexp.MustCompile(pattern + "$"), access}
				if access.Key != "" {
					permissionRoutes = append(permissionRoutes, route)
				}
				if sandboxPath(path) {
					sandboxRoutes = append(sandboxRoutes, route)
				}
			}
		}
		for _, extra := range binding.AdditionalBindings {
			add(extra, access, procedure)
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		services := file.Services()
		for i := 0; i < services.Len(); i++ {
			svc := services.Get(i)
			for j := 0; j < svc.Methods().Len(); j++ {
				method := svc.Methods().Get(j)
				procedure := "/" + string(svc.FullName()) + "/" + string(method.Name())
				r := procedureRules[procedure]
				if !proto.HasExtension(method.Options(), annotations.E_Http) {
					continue
				}
				if rule, ok := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule); ok {
					add(rule, r, procedure)
				}
			}
		}
		return true
	})
}

func permissionHTTP(capabilities []string, method, path string) bool {
	// Connect and gRPC URLs pass through HTTP auth on some installations.
	if r := procedureRules[path]; r.Key != "" {
		return method == http.MethodPost && r.permitsKey(capabilities)
	}
	path = strings.TrimPrefix(path, "/openai")
	switch method + " " + path {
	case "POST /v1/chat/completions", "POST /v1/responses", "POST /v1/embeddings", "POST /v1/messages":
		return apikey.Permits(capabilities, "inference.write")
	case "GET /v1/models", "GET /v1/gateway/models":
		return apikey.Permits(capabilities, "models.read")
	}
	permissionRoutesOnce.Do(loadPermissionRoutes)
	// Overlapping HTTP templates can classify an operation differently. Deny
	// unless every matching classification is permitted; the RPC hop checks
	// the selected procedure again as defense in depth.
	matched := false
	for _, route := range permissionRoutes {
		if route.method == method && route.path.MatchString(path) {
			matched = true
			if !route.access.permitsKey(capabilities) {
				return false
			}
		}
	}
	return matched
}

// SandboxProcedure maps only unambiguous, classified AgentsService bindings.
// The in-process REST server does not run Connect interceptors. Never infer a
// permission from the HTTP verb or admit an entire path prefix.
func SandboxProcedure(method, path string) (string, bool) {
	// This custom handler shadows GET /v1/sandbox/{sandbox_id}/events.
	if !sandboxPath(path) || path == "/v1/sandbox/egress/events" {
		return "", false
	}
	permissionRoutesOnce.Do(loadPermissionRoutes)
	var proc string
	for _, route := range sandboxRoutes {
		if route.method != method || !route.path.MatchString(path) {
			continue
		}
		if proc != "" && proc != route.procedure {
			return "", false
		}
		proc = route.procedure
	}
	_, known := AccessFor(proc)
	return proc, known && strings.HasPrefix(proc, "/everstack.agents.v1.AgentsService/")
}

func sandboxPath(path string) bool {
	for _, base := range []string{"/v1/sandbox", "/v1/sandbox-recovery", "/v1/volumes", "/v1/settings/ssh-keys"} {
		if path == base || strings.HasPrefix(path, base+"/") {
			return true
		}
	}
	return false
}
