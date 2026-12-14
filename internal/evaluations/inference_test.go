package evaluations

import (
	"math"
	"strings"
	"testing"

	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestPrivateInferenceReceiptBoundedAndPreservesExplicitZero(t *testing.T) {
	r := &usagepb.InferenceReceipt{CallCount: 1, InputTokens: 10, OutputTokens: 5, EstimatedUsd: proto.Float64(0),
		Calls: []*usagepb.ModelCallUsage{{AttemptId: "cache", EstimatedUsd: proto.Float64(0)}}}
	require.True(t, proto.Equal(r, DecodeInference(EncodeInference(r))))
	r.Calls[0].Model = strings.Repeat("x", maxInferenceHeader)
	r.EstimatedUsd = nil
	r.UnpricedCalls = 1
	s := EncodeInference(r)
	require.LessOrEqual(t, len(s), maxInferenceHeader)
	short := DecodeInference(s)
	require.NotNil(t, short)
	require.Empty(t, short.Calls)
	require.Len(t, r.Calls, 1)
	require.EqualValues(t, 1, short.UnpricedCalls)
	require.EqualValues(t, 10, short.InputTokens)
	require.Nil(t, short.EstimatedUsd)
	r.KnownSubtotalUsd = math.Inf(1)
	require.Nil(t, DecodeInference(EncodeInference(r)))
	require.Nil(t, DecodeInference("abc!"))
}
