package v1

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestWorkflowToolAccessUsesRequestPermissions(t *testing.T) {
	tests := []struct {
		name      string
		scopes    []string
		withKey   bool
		wantRead  bool
		wantWrite bool
	}{
		{name: "self hosted unrestricted", wantRead: true, wantWrite: true},
		{name: "agents only", scopes: []string{"agents.write"}, withKey: true},
		{name: "workflow read", scopes: []string{"agents.write", "workflows.read"}, withKey: true, wantRead: true},
		{name: "workflow write", scopes: []string{"agents.write", "workflows.write"}, withKey: true, wantWrite: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.withKey {
				capabilities, err := apikey.PermissionCapabilities("restricted", tt.scopes)
				if err != nil {
					t.Fatal(err)
				}
				ctx = contextkeys.WithAPIKeySurfaces(ctx, capabilities)
			}
			access := workflowToolAccessForContext(ctx)
			if access.Read != tt.wantRead || access.Write != tt.wantWrite {
				t.Fatalf("access = %+v, want read=%t write=%t", access, tt.wantRead, tt.wantWrite)
			}
		})
	}
}

func TestWorkflowToolPermissionClassification(t *testing.T) {
	readOnly := workflowToolAccess{Read: true}
	if !workflowToolPermitted("get_workflow", readOnly) || workflowToolPermitted("run_workflow", readOnly) || workflowToolPermitted("create_workflow", readOnly) {
		t.Fatal("workflow read/write tools were not classified separately")
	}
	if !workflowToolPermitted("list_notify_targets", workflowToolAccess{}) {
		t.Fatal("non-workflow-resource helper should retain its existing availability")
	}
}
