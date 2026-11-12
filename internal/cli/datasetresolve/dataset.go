// Package datasetresolve provides consistent CLI dataset name and ID resolution.
package datasetresolve

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

const pageSize = int32(100)

// ErrNotFound identifies a dataset resolution miss.
var ErrNotFound = errors.New("dataset not found")

// Resolve gives an exact ID match precedence over name matches. A name must
// identify exactly one dataset.
func Resolve(ctx context.Context, factory *client.Factory, tenantID, identifier string) (*datasetsv1.Dataset, error) {
	var idMatch *datasetsv1.Dataset
	nameMatches := make([]*datasetsv1.Dataset, 0, 1)
	err := cmdutil.Paginate(pageSize, func(limit, offset int32) ([]*datasetsv1.Dataset, error) {
		resp, err := factory.Datasets().ListDatasets(ctx, connect.NewRequest(&datasetsv1.ListDatasetsRequest{TenantId: tenantID, Limit: &limit, Offset: &offset}))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetDatasets(), nil
	}, func(item *datasetsv1.Dataset) bool {
		if item.GetId() == identifier {
			idMatch = item
		}
		if item.GetName() == identifier {
			nameMatches = append(nameMatches, item)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	if idMatch != nil {
		return idMatch, nil
	}
	if len(nameMatches) == 1 {
		return nameMatches[0], nil
	}
	if len(nameMatches) == 0 {
		return nil, fmt.Errorf("%w: dataset %q was not found", ErrNotFound, identifier)
	}
	sort.Slice(nameMatches, func(i, j int) bool { return nameMatches[i].GetId() < nameMatches[j].GetId() })
	candidates := make([]string, 0, len(nameMatches))
	for _, candidate := range nameMatches {
		candidates = append(candidates, fmt.Sprintf("%s (%s)", candidate.GetName(), candidate.GetId()))
	}
	return nil, fmt.Errorf("dataset name %q is ambiguous; candidates: %s", identifier, strings.Join(candidates, ", "))
}
