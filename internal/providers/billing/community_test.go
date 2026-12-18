package billing

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

func TestCommunityRejectsNonLocalKeysBeforeDispatch(t *testing.T) {
	for _, source := range []string{billingmeter.ProvenancePlatform, billingmeter.ProvenanceTrial, "unknown"} {
		for _, meter := range []Sink{nil, newSink()} {
			p := Wrap(&fakeProvider{}, Config{Meter: meter, Provenance: source})
			if p.SupportsModel("priced-1") {
				t.Fatalf("advertised %s key", source)
			}
			if _, ok := p.(gw.Unwrapper); ok {
				t.Fatalf("exposed %s provider", source)
			}
			if _, err := p.Chat(context.Background(), gw.ChatCompletionRequest{}); !errors.Is(err, errUnsupportedKey) {
				t.Fatalf("%s: chat error %v", source, err)
			}
			if err := p.ChatStream(context.Background(), gw.ChatCompletionRequest{}, nil); !errors.Is(err, errUnsupportedKey) {
				t.Fatalf("%s: stream error %v", source, err)
			}
			if _, err := p.Embed(context.Background(), gw.EmbeddingsRequest{}); !errors.Is(err, errUnsupportedKey) {
				t.Fatalf("%s: embedding error %v", source, err)
			}
		}
	}
}
