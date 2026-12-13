package memory

import (
	"context"
	"fmt"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/stretchr/testify/require"
)

func TestBatchEmbeddingContributesOncePerDispatch(t *testing.T) {
	_, router := testEmbeddingBundle("studio", func(ctx context.Context, r gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
		if fmt.Sprint(r.Input) == "managed" {
			billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{AttemptID: "managed", InputTokens: 7, Provider: "actual", Model: "embed-v1", Modality: billingmeter.MetricEmbeddings, Priceable: true, CatalogUSD: .0002})
		}
		return gw.EmbeddingsResponse{Model: "actual", Usage: &gw.Usage{PromptTokens: 9, TotalTokens: 9}, Embedding: []float64{1}}, nil
	})
	var run inferenceusage.Recorder
	ctx, finish := inferenceusage.Scope(t.Context(), &run)
	_, err := NewEmbedderWithRouter(router).EmbedBatch(ctx, "test-embedding-model", []string{"managed", "unmetered", "second"})
	finish()
	require.NoError(t, err)
	calls := run.Calls()
	require.Len(t, calls, 3)
	total := inferenceusage.Sum(calls)
	require.Equal(t, 25, total.Input)
	require.Equal(t, .0002, total.USD)
	require.Equal(t, 2, total.Unpriced)
}
