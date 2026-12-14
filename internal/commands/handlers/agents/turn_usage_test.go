package agents

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	"github.com/stretchr/testify/require"
)

func TestTurnReissueKeepsIdentityAndRejectsMalformedJSON(t *testing.T) {
	h := new(AgentsCommandHandler)
	cmd := NewCompleteTurnCommand("session", 1, 0, "user", "text", "", 5, 4, 9, 1, "", "completed")
	cmd.Timestamp = time.Date(2026, 10, 4, 3, 2, 1, 123456000, time.UTC)
	cmd.ModelCalls = []inferenceusage.Call{{ID: "test", Provider: "served", Model: "actual", RateVersion: "v1", Source: inferenceusage.SourceCatalog, Input: 5, Output: 4, USD: .01}}
	for range 2 {
		events, err := h.handleCompleteTurn(context.Background(), cmd)
		require.NoError(t, err)
		require.Len(t, events, 2)
		var got database.AgentTurnCompleted
		require.NoError(t, json.Unmarshal(events[0].Payload, &got))
		require.Equal(t, cmd.ID, got.ID)
		require.Equal(t, cmd.ModelCalls, got.ModelCalls)
		require.True(t, cmd.Timestamp.Equal(got.CompletedAt))
		require.JSONEq(t, "[]", string(got.ToolCalls))
	}
	cmd.Timeline = "["
	_, err := h.handleCompleteTurn(context.Background(), cmd)
	require.Error(t, err)
}
