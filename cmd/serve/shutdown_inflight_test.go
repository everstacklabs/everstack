package serve

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request that outlives the HTTP drain budget (a long function call, a
// streaming completion) must be stopped, so it ends and is recorded before the
// function environment under it is removed.
func TestShutdownStopsRequestsThatOutliveTheBudget(t *testing.T) {
	oldDrain, oldProxy, oldAgents, oldFns, oldOTEL, oldColl, oldEvents, oldAct := globalShutdownDrainTimeout, globalSandboxProxyShutdown, globalAgentsShutdown, globalFunctionsShutdown, globalOTELShutdown, globalCollectorShutdown, globalEventsShutdown, globalActivityRecorder
	t.Cleanup(func() {
		globalShutdownDrainTimeout, globalSandboxProxyShutdown, globalAgentsShutdown, globalFunctionsShutdown, globalOTELShutdown, globalCollectorShutdown, globalEventsShutdown, globalActivityRecorder = oldDrain, oldProxy, oldAgents, oldFns, oldOTEL, oldColl, oldEvents, oldAct
	})
	globalShutdownDrainTimeout = 200 * time.Millisecond
	globalSandboxProxyShutdown, globalAgentsShutdown, globalOTELShutdown, globalCollectorShutdown, globalEventsShutdown, globalActivityRecorder = nil, nil, nil, nil, nil, nil

	started := make(chan struct{})
	stopped := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(30 * time.Second):
		}
	})}
	stoppedBeforeCleanup := false
	globalFunctionsShutdown = func(context.Context) error {
		select {
		case <-stopped:
			stoppedBeforeCleanup = true
		case <-time.After(2 * time.Second):
		}
		return nil
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}

	start := time.Now()
	_ = shutdownServer(context.Background(), server) // a spent drain budget is reported; the property under test is below
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("shutdown took %v; the drain budget was 200ms", elapsed)
	}
	if !stoppedBeforeCleanup {
		t.Fatal("the in-flight request was still running when function environments were removed")
	}
}
