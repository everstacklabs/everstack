package v1

import (
	"testing"

	"connectrpc.com/connect"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/retention"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

func TestZeroRetentionResponseStore(t *testing.T) {
	server := &Server{}
	ordinary := retention.WithPolicy(t.Context(), false)
	protected := retention.WithPolicy(t.Context(), true)
	oldID, newID, conversationID := t.Name()+"-old", t.Name()+"-new", t.Name()+"-conversation"
	t.Cleanup(func() {
		for _, id := range []string{oldID, newID, conversationID} {
			globalResponseStore.Delete(singleTenantResponseOwner, id)
		}
	})
	server.storeResponse(ordinary, oldID, &gw.CreateResponseResponse{ID: oldID})
	if _, ok := server.lookupResponse(ordinary, oldID); !ok {
		t.Fatal("ordinary storage did not work")
	}
	server.storeResponse(protected, newID, &gw.CreateResponseResponse{ID: newID})
	server.storeConversation(protected, conversationID, &gw.CreateResponseResponse{ID: conversationID}, nil)
	if _, ok := server.lookupResponse(protected, oldID); ok {
		t.Fatal("old content served")
	}
	if _, _, err := server.previousResponse(protected, oldID); err == nil {
		t.Fatal("old conversation served")
	}
	listed, err := server.ListResponses(protected, connect.NewRequest(&gatewaypb.ListResponsesRequest{}))
	if err != nil || len(listed.Msg.Data) != 0 {
		t.Fatalf("old content listed: %v %v", listed, err)
	}
	for _, id := range []string{newID, conversationID} {
		if _, ok := server.lookupResponse(ordinary, id); ok {
			t.Fatalf("retained protected content %s", id)
		}
	}
}
