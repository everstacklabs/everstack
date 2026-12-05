package datasets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1/datasetsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

type datasetsHandler struct {
	datasetsconnect.UnimplementedDatasetServiceHandler
	mu        sync.Mutex
	dataset   *datasetsv1.Dataset
	datasets  []*datasetsv1.Dataset
	created   *datasetsv1.CreateDatasetRequest
	batch     *datasetsv1.CreateDatasetItemBatchRequest
	batches   int
	failBatch int
	empty     bool
}

func (h *datasetsHandler) ListDatasets(_ context.Context, req *connect.Request[datasetsv1.ListDatasetsRequest]) (*connect.Response[datasetsv1.ListDatasetsResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&datasetsv1.ListDatasetsResponse{}), nil
	}
	if h.datasets != nil {
		return connect.NewResponse(&datasetsv1.ListDatasetsResponse{Datasets: h.datasets}), nil
	}
	if h.dataset == nil {
		return connect.NewResponse(&datasetsv1.ListDatasetsResponse{}), nil
	}
	return connect.NewResponse(&datasetsv1.ListDatasetsResponse{Datasets: []*datasetsv1.Dataset{h.dataset}}), nil
}

func (h *datasetsHandler) GetDataset(context.Context, *connect.Request[datasetsv1.GetDatasetRequest]) (*connect.Response[datasetsv1.GetDatasetResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return connect.NewResponse(&datasetsv1.GetDatasetResponse{Dataset: h.dataset}), nil
}

func (h *datasetsHandler) CreateDataset(_ context.Context, req *connect.Request[datasetsv1.CreateDatasetRequest]) (*connect.Response[datasetsv1.CreateDatasetResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.created = req.Msg
	h.dataset = &datasetsv1.Dataset{Id: "dataset-created", Name: req.Msg.GetName()}
	return connect.NewResponse(&datasetsv1.CreateDatasetResponse{Dataset: h.dataset}), nil
}

func (h *datasetsHandler) CreateDatasetItemBatch(_ context.Context, req *connect.Request[datasetsv1.CreateDatasetItemBatchRequest]) (*connect.Response[datasetsv1.CreateDatasetItemBatchResponse], error) {
	h.mu.Lock()
	h.batches++
	if h.failBatch > 0 && h.batches == h.failBatch {
		h.mu.Unlock()
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("temporary batch failure"))
	}
	h.batch = req.Msg
	h.mu.Unlock()
	items := make([]*datasetsv1.DatasetItem, 0, len(req.Msg.GetItems()))
	for index, item := range req.Msg.GetItems() {
		items = append(items, &datasetsv1.DatasetItem{Id: "item-" + string(rune('1'+index)), DatasetId: req.Msg.GetDatasetId(), Input: item.GetInput(), ExpectedOutput: item.GetExpectedOutput(), Metadata: item.GetMetadata()})
	}
	return connect.NewResponse(&datasetsv1.CreateDatasetItemBatchResponse{Items: items}), nil
}

func (h *datasetsHandler) ListDatasetItems(_ context.Context, req *connect.Request[datasetsv1.ListDatasetItemsRequest]) (*connect.Response[datasetsv1.ListDatasetItemsResponse], error) {
	if req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&datasetsv1.ListDatasetItemsResponse{}), nil
	}
	input, _ := structpb.NewStruct(map[string]any{"question": "hello"})
	expected, _ := structpb.NewStruct(map[string]any{"answer": "world"})
	return connect.NewResponse(&datasetsv1.ListDatasetItemsResponse{Items: []*datasetsv1.DatasetItem{{Id: "item-1", DatasetId: req.Msg.GetDatasetId(), Input: input, ExpectedOutput: expected}}}), nil
}

func TestDatasetsListGetAndEmpty(t *testing.T) {
	handler := &datasetsHandler{dataset: &datasetsv1.Dataset{Id: "dataset-1", Name: "support-cases", ItemCount: 3}}
	server := newDatasetsServer(t, handler)
	out, err := executeDatasets(t, server.URL, "-o", "json", "list")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil || len(decoded["datasets"].([]any)) != 1 {
		t.Fatalf("list output = %s, err = %v", out, err)
	}
	out, err = executeDatasets(t, server.URL, "get", "support-cases")
	if err != nil || !strings.Contains(out, "support-cases") {
		t.Fatalf("get output = %s, err = %v", out, err)
	}
	out, err = executeDatasets(t, newDatasetsServer(t, &datasetsHandler{empty: true}).URL, "list")
	if err != nil || !strings.Contains(out, "No datasets found") {
		t.Fatalf("empty output = %s, err = %v", out, err)
	}
}

func TestPushCreatesDatasetAndAppendsJSONLRows(t *testing.T) {
	handler := &datasetsHandler{}
	inputPath := filepath.Join(t.TempDir(), "rows.jsonl")
	data := "{\"input\":{\"question\":\"hello\"},\"expected_output\":{\"answer\":\"world\"}}\n{\"input\":{\"question\":\"again\"}}\n"
	if err := os.WriteFile(inputPath, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := executeDatasets(t, newDatasetsServer(t, handler).URL, "-o", "json", "push", "new-suite", "-f", inputPath, "--create", "--description", "Regression suite")
	if err != nil {
		t.Fatal(err)
	}
	handler.mu.Lock()
	created, batch := handler.created, handler.batch
	handler.mu.Unlock()
	if created.GetName() != "new-suite" || created.GetDescription() != "Regression suite" {
		t.Fatalf("create request = %+v", created)
	}
	if batch.GetDatasetId() != "dataset-created" || len(batch.GetItems()) != 2 || batch.GetItems()[0].GetInput().AsMap()["question"] != "hello" {
		t.Fatalf("batch request = %+v", batch)
	}
	if !strings.Contains(out, "\"rows_appended\": 2") || !strings.Contains(out, "\"dataset_created\": true") {
		t.Fatalf("output = %s", out)
	}
}

func TestPushParsesCSVAsInputObjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rows.csv")
	if err := os.WriteFile(path, []byte("question,locale\nhello,en\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, err := readRows(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Input["question"] != "hello" || rows[0].Input["locale"] != "en" {
		t.Fatalf("rows = %#v", rows)
	}
}

func TestPushRequiresCreateForMissingDataset(t *testing.T) {
	handler := &datasetsHandler{}
	inputPath := filepath.Join(t.TempDir(), "rows.jsonl")
	if err := os.WriteFile(inputPath, []byte("{\"input\":{\"n\":1}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := executeDatasets(t, newDatasetsServer(t, handler).URL, "push", "missing", "-f", inputPath)
	if err == nil || !strings.Contains(err.Error(), "--create") {
		t.Fatalf("err=%v", err)
	}
	if handler.created != nil {
		t.Fatal("missing dataset was created without --create")
	}
}

func TestPushReportsPartialProgressAndResumeSkip(t *testing.T) {
	handler := &datasetsHandler{dataset: &datasetsv1.Dataset{Id: "dataset-1", Name: "support-cases"}, failBatch: 2}
	var input strings.Builder
	for index := 0; index < 150; index++ {
		fmt.Fprintf(&input, "{\"input\":{\"n\":%d}}\n", index)
	}
	inputPath := filepath.Join(t.TempDir(), "rows.jsonl")
	if err := os.WriteFile(inputPath, []byte(input.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := executeDatasets(t, newDatasetsServer(t, handler).URL, "push", "support-cases", "-f", inputPath)
	if err == nil || !strings.Contains(err.Error(), "sent 100 row(s)") || !strings.Contains(err.Error(), "--skip 100") || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("err=%v", err)
	}
}

func TestPullWritesJSONL(t *testing.T) {
	handler := &datasetsHandler{dataset: &datasetsv1.Dataset{Id: "dataset-1", Name: "support-cases"}}
	outputPath := filepath.Join(t.TempDir(), "rows.jsonl")
	_, err := executeDatasets(t, newDatasetsServer(t, handler).URL, "pull", "support-cases", "-f", outputPath)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	var row importRow
	if err := json.Unmarshal(bytes.TrimSpace(data), &row); err != nil {
		t.Fatalf("decode JSONL: %v\n%s", err, data)
	}
	if row.Input["question"] != "hello" || row.ExpectedOutput["answer"] != "world" {
		t.Fatalf("row = %#v", row)
	}
}

func TestPullKeepsOutputFlagForFormatAndUsesFileFlag(t *testing.T) {
	handler := &datasetsHandler{dataset: &datasetsv1.Dataset{Id: "dataset-1", Name: "support-cases"}}
	out, err := executeDatasets(t, newDatasetsServer(t, handler).URL, "pull", "support-cases", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"input"`) {
		t.Fatalf("stdout=%q", out)
	}
}

func newDatasetsServer(t *testing.T, handler datasetsconnect.DatasetServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := datasetsconnect.NewDatasetServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeDatasets(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "--tenant-id", "tenant-1", "datasets"}, args...))
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), err
}
