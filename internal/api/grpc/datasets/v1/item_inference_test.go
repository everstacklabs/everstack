package v1

import (
	"testing"

	datasetsquery "github.com/everstacklabs/everstack/internal/query/handlers/datasets"
	"github.com/stretchr/testify/require"
)

func TestEvalHistoryServesReceiptsSeparatelyFromTokenUsage(t *testing.T) {
	item := evalRunItemToProto(&datasetsquery.EvalRunItemReadModel{TokenUsage: []byte(`{
		"answer_inference":{"estimatedUsd":0,"callCount":1},
		"grading_inference":{"unpricedCalls":1,"knownSubtotalUsd":0.003},
		"total_tokens":13}`)})
	require.NotNil(t, item.AnswerInference)
	require.NotNil(t, item.AnswerInference.EstimatedUsd)
	require.Zero(t, *item.AnswerInference.EstimatedUsd)
	require.NotNil(t, item.GradingInference)
	require.Nil(t, item.GradingInference.EstimatedUsd)
	require.Equal(t, .003, item.GradingInference.KnownSubtotalUsd)
	require.Equal(t, map[string]any{"total_tokens": float64(13)}, item.TokenUsage.AsMap())
	require.Nil(t, evalRunItemToProto(&datasetsquery.EvalRunItemReadModel{}).AnswerInference)
}
