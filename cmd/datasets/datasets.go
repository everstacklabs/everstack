// Package datasets implements evaluation dataset commands for the Everstack CLI.
package datasets

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/datasetresolve"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	datasetsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const datasetPageSize = int32(100)

type datasetView struct {
	ID          string         `json:"id" yaml:"id"`
	Name        string         `json:"name" yaml:"name"`
	Description string         `json:"description,omitempty" yaml:"description,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	ItemCount   int32          `json:"item_count" yaml:"item_count"`
	CreatedAt   string         `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt   string         `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type importRow struct {
	Input               map[string]any `json:"input"`
	ExpectedOutput      map[string]any `json:"expected_output,omitempty"`
	Metadata            map[string]any `json:"metadata,omitempty"`
	SourceTraceID       string         `json:"source_trace_id,omitempty"`
	SourceObservationID string         `json:"source_observation_id,omitempty"`
}

// New creates the evs datasets command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "datasets",
		Short: "Manage evaluation datasets in Everstack",
		Long:  "Datasets hold reusable input rows, expected outputs, and metadata for evaluation runs.",
		Example: "  evs datasets list\n" +
			"  evs datasets push support-cases -f cases.jsonl\n" +
			"  evs datasets pull support-cases -f cases.jsonl",
	}
	cmd.AddCommand(newListCmd(), newGetCmd(), newPushCmd(), newPullCmd())
	silenceSubcommands(cmd)
	return cmd
}

func newListCmd() *cobra.Command {
	var limit int32
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List evaluation datasets",
		Long:  "List datasets available to the current Everstack tenant with their row counts.",
		Example: "  evs datasets list\n" +
			"  evs datasets list --limit 50\n" +
			"  evs datasets list -o json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return fmt.Errorf("--limit must be greater than zero")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			items := make([]datasetView, 0, limit)
			err = cmdutil.Paginate(datasetPageSize, func(pageLimit, offset int32) ([]*datasetsv1.Dataset, error) {
				remaining := limit - int32(len(items))
				if remaining <= 0 {
					return nil, nil
				}
				if pageLimit > remaining {
					pageLimit = remaining
				}
				resp, err := factory.Datasets().ListDatasets(cmd.Context(), connect.NewRequest(&datasetsv1.ListDatasetsRequest{TenantId: session.TenantID, Limit: &pageLimit, Offset: &offset}))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetDatasets(), nil
			}, func(dataset *datasetsv1.Dataset) bool {
				items = append(items, makeDatasetView(dataset))
				return int32(len(items)) < limit
			})
			if err != nil {
				return err
			}
			return printDatasets(cmd, items)
		},
	}
	cmd.Flags().Int32Var(&limit, "limit", 100, "maximum number of datasets")
	return cmd
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <name|id>",
		Short: "Show an evaluation dataset",
		Long:  "Get one dataset by exact name or ID and show its metadata and row count.",
		Example: "  evs datasets get support-cases\n" +
			"  evs datasets get dataset-123 -o json\n" +
			"  evs datasets get support-cases -o yaml",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			dataset, err := resolveDataset(cmd.Context(), factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			return printDataset(cmd, makeDatasetView(dataset))
		},
	}
}

func newPushCmd() *cobra.Command {
	var (
		file        string
		description string
		create      bool
		skip        int
	)
	cmd := &cobra.Command{
		Use:   "push <name>",
		Short: "Append rows to an evaluation dataset",
		Long:  "Push appends JSONL or CSV rows to an existing dataset. Pass --create to create a missing dataset; the available RPC does not replace existing rows.",
		Example: "  evs datasets push support-cases -f cases.jsonl\n" +
			"  evs datasets push support-cases -f cases.csv\n" +
			"  evs datasets push new-suite -f cases.jsonl --create --description \"Regression suite\"",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("-f is required")
			}
			rows, err := readRows(file)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return fmt.Errorf("input file contains no rows")
			}
			if skip < 0 || skip > len(rows) {
				return fmt.Errorf("--skip must be between 0 and %d", len(rows))
			}
			rows = rows[skip:]
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			dataset, err := datasetresolve.Resolve(cmd.Context(), factory, session.TenantID, args[0])
			if err != nil && !errors.Is(err, datasetresolve.ErrNotFound) {
				return err
			}
			created := false
			if errors.Is(err, datasetresolve.ErrNotFound) {
				if !create {
					return fmt.Errorf("dataset %q does not exist; pass --create to create it", args[0])
				}
				resp, err := factory.Datasets().CreateDataset(cmd.Context(), connect.NewRequest(&datasetsv1.CreateDatasetRequest{TenantId: session.TenantID, Name: args[0], Description: optional(description)}))
				if err != nil {
					return cmdutil.MapError(err)
				}
				dataset = resp.Msg.GetDataset()
				created = true
			}
			if dataset == nil || dataset.GetId() == "" {
				return fmt.Errorf("server returned an empty dataset")
			}
			uploaded := 0
			progress := cmdutil.StartProgress(cmd, "Uploading dataset")
			defer progress.Stop()
			for start := 0; start < len(rows); start += int(datasetPageSize) {
				end := start + int(datasetPageSize)
				if end > len(rows) {
					end = len(rows)
				}
				requests := make([]*datasetsv1.CreateDatasetItemRequest, 0, end-start)
				for _, row := range rows[start:end] {
					item, err := makeItemRequest(session.TenantID, dataset.GetId(), row)
					if err != nil {
						return err
					}
					requests = append(requests, item)
				}
				resp, err := factory.Datasets().CreateDatasetItemBatch(cmd.Context(), connect.NewRequest(&datasetsv1.CreateDatasetItemBatchRequest{TenantId: session.TenantID, DatasetId: dataset.GetId(), Items: requests}))
				if err != nil {
					return fmt.Errorf("sent %d row(s) before the failure; re-running would duplicate them, resume with --skip %d: %w", uploaded, skip+uploaded, cmdutil.MapError(err))
				}
				uploaded += len(resp.Msg.GetItems())
				progress.Update(fmt.Sprintf("Uploaded %d of %d rows", uploaded, len(rows)))
			}
			progress.Stop()
			result := map[string]any{"dataset_id": dataset.GetId(), "name": dataset.GetName(), "rows_appended": uploaded, "dataset_created": created}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			if created {
				fmt.Fprintf(cmd.OutOrStdout(), "Created dataset %s (%s).\n", dataset.GetName(), dataset.GetId())
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Appended %d row(s) to dataset %s.\n", uploaded, dataset.GetName())
			cmdutil.Next(cmd, "datasets", "get", dataset.GetId())
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSONL or CSV input file")
	cmd.Flags().StringVar(&description, "description", "", "description used when creating a new dataset")
	cmd.Flags().BoolVar(&create, "create", false, "create the dataset when it does not exist")
	cmd.Flags().IntVar(&skip, "skip", 0, "skip this many input rows before appending")
	return cmd
}

func newPullCmd() *cobra.Command {
	var outputFile string
	cmd := &cobra.Command{
		Use:   "pull <name|id>",
		Short: "Export dataset rows as JSONL",
		Long:  "Pull writes every active dataset row as one JSON object per line to stdout or a file.",
		Example: "  evs datasets pull support-cases\n" +
			"  evs datasets pull support-cases -f cases.jsonl\n" +
			"  evs datasets pull dataset-123 --file /tmp/cases.jsonl",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			dataset, err := resolveDataset(cmd.Context(), factory, session.TenantID, args[0])
			if err != nil {
				return err
			}
			writer := cmd.OutOrStdout()
			var fileHandle *os.File
			if outputFile != "" {
				fileHandle, err = os.OpenFile(filepath.Clean(outputFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
				if err != nil {
					return fmt.Errorf("open output file: %w", err)
				}
				defer fileHandle.Close()
				writer = fileHandle
			}
			encoder := json.NewEncoder(writer)
			count := 0
			var encodeErr error
			err = cmdutil.Paginate(datasetPageSize, func(limit, offset int32) ([]*datasetsv1.DatasetItem, error) {
				resp, err := factory.Datasets().ListDatasetItems(cmd.Context(), connect.NewRequest(&datasetsv1.ListDatasetItemsRequest{TenantId: session.TenantID, DatasetId: dataset.GetId(), Limit: &limit, Offset: &offset}))
				if err != nil {
					return nil, err
				}
				return resp.Msg.GetItems(), nil
			}, func(item *datasetsv1.DatasetItem) bool {
				row := importRow{Input: structMap(item.GetInput()), ExpectedOutput: structMap(item.GetExpectedOutput()), Metadata: structMap(item.GetMetadata()), SourceTraceID: item.GetSourceTraceId(), SourceObservationID: item.GetSourceObservationId()}
				if err := encoder.Encode(row); err != nil {
					encodeErr = err
					return false
				}
				count++
				return true
			})
			if err != nil {
				return err
			}
			if encodeErr != nil {
				return fmt.Errorf("write JSONL: %w", encodeErr)
			}
			if fileHandle != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "Wrote %d row(s) to %s.\n", count, outputFile)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&outputFile, "file", "f", "", "write JSONL to this file instead of stdout")
	return cmd
}

func newFactory(cmd *cobra.Command) (*client.Factory, cliruntime.Session, error) {
	return cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
}

func resolveDataset(ctx context.Context, factory *client.Factory, tenantID, identifier string) (*datasetsv1.Dataset, error) {
	dataset, err := datasetresolve.Resolve(ctx, factory, tenantID, identifier)
	if err != nil {
		return nil, err
	}
	resp, err := factory.Datasets().GetDataset(ctx, connect.NewRequest(&datasetsv1.GetDatasetRequest{TenantId: tenantID, Id: dataset.GetId()}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	return resp.Msg.GetDataset(), nil
}

func readRows(path string) ([]importRow, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("open input file: %w", err)
	}
	defer file.Close()
	if strings.EqualFold(filepath.Ext(path), ".csv") {
		return readCSVRows(file)
	}
	return readJSONLRows(file)
}

func readJSONLRows(reader io.Reader) ([]importRow, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	rows := make([]importRow, 0)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row importRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("parse JSONL row %d: %w", len(rows)+1, err)
		}
		if row.Input == nil {
			return nil, fmt.Errorf("JSONL row %d requires an input object", len(rows)+1)
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read JSONL: %w", err)
	}
	return rows, nil
}

func readCSVRows(reader io.Reader) ([]importRow, error) {
	csvReader := csv.NewReader(reader)
	records, err := csvReader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read CSV: %w", err)
	}
	if len(records) < 2 {
		return nil, nil
	}
	headers := records[0]
	rows := make([]importRow, 0, len(records)-1)
	for index, record := range records[1:] {
		if len(record) != len(headers) {
			return nil, fmt.Errorf("CSV row %d has %d columns, expected %d", index+2, len(record), len(headers))
		}
		input := make(map[string]any, len(headers))
		for column, header := range headers {
			input[header] = record[column]
		}
		rows = append(rows, importRow{Input: input})
	}
	return rows, nil
}

func makeItemRequest(tenantID, datasetID string, row importRow) (*datasetsv1.CreateDatasetItemRequest, error) {
	input, err := structpb.NewStruct(row.Input)
	if err != nil {
		return nil, fmt.Errorf("invalid input row: %w", err)
	}
	expected, err := optionalStruct(row.ExpectedOutput)
	if err != nil {
		return nil, fmt.Errorf("invalid expected_output: %w", err)
	}
	metadata, err := optionalStruct(row.Metadata)
	if err != nil {
		return nil, fmt.Errorf("invalid metadata: %w", err)
	}
	return &datasetsv1.CreateDatasetItemRequest{
		TenantId: tenantID, DatasetId: datasetID, Input: input, ExpectedOutput: expected, Metadata: metadata,
		SourceTraceId: optional(row.SourceTraceID), SourceObservationId: optional(row.SourceObservationID),
	}, nil
}

func optionalStruct(value map[string]any) (*structpb.Struct, error) {
	if len(value) == 0 {
		return nil, nil
	}
	return structpb.NewStruct(value)
}

func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

func makeDatasetView(dataset *datasetsv1.Dataset) datasetView {
	if dataset == nil {
		return datasetView{}
	}
	return datasetView{
		ID: dataset.GetId(), Name: dataset.GetName(), Description: dataset.GetDescription(), Metadata: structMap(dataset.GetMetadata()),
		ItemCount: dataset.GetItemCount(), CreatedAt: timestamp(dataset.GetCreatedAt()), UpdatedAt: timestamp(dataset.GetUpdatedAt()),
	}
}

func printDatasets(cmd *cobra.Command, items []datasetView) error {
	if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"datasets": items}); handled || err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No datasets found. Create and fill one with evs datasets push <name> -f rows.jsonl.")
		return nil
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.ID, item.Name, fmt.Sprint(item.ItemCount), item.UpdatedAt, item.Description})
	}
	printer.Table([]string{"ID", "NAME", "ROWS", "UPDATED", "DESCRIPTION"}, rows)
	return nil
}

func printDataset(cmd *cobra.Command, item datasetView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	return printDatasets(cmd, []datasetView{item})
}

func structMap(value *structpb.Struct) map[string]any {
	if value == nil {
		return nil
	}
	return value.AsMap()
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format(time.RFC3339)
}

func silenceSubcommands(parent *cobra.Command) {
	for _, sub := range parent.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
		silenceSubcommands(sub)
	}
}
