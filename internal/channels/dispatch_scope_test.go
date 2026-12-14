package channels

import (
	"context"
	"strings"
	"testing"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
)

func TestDispatchSelectionIsBoundToOriginalConnection(t *testing.T) {
	d := NewAgentDispatcher(nil, nil)
	m := InboundMessage{TenantID: "tenant-a", ChannelConfigID: "channel-a", Platform: PlatformDiscord, PlatformChannelRef: "room", Text: "choose for me"}
	var button string
	_, err := d.Dispatch(t.Context(), m, []agentrt.AgentCatalogEntry{{ID: "a", Name: "One"}, {ID: "b", Name: "Two"}}, func(_ context.Context, _, _ string, out OutboundMessage) (string, error) {
		button = out.Actions[0].ID
		return "sent", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(button, ":", 3)
	valid := Interaction{TenantID: m.TenantID, ChannelConfigID: m.ChannelConfigID, Platform: m.Platform, PlatformChannelRef: m.PlatformChannelRef}
	for _, field := range []string{"tenant", "config", "room", "platform", "choice"} {
		other, choice := valid, parts[2]
		switch field {
		case "tenant":
			other.TenantID = "tenant-b"
		case "config":
			other.ChannelConfigID = "channel-b"
		case "room":
			other.PlatformChannelRef = "other"
		case "platform":
			other.Platform = PlatformSlack
		case "choice":
			choice = "not-suggested"
		}
		if _, _, err := d.HandleDispatchInteraction(t.Context(), other, parts[1], choice); err == nil {
			t.Fatalf("accepted foreign %s", field)
		}
	}
	if _, _, err := d.HandleDispatchInteraction(t.Context(), valid, parts[1], parts[2]); err != nil {
		t.Fatalf("owner lost selection: %v", err)
	}
	if _, _, err := d.HandleDispatchInteraction(t.Context(), valid, parts[1], parts[2]); err == nil {
		t.Fatal("accepted duplicate")
	}
}
