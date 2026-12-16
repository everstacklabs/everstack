package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgproto3"
)

type readyOutput chan []byte

func (w readyOutput) Write(b []byte) (int, error) {
	w <- bytes.Clone(b)
	return len(b), nil
}

func startProxy(t *testing.T, server *httptest.Server) (connection, func()) {
	t.Helper()
	output := make(readyOutput, 1)
	var stderr bytes.Buffer
	cmd := command(server.Client().Transport, output, &stderr, "proxy", "orders", "-o", "json")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	var local connection
	select {
	case err := <-done:
		cancel()
		t.Fatalf("proxy stopped before listening: %v", err)
	case raw := <-output:
		requirePrivate(t, string(raw))
		if json.Unmarshal(raw, &local) != nil || local.Host != loopback || local.Port <= 0 || local.Password == "" ||
			!strings.Contains(local.URL, "@127.0.0.1:"+strconv.Itoa(local.Port)+"/") {
			cancel()
			t.Fatal("invalid temporary loopback connection fields")
		}
	case <-ctx.Done():
		cancel()
		t.Fatal("timed out waiting for proxy")
	}
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("proxy stopped with %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("proxy did not stop after cancellation")
			return
		}
		requirePrivate(t, stderr.String())
		if strings.Contains(stderr.String(), local.Password) {
			t.Error("temporary password reached stderr")
		}
		ensureClosed(t, local)
	})
	t.Cleanup(stop)
	return local, stop
}

func dialLocal(t *testing.T, local connection) net.Conn {
	t.Helper()
	addr := net.JoinHostPort(local.Host, strconv.Itoa(local.Port))
	conn, err := net.DialTimeout("tcp4", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func expectClosed(t *testing.T, c net.Conn) {
	t.Helper()
	var b [1]byte
	_, err := c.Read(b[:])
	if err == nil {
		t.Fatal("connection still open")
	}
	if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("read timed out waiting for closed socket")
	}
}

func expectBytes(t *testing.T, r io.Reader, expected string) {
	t.Helper()
	got := make([]byte, len(expected))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != expected {
		t.Fatalf("unexpected bytes from local proxy: %v", err)
	}
}

func redisAuth(password string) string {
	return fmt.Sprintf("*3\r\n$4\r\nAUTH\r\n$3\r\napp\r\n$%d\r\n%s\r\n", len(password), password)
}

func TestProxyAuthenticatesEachLocalClientBeforeDialing(t *testing.T) {
	const ping = "*1\r\n$4\r\nPING\r\n"
	const protocol = "evs.database.v1.redis"
	var upgrades, probes atomic.Int32
	closed := make(chan struct{}, 2)
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case servicesPath:
			checkRequest(t, r, http.MethodGet, servicesPath)
			writeCatalog(w, "redis")
		case servicesPath + "/" + testID + "/probe":
			checkRequest(t, r, http.MethodPost, r.URL.Path)
			probes.Add(1)
			io.WriteString(w, `{"ok":true}`)
		case servicesPath + "/" + testID + "/connect":
			checkRequest(t, r, http.MethodGet, r.URL.Path)
			if r.Header.Get("Sec-WebSocket-Protocol") != protocol {
				t.Error("wrong database protocol")
			}
			upgrades.Add(1)
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol}})
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { ws.CloseNow(); closed <- struct{}{} }()
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			if err := ws.Write(ctx, websocket.MessageBinary, []byte("+OK\r\n")); err != nil {
				t.Error(err)
				return
			}
			// Only the pipelined native command should cross the bridge.
			stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
			defer stream.Close()
			got := make([]byte, len(ping))
			if _, err := io.ReadFull(stream, got); err != nil || string(got) != ping {
				t.Error("unexpected data after local authentication")
				return
			}
			for _, b := range []string{"+P", "ONG\r\n"} {
				if _, err := io.WriteString(stream, b); err != nil {
					t.Error(err)
					return
				}
			}
			if n, _ := stream.Read(make([]byte, 1)); n != 0 {
				t.Error("unexpected trailing data")
			}
		default:
			t.Error("unexpected request")
			http.Error(w, hidden, http.StatusBadRequest)
		}
	})
	local, stop := startProxy(t, server)
	bad := dialLocal(t, local)
	io.WriteString(bad, redisAuth("invalid")+ping)
	expectClosed(t, bad)
	if probes.Load() != 1 || upgrades.Load() != 0 {
		t.Fatal("local authentication failure opened a remote connection")
	}

	clients := []net.Conn{dialLocal(t, local), dialLocal(t, local)}
	for _, c := range clients {
		if _, err := io.WriteString(c, redisAuth(local.Password)+ping); err != nil {
			t.Fatal(err)
		}
		expectBytes(t, c, "+OK\r\n+PONG\r\n")
	}
	if upgrades.Load() != int32(len(clients)) {
		t.Fatal("expected one authenticated upgrade per local client")
	}
	pending := dialLocal(t, local)
	stop()
	expectClosed(t, pending)
	for _, c := range clients {
		expectClosed(t, c)
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatal("upstream WebSocket survived proxy shutdown")
		}
	}
}

func TestPostgresProtocolThroughProxy(t *testing.T) {
	const protocol = "evs.database.v1.postgres"
	var welcome []byte
	welcome, _ = (&pgproto3.AuthenticationOk{}).Encode(welcome)
	welcome, _ = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(welcome)
	query, _ := (&pgproto3.Query{String: "select 1"}).Encode(nil)
	result, _ := (&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")}).Encode(nil)
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == servicesPath {
			writeCatalog(w, "postgres")
			return
		}
		if r.URL.Path == servicesPath+"/"+testID+"/probe" {
			return
		}
		checkRequest(t, r, http.MethodGet, servicesPath+"/"+testID+"/connect")
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol}})
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if err := ws.Write(ctx, websocket.MessageBinary, welcome); err != nil {
			t.Error(err)
			return
		}
		stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
		data := make([]byte, len(query))
		if _, err := io.ReadFull(stream, data); err != nil || !bytes.Equal(data, query) {
			t.Error("expected native query after PostgreSQL authentication")
			return
		}
		if _, err := stream.Write(result); err != nil {
			t.Error(err)
		}
	})
	local, stop := startProxy(t, server)
	conn := dialLocal(t, local)
	startup, _ := (&pgproto3.StartupMessage{ProtocolVersion: pgproto3.ProtocolVersionNumber, Parameters: map[string]string{"user": "app", "database": "app"}}).Encode(nil)
	challenge, _ := (&pgproto3.AuthenticationCleartextPassword{}).Encode(nil)
	password, _ := (&pgproto3.PasswordMessage{Password: local.Password}).Encode(nil)
	if _, err := conn.Write(startup); err != nil {
		t.Fatal(err)
	}
	expectBytes(t, conn, string(challenge))
	if _, err := conn.Write(append(password, query...)); err != nil {
		t.Fatal(err)
	}
	expectBytes(t, conn, string(welcome)+string(result))
	expectClosed(t, conn)
	stop()
}

func TestBoundPendingClientsAndCancelStalledWelcome(t *testing.T) {
	accepted := make(chan struct{})
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == servicesPath {
			writeCatalog(w, "redis")
			return
		}
		if r.URL.Path == servicesPath+"/"+testID+"/probe" {
			return
		}
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"evs.database.v1.redis"}})
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		close(accepted)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		_, _, _ = ws.Read(ctx)
	})
	local, stop := startProxy(t, server)
	first := dialLocal(t, local)
	io.WriteString(first, redisAuth(local.Password))
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("missing WebSocket upgrade")
	}
	clients := []net.Conn{first}
	for len(clients) < maxClients {
		clients = append(clients, dialLocal(t, local))
	}
	expectClosed(t, dialLocal(t, local))
	stop()
	for _, c := range clients {
		expectClosed(t, c)
	}
}

func TestIdleLimitIsSharedBetweenDirections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, localPeer := net.Pipe()
		defer local.Close()
		defer localPeer.Close()
		remote, remotePeer := net.Pipe()
		defer remote.Close()
		defer remotePeer.Close()
		done := make(chan struct{})
		go func() { relay(t.Context(), local, remote, idleTimeout); close(done) }()
		for range 3 {
			time.Sleep(idleTimeout / 2)
			go func() { _, _ = io.WriteString(remotePeer, "data") }()
			expectBytes(t, localPeer, "data")
		}
		select {
		case <-done:
			t.Fatal("one-way stream was disconnected despite continued activity")
		case <-time.After(idleTimeout / 2):
		}
		select {
		case <-done:
		case <-time.After(idleTimeout):
			t.Fatal("idle session did not stop")
		}
	})
}

// Exercise libpq itself when installed. The only network endpoints in this
// test are the synthetic TLS gateway and the temporary loopback proxy.
func TestInstalledPsqlConnect(t *testing.T) {
	if _, err := exec.LookPath("psql"); err != nil {
		t.Skip("psql is not installed")
	}
	welcome, _ := (&pgproto3.AuthenticationOk{}).Encode(nil)
	welcome, _ = (&pgproto3.ParameterStatus{Name: "server_version", Value: "16.0"}).Encode(welcome)
	welcome, _ = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(welcome)
	server := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == servicesPath {
			writeCatalog(w, "postgres")
			return
		}
		if r.URL.Path == servicesPath+"/"+testID+"/probe" {
			return
		}
		checkRequest(t, r, http.MethodGet, servicesPath+"/"+testID+"/connect")
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"evs.database.v1.postgres"}})
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := ws.Write(ctx, websocket.MessageBinary, welcome); err != nil {
			t.Error(err)
			return
		}
		_, _, _ = ws.Read(ctx)
	})
	var out, stderr bytes.Buffer
	cmd := command(server.Client().Transport, &out, &stderr, "connect", "orders")
	cmd.SetIn(strings.NewReader("\\echo connected\n\\q\n"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := cmd.ExecuteContext(ctx); err != nil || ctx.Err() != nil || strings.TrimSpace(out.String()) != "connected" {
		t.Fatalf("psql did not authenticate and exit cleanly: %v", err)
	}
	requirePrivate(t, out.String()+stderr.String())
}
