package workflowactions

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/annotations/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/catalog/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/events/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/openai_agents/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/model_discovery/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/voice/v1"
)

// Register exactly as the gateway does. Renamed methods, missing permission
// rules and accidentally included streaming RPCs must fail CI.
func TestStudioActionCatalogTracksGatewayDescriptors(t *testing.T) {
	registry := &Registry{}
	categories := map[string]bool{}
	for _, g := range supported {
		name := "everstack." + g.service
		if !slices.Contains(surfaceauth.GatewayServices, name) {
			t.Errorf("not a mounted service: %s", name)
			continue
		}
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		registry.Register("/"+name+"/", desc.ParentFile(), http.NotFoundHandler())
		for _, method := range strings.Fields(g.methods) {
			path := "/" + name + "/" + method
			target, ok := registry.entries[path]
			if !ok {
				t.Errorf("action missing: %s", path)
				continue
			}
			categories[g.category] = true
			for _, f := range target.action.Inputs {
				if identityField(f.Name) {
					t.Errorf("%s exposed caller identity %s", path, f.Name)
				}
			}
		}
	}
	t.Logf("%d registered actions across %d categories, including the dedicated MCP tool", len(registry.entries), len(categories))
}
