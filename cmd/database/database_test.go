package database

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

func TestCommandArguments(t *testing.T) {
	testHome(t)
	for _, args := range [][]string{
		{"list", "orders"}, {"connect"}, {"connect", "a", "b"}, {"proxy"},
		{"connect", "orders", "--port", "5432"}, {"proxy", "orders", "--port=-1"},
		{"proxy", "orders", "--port", "65536"}, {"proxy", "orders", "--port", "bad"},
		{"proxy", "orders", "--host", "0.0.0.0"}, {"proxy", "orders", "--insecure"},
	} {
		if _, _, err := execute(forbiddenTransport{t}, args...); err == nil || errors.Is(err, errLogin) {
			t.Errorf("expected an argument error for %q, got %v", args, err)
		}
	}
}

func TestLocalConnectionDetails(t *testing.T) {
	testHome(t)
	for _, tt := range []struct{ kind, endpoint string }{
		{"postgres", "postgres://app@127.0.0.1:4545/app?sslmode=disable"},
		{"redis", "redis://app@127.0.0.1:4545/0"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			local := newConnection(tt.kind, 4545)
			if local.endpoint(url.User(local.User)) != tt.endpoint {
				t.Error("wrong password-free loopback URL")
			}
			if secret, err := hex.DecodeString(local.Password); err != nil || len(secret) != 32 ||
				newConnection(tt.kind, 4545).Password == local.Password {
				t.Fatal("expected independent 256-bit process passwords")
			}
			var out, stderr bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetErr(&stderr)
			if err := local.print(cmd); err != nil {
				t.Fatal(err)
			}
			expected := strings.Replace(tt.endpoint, "app@", "app:"+local.Password+"@", 1)
			if !strings.Contains(out.String(), expected) || strings.Count(out.String(), local.Password) != 2 ||
				strings.Contains(stderr.String(), local.Password) || !strings.Contains(stderr.String(), "Ctrl+C") {
				t.Fatal("temporary URL and fields must be on stdout, with only a safe hint on stderr")
			}
		})
	}
}

func TestNativeClientEnvironmentAndStdio(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX script")
	}
	for _, kind := range []string{"postgres", "redis"} {
		t.Run(kind, func(t *testing.T) {
			server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == servicesPath {
					writeCatalog(w, kind)
					return
				}
				checkRequest(t, r, http.MethodPost, servicesPath+"/"+testID+"/probe")
			})
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("PGHOSTADDR", "192.0.2.1")
			t.Setenv("PGSERVICE", "outside")
			t.Setenv("PGPASSWORD", hidden)
			t.Setenv("REDISCLI_AUTH", hidden)
			t.Setenv("DATABASE_URL", hidden)
			name := "psql"
			if kind == "redis" {
				name = "redis-cli"
			}
			if _, _, err := execute(server.Client().Transport, "connect", testID); err == nil ||
				!strings.Contains(err.Error(), "install "+name) || !strings.Contains(err.Error(), "evs database proxy orders") {
				t.Fatalf("expected missing client instructions, got %v", err)
			}
			const script = `#!/bin/sh
set -eu
[ -z "${PGHOSTADDR-}${PGSERVICE-}${DATABASE_URL-}" ] || exit 11
case "$0" in
  */psql)
    [ -z "${REDISCLI_AUTH-}" ] && [ "$PGGSSENCMODE" = disable ] || exit 12
    case "$*" in "-X -w postgres://app@127.0.0.1:"*"/app?sslmode=disable") ;; *) exit 13 ;; esac
    secret=$PGPASSWORD
    ;;
  */redis-cli)
    [ -z "${PGPASSWORD-}" ] || exit 14
    case "$*" in "-h 127.0.0.1 -p "*" --user app -n 0") ;; *) exit 15 ;; esac
    secret=$REDISCLI_AUTH
    ;;
esac
[ "${#secret}" -eq 64 ] || exit 16
case "$*" in *"$secret"*) exit 17 ;; esac
read -r line
echo "native stdout $line"
echo "native stderr" >&2
exit 7
`
			if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			cmd := command(server.Client().Transport, &out, &stderr, "connect", testID)
			cmd.SetIn(strings.NewReader("interactive\n"))
			var exit *cmdutil.ExitCodeError
			if err := cmd.Execute(); !errors.As(err, &exit) || exit.Code != 7 {
				t.Fatalf("unexpected native client status: %v", err)
			}
			if out.String() != "native stdout interactive\n" || stderr.String() != "native stderr\n" {
				t.Fatal("connect output must be the native client's stdio only")
			}
		})
	}
}

func TestProbeAndListenerFailuresDoNotPrintCredentials(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusConflict, http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusNoContent, http.StatusOK} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == servicesPath {
					writeCatalog(w, "postgres")
					return
				}
				checkRequest(t, r, http.MethodPost, servicesPath+"/"+testID+"/probe")
				http.Error(w, hidden, code)
			})
			out, stderr, err := execute(server.Client().Transport, "proxy", "orders", "--port", port)
			if err == nil || out != "" || stderr != "" {
				t.Fatal("failure should not publish any credentials")
			}
			requirePrivate(t, err.Error())
			if strings.Contains(err.Error(), "cannot listen") != (code == http.StatusOK) {
				t.Fatalf("probe must return 200 before binding the port: %v", err)
			}
		})
	}
}

type brokenWriter struct{ info connection }

func (w *brokenWriter) Write(p []byte) (int, error) {
	_ = json.Unmarshal(p, &w.info)
	return 0, fmt.Errorf("output refused: %s", p)
}

func TestFailedOutputClosesListener(t *testing.T) {
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == servicesPath {
			writeCatalog(w, "postgres")
			return
		}
		checkRequest(t, r, http.MethodPost, servicesPath+"/"+testID+"/probe")
	})
	out := &brokenWriter{}
	err := command(server.Client().Transport, out, io.Discard, "proxy", testID, "-o", "json").Execute()
	if err == nil || out.info.Port == 0 || strings.Contains(err.Error(), out.info.Password) {
		t.Fatal("expected a redacted write failure")
	}
	ensureClosed(t, out.info)
}

func ensureClosed(t *testing.T, local connection) {
	t.Helper()
	addr := net.JoinHostPort(local.Host, strconv.Itoa(local.Port))
	if c, err := net.DialTimeout("tcp4", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("listener survived command exit")
	}
}

func TestConnectCancellationReapsClientAndClosesProxy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX script")
	}
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == servicesPath {
			writeCatalog(w, "postgres")
			return
		}
		checkRequest(t, r, http.MethodPost, servicesPath+"/"+testID+"/probe")
	})
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const script = `#!/bin/sh
printf '%s' "$3"
exec /bin/sleep 15
`
	if err := os.WriteFile(filepath.Join(dir, "psql"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	output := make(readyOutput, 1)
	cmd := command(server.Client().Transport, output, io.Discard, "connect", "orders")
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	var endpoint *url.URL
	select {
	case raw := <-output:
		u, err := url.Parse(string(raw))
		if err != nil || u.Hostname() != loopback || u.Port() == "" {
			t.Fatal("expected the local native client endpoint")
		}
		if _, ok := u.User.Password(); ok {
			t.Fatal("password in process arguments")
		}
		endpoint = u
	case err := <-done:
		t.Fatalf("native client exited early: %v", err)
	case <-ctx.Done():
		t.Fatal("native client did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("native process continued after cancellation")
	}
	port, _ := strconv.Atoi(endpoint.Port())
	ensureClosed(t, connection{Host: loopback, Port: port})
}
