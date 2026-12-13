package executors

import (
	"context"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// maxHTTPNodeResponseBytes caps how much of a response an httpRequest node
// reads into memory.
const maxHTTPNodeResponseBytes = 10 << 20

// httpNodeClient sends httpRequest node traffic. The URL is tenant-supplied,
// so it goes through the provider egress guard: on a gateway that serves more
// than one tenant it can only reach public addresses (not loopback, cluster
// services, peer pods or the metadata address), and redirects are checked on
// every hop. Self-hosted gateways keep reaching private addresses. Each
// request carries its own timeout through its context.
var httpNodeClient = httpclient.NewEgressClient(0)

// HTTPRequestExecutor handles HTTP request nodes with template variable interpolation.
type HTTPRequestExecutor struct{}

func (e *HTTPRequestExecutor) NodeType() string { return "httpRequest" }

func (e *HTTPRequestExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	return executeRequest(ctx, node, ec, false)
}

// interpolateVariables replaces {{expression}} patterns with values from the
// execution context. Supports ledger expressions ({{$prev.content}},
// {{$node.X.field}}, etc.) as well as legacy variable and metadata references.
func interpolateVariables(template string, ec *engine.ExecutionContext) string {
	// Use the ledger-aware interpolation if available
	if ec.Ledger != nil {
		return ec.Ledger.InterpolateTemplate(template, ec)
	}

	// Fallback: legacy interpolation
	result := template
	for name, value := range ec.Variables {
		placeholder := fmt.Sprintf("{{%s}}", name)
		if sv, ok := value.(string); ok {
			result = strings.ReplaceAll(result, placeholder, sv)
		}
	}
	// Also interpolate metadata
	for name, value := range ec.Metadata {
		placeholder := fmt.Sprintf("{{meta.%s}}", name)
		result = strings.ReplaceAll(result, placeholder, value)
	}
	return result
}
