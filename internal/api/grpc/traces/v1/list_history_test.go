package v1_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/ClickHouse/clickhouse-go/v2"
	logsapi "github.com/everstacklabs/everstack/internal/api/grpc/logs/v1"
	tracesapi "github.com/everstacklabs/everstack/internal/api/grpc/traces/v1"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/logs"
	"github.com/everstacklabs/everstack/internal/query/handlers/traces"
	logspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/logs/v1/logsconnect"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func historyServer(t *testing.T, bus query.QueryBus) *httptest.Server {
	ctx := cqrs.WithSystem(context.Background(), &cqrs.System{QueryBus: bus})
	mux := http.NewServeMux()
	mux.Handle(logsapi.CreateServerWithContext(ctx).RegisterConnectServer())
	mux.Handle(tracesapi.CreateServerWithContext(ctx).RegisterConnectServer())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(database.WithTenantSchema(r.Context(), "test")))
	}))
	t.Cleanup(server.Close)
	return server
}

// Run against a native ClickHouse test endpoint. Each connection gets its own
// temporary table. No persistent tables or existing telemetry are needed.
func TestHistoryClickHouse(t *testing.T) {
	addr := os.Getenv("TEST_CLICKHOUSE_ADDR")
	if addr == "" {
		t.Skip("set TEST_CLICKHOUSE_ADDR for ClickHouse integration tests")
	}
	options := &clickhouse.Options{Addr: []string{addr}, Auth: clickhouse.Auth{Username: os.Getenv("CLICKHOUSE_USER"), Password: os.Getenv("CLICKHOUSE_PASSWORD")}, MaxOpenConns: 1, MaxIdleConns: 1}
	ctx := t.Context()
	conn, err := clickhouse.Open(options)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db := sqlx.NewDb(clickhouse.OpenDB(&clickhouse.Options{Addr: options.Addr, Auth: options.Auth}), "clickhouse")
	db.SetMaxOpenConns(1)
	defer db.Close()
	err = conn.Exec(ctx, `CREATE TEMPORARY TABLE otel_traces AS SELECT
 fromUnixTimestamp64Nano(1767225600000000000 + ms*1000000) AS Timestamp,
 id AS TraceId, parent AS ParentSpanId, toString(ms) AS SpanId, 'service' AS ServiceName,
 'test' AS ScopeName, 'request' AS SpanName, toInt64(if(id='b',200000000,100)) AS Duration, status AS StatusCode,
 map('tenant.id',tenant,'llm.model',model,'llm.provider',provider,'trace.tags',tags,
 'trace.metadata',if(id='a','{"region":"west","attempt":2}',''),'trace.output',outText,'llm.tokens.total',tokens,'gen_ai.input.messages',if(id='b','answer',''),
 'agent.tool_call.success',if(id='b','false',''),'fallback.attempt',if(id='c','1','')) AS SpanAttributes,
 map('deployment.environment','prod') AS ResourceAttributes
 FROM values('ms Int64,id String,parent String,status String,tenant String,model String,provider String,tags String,outText String,tokens String',
 (900,'foreign','','Error','other','m','p','["vip"]','','42'),
 (800,'noise','','Ok','test','','','','',''),
 (700,'a','','STATUS_CODE_ERROR','test','','','["vip"]','',''),
 (710,'a','700','Ok','test','m','p','','answer','42'),
 (600,'b','','Error','test','m','p','["vip-plus"]','',''),
 (500,'c','','Ok','test','m','p','','',''),
 (510,'c','500','Error','test','','','','',''))`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `CREATE TEMPORARY TABLE otel_logs AS SELECT
 fromUnixTimestamp64Nano(1767225600000000000 + ms*1000000) AS Timestamp,
 't' AS TraceId, 's' AS SpanId, 'INFO' AS SeverityText,
 map('tenant_id',tenant,'correlation_id',id,'event',event,'payload',payload,'log_category','operational') AS LogAttributes
 FROM values('ms Int64,id String,tenant String,event String,payload String',
 (900,'foreign','other','gateway.request.completed','Needle'),
 (800,'other','test','gateway.request.completed',''),
 (700,'match','test','gateway.request.completed',''),
 (600,'match','test','gateway.request.received','Needle'))`)
	if err != nil {
		t.Fatal(err)
	}
	bus := query.NewQueryBus()
	bus.RegisterHandler(traces.NewListTracesHandler(conn))
	bus.RegisterHandler(logs.NewLogsQueryHandler(db, nil))
	t.Run("live trace completed after the lookback began", func(t *testing.T) {
		start := time.Unix(1767225600, 0).UTC()
		q := traces.NewListTracesQuery("test", start, start.Add(time.Second), "", "", "", "", "", "")
		q.ActiveSince = start.Add(750 * time.Millisecond)
		q.ExcludeOperational = true
		result, err := bus.Execute(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		rows := result.(*query.Response).Data.([]query.TraceReadModel)
		if len(rows) != 1 || rows[0].TraceID != "b" {
			t.Fatalf("expected completed trace b, got %d rows", len(rows))
		}
	})
	t.Run("live log matches an earlier event", func(t *testing.T) {
		start := time.Unix(1767225600, 0).UTC()
		q := logs.NewListLogsQuery(start, start.Add(time.Second), "", "")
		q.ActiveSince = start.Add(650 * time.Millisecond)
		q.Search = "needle"
		rows, err := logs.ExecuteListLogs(database.WithTenantSchema(ctx, "test"), bus, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].CorrelationID != "match" || rows[0].Status != "success" {
			t.Fatal("missing live update for matching request")
		}
	})
	server := historyServer(t, bus)
	tc := tracesconnect.NewTracesServiceClient(server.Client(), server.URL)
	lc := logsconnect.NewLogsServiceClient(server.Client(), server.URL)
	start := time.Unix(1767225600, 0).UTC()
	for _, test := range []struct {
		name    string
		request *tracespb.ListTracesRequest
		want    []string
	}{
		{"visible page", &tracespb.ListTracesRequest{Limit: 2}, []string{"a", "b"}},
		{"next page", &tracespb.ListTracesRequest{Limit: 2, Offset: 2}, []string{"c"}},
		{"operational opt in", &tracespb.ListTracesRequest{Limit: 1, IncludeOperational: proto.Bool(true)}, []string{"noise"}},
		{"fractional boundary", &tracespb.ListTracesRequest{To: timestamppb.New(start.Add(700 * time.Millisecond)), IncludeOperational: proto.Bool(true)}, []string{"a", "b", "c"}},
		{"including child errors", &tracespb.ListTracesRequest{StatusCode: "ERROR"}, []string{"a", "b", "c"}},
		{"only successful traces", &tracespb.ListTracesRequest{StatusCode: "OK", IncludeOperational: proto.Bool(true)}, []string{"noise"}},
		{"cross span", &tracespb.ListTracesRequest{Model: "m", Provider: "p", Tags: []string{"vip"}}, []string{"a"}},
		{"metadata", &tracespb.ListTracesRequest{Metadata: []string{"region=west", "attempt=2"}}, []string{"a"}},
		{"any text", &tracespb.ListTracesRequest{Query: proto.String("ANSWER")}, []string{"a", "b"}},
		{"output", &tracespb.ListTracesRequest{Filters: []*tracespb.TraceFilterClause{{Field: "output", Op: "contains", Value: "ans"}}}, []string{"a"}},
		{"no output", &tracespb.ListTracesRequest{Filters: []*tracespb.TraceFilterClause{{Field: "output", Op: "!exists"}}}, []string{"b", "c"}},
		{"tool error", &tracespb.ListTracesRequest{Filters: []*tracespb.TraceFilterClause{{Field: "tool.error", Op: "exists"}}}, []string{"b"}},
		{"retry", &tracespb.ListTracesRequest{Filters: []*tracespb.TraceFilterClause{{Field: "fallback.attempt", Op: "exists"}}}, []string{"c"}},
		{"numeric tokens", &tracespb.ListTracesRequest{Filters: []*tracespb.TraceFilterClause{{Field: "tokens.total", Op: ">", Value: "40"}}}, []string{"a"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := test.request
			req.From = timestamppb.New(start)
			if req.To == nil {
				req.To = timestamppb.New(start.Add(time.Second))
			}
			stream, err := tc.ListTraces(ctx, connect.NewRequest(req))
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			var got []string
			for stream.Receive() {
				row := stream.Msg()
				got = append(got, row.TraceId)
				if row.TraceId == "a" && test.name != "fractional boundary" && (row.SpanCount != 2 || row.Status != "error") {
					t.Errorf("a: spans=%d status=%s", row.SpanCount, row.Status)
				}
			}
			if err := stream.Err(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %v want %v", got, test.want)
			}
		})
	}
	for _, test := range []struct {
		name, search string
		end          time.Duration
	}{
		{"log search", "needle", time.Second}, {"log boundary", "", 700 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := &logspb.ListLogsRequest{From: start.Format(time.RFC3339Nano), To: start.Add(test.end).Format(time.RFC3339Nano), Query: test.search, PageSize: 1}
			stream, err := lc.ListLogs(ctx, connect.NewRequest(req))
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			var got []string
			for stream.Receive() {
				for _, row := range stream.Msg().Logs {
					got = append(got, row.CorrelationId+" "+row.Status)
				}
			}
			if err := stream.Err(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, []string{"match success"}) {
				t.Errorf("got %v, want match success", got)
			}
		})
	}
}

type historyBus struct {
	query.QueryBus
	execute func(query.Query) (any, error)
}

func (b historyBus) Execute(_ context.Context, q query.Query) (any, error) { return b.execute(q) }

func TestHistoryFailuresReachClients(t *testing.T) {
	server := historyServer(t, historyBus{execute: func(query.Query) (any, error) { return nil, fmt.Errorf("unavailable") }})
	tc := tracesconnect.NewTracesServiceClient(server.Client(), server.URL)
	lc := logsconnect.NewLogsServiceClient(server.Client(), server.URL)
	ts, err := tc.ListTraces(t.Context(), connect.NewRequest(&tracespb.ListTracesRequest{To: timestamppb.Now()}))
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	if ts.Receive() || connect.CodeOf(ts.Err()) != connect.CodeInternal {
		t.Errorf("trace error = %v", ts.Err())
	}
	ls, err := lc.ListLogs(t.Context(), connect.NewRequest(&logspb.ListLogsRequest{To: time.Now().Format(time.RFC3339Nano)}))
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	if ls.Receive() || connect.CodeOf(ls.Err()) != connect.CodeInternal {
		t.Errorf("log error = %v", ls.Err())
	}
}

func TestLiveHistoryBurst(t *testing.T) {
	// The first page of a burst must not hide older entries in the same poll.
	const size = 1001
	for _, kind := range []string{"logs", "traces"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			first := true
			server := historyServer(t, historyBus{execute: func(q query.Query) (any, error) {
				n := size
				if first {
					n = 0
					first = false
				}
				switch req := q.(type) {
				case *logs.ListLogsQuery:
					if req.Search != "term" {
						return nil, fmt.Errorf("lost search")
					}
					var rows []query.RequestLogReadModel
					for i := req.Offset; i < min(req.Offset+req.Limit, n); i++ {
						rows = append(rows, query.RequestLogReadModel{CorrelationID: fmt.Sprint(i), Status: "success"})
					}
					return &query.Response{Data: rows}, nil
				case *traces.ListTracesQuery:
					if req.FilterUserID != "user" || req.FullTextQuery != "term" || req.Environment != "prod" || !req.ExcludeOperational {
						return nil, fmt.Errorf("lost filters")
					}
					var rows []query.TraceReadModel
					for i := req.Offset; i < min(req.Offset+req.Limit, n); i++ {
						rows = append(rows, query.TraceReadModel{TraceID: fmt.Sprint(i), ServedModel: "m"})
					}
					return &query.Response{Data: rows}, nil
				}
				return nil, fmt.Errorf("unexpected query")
			}})
			ids := map[string]bool{}
			if kind == "logs" {
				client := logsconnect.NewLogsServiceClient(server.Client(), server.URL)
				stream, err := client.ListLogs(ctx, connect.NewRequest(&logspb.ListLogsRequest{Query: "term"}))
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				for len(ids) < size && stream.Receive() {
					for _, log := range stream.Msg().Logs {
						ids[log.CorrelationId] = true
					}
				}
			} else {
				client := tracesconnect.NewTracesServiceClient(server.Client(), server.URL)
				stream, err := client.ListTraces(ctx, connect.NewRequest(&tracespb.ListTracesRequest{Query: proto.String("term"), UserId: proto.String("user"), Environment: proto.String("prod")}))
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				for len(ids) < size && stream.Receive() {
					ids[stream.Msg().TraceId] = true
				}
			}
			if len(ids) != size {
				t.Fatalf("got %d of %d", len(ids), size)
			}
		})
	}
}
