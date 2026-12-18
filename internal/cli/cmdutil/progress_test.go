package cmdutil

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/creack/pty"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
)

func TestProgressLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w bytes.Buffer
		quick := startProgress(&w, "Fast", false)
		quick.Stop()
		if w.Len() != 0 {
			t.Fatal("fast request flashed a frame")
		}
		p := startProgress(&w, "Preparing", true)
		defer p.Stop()
		if nested := startProgress(&w, "Nested", false); nested != nil {
			nested.Stop()
			t.Fatal("nested spinner acquired the same terminal")
		}
		time.Sleep(300 * time.Millisecond)
		p.Update("Uploading")
		time.Sleep(time.Second)
		p.Stop()
		p.Stop()
		out := w.String()
		if !strings.Contains(out, "Preparing") || !strings.Contains(out, "Uploading  1s") || !strings.Contains(out, "\033[36m") || !strings.HasSuffix(out, "\r\033[2K") {
			t.Fatalf("unexpected animation: %q", out)
		}
	})
}

func TestRequestProgressAndNext(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TERM", "xterm")
	t.Setenv("CI", "")
	t.Setenv("EVS_OUTPUT", "")
	t.Setenv("EVS_NO_PROGRESS", "")
	t.Setenv("NO_COLOR", "1")
	cmd := &cobra.Command{Use: "evs"}
	AddGlobalFlags(cmd)
	cmd.SetOut(slave)
	cmd.SetErr(slave)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(350 * time.Millisecond)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	factory, _, err := NewFactory(cmd, cliruntime.Overrides{APIURL: server.URL, APIKey: "test-secret"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = factory.Providers().ListConfiguredProviders(context.Background(), connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{}))
	if err == nil {
		t.Fatal("expected request failure")
	}
	Next(cmd, "models", "list")
	Next(cmd, "functions", "get", "$(unsafe)")
	Next(cmd, "functions", "get", "--unsafe")
	if _, err := slave.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	out, err := bufio.NewReader(master).ReadString(0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Loading configured providers") || !strings.Contains(out, "\r\033[2KNext: evs models list") || strings.Contains(out, "unsafe") || strings.Contains(out, "test-secret") || strings.Contains(out, "\033[36m") {
		t.Fatalf("unexpected feedback: %q", out)
	}
	for _, env := range []struct{ k, v string }{{"EVS_NO_PROGRESS", "1"}, {"EVS_OUTPUT", "json"}, {"CI", "1"}, {"TERM", "dumb"}} {
		t.Run(env.k, func(t *testing.T) {
			t.Setenv(env.k, env.v)
			if requestProgress(cmd) != nil || StartProgress(cmd, "busy") != nil {
				t.Fatal("expected no spinner")
			}
		})
	}
}
