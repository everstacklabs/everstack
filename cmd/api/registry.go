package api

import (
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

type denyRule struct {
	kind   string
	name   string
	reason string
}

// cliAPIDenyList keeps services that are intentionally unavailable through
// the generic CLI surface. Each entry documents the policy reason separately.
var cliAPIDenyList = []denyRule{
	{kind: "package", name: "everstack.billing.", reason: "billing is not available in the CLI"},
	{kind: "package", name: "everstack.controlplane.", reason: "control plane APIs are operator-only"},
	{kind: "package", name: "everstack.operations.", reason: "operations APIs are operator-only"},
	{kind: "package", name: "everstack.license.", reason: "license APIs are operator-only"},
	{kind: "service", name: "everstack.firecracker.v1.FirecrackerAgent", reason: "the Firecracker agent API is operator-only"},
	{kind: "package", name: "everstack.identity.", reason: "identity internal APIs are not user-facing"},
	{kind: "package", name: "everstack.internal.", reason: "internal APIs are not user-facing"},
	{kind: "package", name: "everstack.system.", reason: "system APIs are not user-facing"},
}

type methodInfo struct {
	service protoreflect.ServiceDescriptor
	method  protoreflect.MethodDescriptor
	denied  *denyRule
}

func registryMethods() []methodInfo {
	methods := make([]methodInfo, 0)
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(file.Package()), "everstack.") {
			return true
		}
		services := file.Services()
		for i := 0; i < services.Len(); i++ {
			service := services.Get(i)
			denied := denyRuleFor(service)
			for j := 0; j < service.Methods().Len(); j++ {
				methods = append(methods, methodInfo{
					service: service,
					method:  service.Methods().Get(j),
					denied:  denied,
				})
			}
		}
		return true
	})
	sort.Slice(methods, func(i, j int) bool {
		return methods[i].displayName() < methods[j].displayName()
	})
	return methods
}

func denyRuleFor(service protoreflect.ServiceDescriptor) *denyRule {
	fullName := string(service.FullName())
	packageName := string(service.ParentFile().Package()) + "."
	for i := range cliAPIDenyList {
		rule := &cliAPIDenyList[i]
		switch rule.kind {
		case "package":
			if strings.HasPrefix(packageName, rule.name) {
				return rule
			}
		case "service":
			if fullName == rule.name {
				return rule
			}
		}
	}
	if strings.HasSuffix(fullName, "InternalService") {
		return &denyRule{kind: "service", name: fullName, reason: "internal APIs are not user-facing"}
	}
	return nil
}

func (m methodInfo) fullName() string {
	return string(m.service.FullName()) + "/" + string(m.method.Name())
}

func (m methodInfo) displayName() string {
	packageName := strings.TrimPrefix(string(m.service.ParentFile().Package()), "everstack.")
	packageName = strings.Split(packageName, ".")[0]
	return packageName + "." + string(m.service.Name()) + "/" + string(m.method.Name())
}

func (m methodInfo) streamingKind() string {
	switch {
	case m.method.IsStreamingClient() && m.method.IsStreamingServer():
		return "bidi"
	case m.method.IsStreamingClient():
		return "client"
	case m.method.IsStreamingServer():
		return "server"
	default:
		return "unary"
	}
}

func (m methodInfo) aliases() []string {
	serviceName := string(m.service.Name())
	methodName := string(m.method.Name())
	packageName := strings.TrimPrefix(string(m.service.ParentFile().Package()), "everstack.")
	packageShort := strings.Split(packageName, ".")[0]
	fullService := string(m.service.FullName())
	return []string{
		m.fullName(),
		"/" + m.fullName(),
		m.displayName(),
		serviceName + "/" + methodName,
		packageShort + "." + methodName,
		serviceName + "." + methodName,
		fullService + "." + methodName,
	}
}

func resolveMethod(methods []methodInfo, query string) (methodInfo, error) {
	query = strings.TrimSpace(query)
	matches := make([]methodInfo, 0)
	for _, method := range methods {
		for _, alias := range method.aliases() {
			if strings.EqualFold(query, alias) {
				matches = append(matches, method)
				break
			}
		}
	}
	if len(matches) == 0 {
		if rule := deniedQueryRule(query); rule != nil {
			return methodInfo{}, fmt.Errorf("%s is not available in the CLI: %s", query, rule.reason)
		}
		return methodInfo{}, fmt.Errorf("API method %q was not found; run `evs api list` to see available methods", query)
	}
	if len(matches) > 1 {
		candidates := make([]string, 0, len(matches))
		for _, match := range matches {
			candidates = append(candidates, match.displayName())
		}
		sort.Strings(candidates)
		return methodInfo{}, fmt.Errorf("API method %q is ambiguous; candidates:\n  %s", query, strings.Join(candidates, "\n  "))
	}
	if matches[0].denied != nil {
		return methodInfo{}, fmt.Errorf("%s is not available in the CLI: %s", matches[0].displayName(), matches[0].denied.reason)
	}
	return matches[0], nil
}

func deniedQueryRule(query string) *denyRule {
	lower := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(query), "/"))
	for i := range cliAPIDenyList {
		rule := &cliAPIDenyList[i]
		name := strings.ToLower(strings.TrimPrefix(rule.name, "everstack."))
		name = strings.TrimSuffix(name, ".")
		parts := strings.Split(name, ".")
		if len(parts) > 0 && (strings.HasPrefix(lower, parts[0]+".") || strings.HasPrefix(lower, "everstack."+parts[0]+".")) {
			return rule
		}
		if rule.kind == "service" && strings.Contains(lower, strings.ToLower(parts[len(parts)-1])) {
			return rule
		}
	}
	return nil
}
