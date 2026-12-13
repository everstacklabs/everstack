package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1/workflowsconnect"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestStudioTestWorkflowConnect(t *testing.T) {
	t.Cleanup(httpclient.SetPublicEndpointsForTest(false))
	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"value":"live"}`))
	}))
	t.Cleanup(remote.Close)
	s, mock := newRunnerTestServer(t)
	_, handler := s.RegisterConnectServer()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(contextkeys.WithTenantID(r.Context(), "tenant-a")))
	}))
	defer gateway.Close()
	client := workflowsconnect.NewWorkflowsServiceClient(gateway.Client(), gateway.URL)
	run := func(live, pin bool, stop string) ([]*pb.ExecuteWorkflowEvent, error) {
		t.Helper()
		req := &pb.TestWorkflowRequest{}
		if err := protojson.Unmarshal([]byte(`{
            "workflowId":"workflow-1","messages":[{"role":"user","content":"Ada"}],
            "metadata":{"tenant_id":"tenant-b"},"variables":{"locale":"fr"},
            "nodes":[
             {"id":"s","type":"start","config":{"variables":{"locale":"en"}}},
             {"id":"h","type":"httpRequest","config":{"url":"`+remote.URL+`"}},
             {"id":"s1","type":"state","config":{"operation":"set","key":"cursor","value":"{{$prev.body.value}}"}},
             {"id":"s2","type":"state","config":{"operation":"get","key":"cursor"}},
             {"id":"r","type":"response","config":{"template":"{{$var.locale}} {{$input}} {{$prev.value}}"}}
            ],
            "edges":[{"source":"s","target":"h"},{"source":"h","target":"s1"},{"source":"s1","target":"s2"},{"source":"s2","target":"r"}],
            "pinnedOutputs":{"h":{"body":{"value":"mock"},"status_code":200}}
        }`), req); err != nil {
			t.Fatal(err)
		}
		if !pin {
			req.PinnedOutputs = nil
		}
		req.AllowExternalCalls = live
		req.StopAfterNodeId = stop
		mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("workflow-1", "tenant-a").WillReturnRows(workflowRows(true))
		if (live || pin) && stop == "" {
			mock.ExpectQuery("SELECT value FROM workflow_state").WithArgs("tenant-a", "workflow-1", "cursor").WillReturnRows(sqlmock.NewRows([]string{"value"}))
		}
		stream, err := client.TestWorkflow(context.Background(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		var events []*pb.ExecuteWorkflowEvent
		for stream.Receive() {
			events = append(events, stream.Msg())
		}
		return events, stream.Err()
	}
	ev, err := run(false, true, "")
	if err != nil {
		t.Fatal(err)
	}
	done := ev[len(ev)-1].Data
	if done["response_content"] != "fr Ada mock" || done["state_writes_discarded"] != "1" || hits.Load() != 0 {
		t.Fatalf("mock run: %+v, hits=%d", done, hits.Load())
	}
	if !json.Valid([]byte(ev[3].Data["output_json"])) || ev[3].Data["pinned"] != "true" {
		t.Fatalf("inspect: %+v", ev[3])
	}
	if _, err = run(false, false, ""); err == nil || !strings.Contains(err.Error(), "pin a sample") || hits.Load() != 0 {
		t.Fatalf("unmocked request reached network: %v", err)
	}
	ev, err = run(true, false, "s")
	if err != nil || len(ev) != 3 || hits.Load() != 0 {
		t.Fatalf("run through Start: %v %+v", err, ev)
	}
	ev, err = run(true, false, "")
	if err != nil || hits.Load() != 1 || ev[len(ev)-1].Data["response_content"] != "fr Ada live" {
		t.Fatalf("live opt-in: %v %+v", err, ev)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStudioTestWorkflowRequiresOwnedWorkflow(t *testing.T) {
	s, mock := newRunnerTestServer(t)
	request := &pb.TestWorkflowRequest{WorkflowId: "workflow-1", Nodes: []*pb.WorkflowNode{{Id: "s", Type: "start"}}}
	err := s.testWorkflow(context.Background(), request, discardEvents{})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("missing tenant: %v", err)
	}
	mock.ExpectQuery("SELECT .* FROM workflows WHERE id").WithArgs("workflow-1", "tenant-b").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	err = s.testWorkflow(contextkeys.WithTenantID(context.Background(), "tenant-b"), request, discardEvents{})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("foreign workflow: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
