package evaluations

import (
	"encoding/base64"
	"math"

	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
	"google.golang.org/protobuf/proto"
)

// Only the authenticated loopback runner receives this metadata. Keep
// headers bounded even for long tool loops. Detailed traces still contain
// the per-attempt evidence when the header can carry only the totals.
const InferenceHeader = "x-evs-eval-inference"
const maxInferenceHeader = 3072

func EncodeInference(r *usagepb.InferenceReceipt) string {
	if r == nil {
		return ""
	}
	if base64.RawURLEncoding.EncodedLen(proto.Size(r)) > maxInferenceHeader {
		r = proto.Clone(r).(*usagepb.InferenceReceipt)
		r.Calls = nil
	}
	b, err := proto.Marshal(r)
	if err != nil || base64.RawURLEncoding.EncodedLen(len(b)) > maxInferenceHeader {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func DecodeInference(s string) *usagepb.InferenceReceipt {
	if s == "" || len(s) > maxInferenceHeader {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	r := new(usagepb.InferenceReceipt)
	if err != nil || proto.Unmarshal(b, r) != nil || r.CallCount <= 0 ||
		r.UnpricedCalls < 0 || r.UnpricedCalls > r.CallCount || r.InputTokens < 0 || r.OutputTokens < 0 ||
		(len(r.Calls) > 0 && len(r.Calls) != int(r.CallCount)) ||
		r.KnownSubtotalUsd < 0 || math.IsNaN(r.KnownSubtotalUsd) || math.IsInf(r.KnownSubtotalUsd, 0) ||
		(r.EstimatedUsd == nil) != (r.UnpricedCalls > 0) ||
		(r.EstimatedUsd != nil && *r.EstimatedUsd != r.KnownSubtotalUsd) {
		return nil
	}
	return r
}
