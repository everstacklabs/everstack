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
	method string
	path   *regexp.Regexp
	access rule
}

var permissionRoutes []permissionRoute
var permissionRoutesOnce sync.Once

// Reuse the protobuf's actual HTTP bindings, never HTTP verb/name guessing.
// Only bindings with a Key scope are eligible. Access is not consulted.
func loadPermissionRoutes() {
	var add func(*annotations.HttpRule, rule)
	add = func(binding *annotations.HttpRule, access rule) {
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
		if path != "" {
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
				permissionRoutes = append(permissionRoutes, permissionRoute{method, regexp.MustCompile(pattern + "$"), access})
			}
		}
		for _, extra := range binding.AdditionalBindings {
			add(extra, access)
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		services := file.Services()
		for i := 0; i < services.Len(); i++ {
			svc := services.Get(i)
			for j := 0; j < svc.Methods().Len(); j++ {
				method := svc.Methods().Get(j)
				r := procedureRules["/"+string(svc.FullName())+"/"+string(method.Name())]
				if r.Key == "" || !proto.HasExtension(method.Options(), annotations.E_Http) {
					continue
				}
				if rule, ok := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule); ok {
					add(rule, r)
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
