package datasetresolve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
)

type datasetHandler struct {
	datasetsconnect.UnimplementedDatasetServiceHandler
	datasets []*datasetsv1.Dataset
}

func (h datasetHandler) ListDatasets(_ context.Context, req *connect.Request[datasetsv1.ListDatasetsRequest]) (*connect.Response[datasetsv1.ListDatasetsResponse], error) {
	if req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&datasetsv1.ListDatasetsResponse{}), nil
	}
	return connect.NewResponse(&datasetsv1.ListDatasetsResponse{Datasets: h.datasets}), nil
}

func TestResolvePrefersIDAndRejectsAmbiguousNames(t *testing.T) {
	datasets := []*datasetsv1.Dataset{
		{Id: "dataset-id", Name: "shared"},
		{Id: "other", Name: "dataset-id"},
		{Id: "second", Name: "shared"},
	}
	mux := http.NewServeMux()
	path, handler := datasetsconnect.NewDatasetServiceHandler(datasetHandler{datasets: datasets})
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	defer server.Close()
	factory := client.New(client.Options{APIURL: server.URL, APIKey: "test"})

	resolved, err := Resolve(context.Background(), factory, "tenant", "dataset-id")
	if err != nil || resolved.GetId() != "dataset-id" {
		t.Fatalf("resolved=%v err=%v", resolved, err)
	}
	_, err = Resolve(context.Background(), factory, "tenant", "shared")
	if err == nil || !strings.Contains(err.Error(), "dataset-id") || !strings.Contains(err.Error(), "second") {
		t.Fatalf("err=%v", err)
	}
}
