package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestShellWS_RejectsMalformedInitJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(handleShellWS))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	// Send invalid JSON as the init message.
	if err := c.Write(ctx, websocket.MessageText, []byte("not-json")); err != nil {
		t.Fatalf("write bad init: %v", err)
	}

	// Server should reply with a JSON error message, then close.
	typ, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read init error: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("expected TEXT error reply, got %v", typ)
	}
	var resp map[string]string
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("response is not JSON: %v (%q)", err, data)
	}
	if resp["error"] == "" {
		t.Fatalf("expected error field, got: %s", data)
	}
}

// Each test drives both ends. Once assertions finish, there is no peer
// reading a close frame, so release the sockets without a closing handshake.
func wsStreamPair(t *testing.T) (context.Context, *wsStream, *websocket.Conn) {
	t.Helper()
	serverCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		serverCh <- c
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	t.Cleanup(cancel)
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.CloseNow() })
	server := <-serverCh
	t.Cleanup(func() { server.CloseNow() })
	return ctx, newWSStream(ctx, server), client
}

func TestWSStream_ReadConcatenatesMessages(t *testing.T) {
	ctx, stream, clientConn := wsStreamPair(t)

	// Client sends three small messages. Server's wsStream should
	// see one continuous 9-byte stream after concatenation.
	for _, msg := range [][]byte{[]byte("abc"), []byte("def"), []byte("ghi")} {
		if err := clientConn.Write(ctx, websocket.MessageBinary, msg); err != nil {
			t.Fatalf("write %q: %v", msg, err)
		}
	}

	// Read 4 bytes at a time and confirm we get the full stream
	// across message boundaries.
	got, err := io.ReadAll(io.LimitReader(stream, 9))
	if err != nil {
		t.Fatalf("readall: %v", err)
	}
	if want := "abcdefghi"; string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWSStream_WriteEmitsOneMessagePerCall(t *testing.T) {
	ctx, stream, clientConn := wsStreamPair(t)

	// Each Write call from server side becomes one binary message
	// on the client side.
	payloads := []string{"hello", "world", "12345"}
	for _, p := range payloads {
		if _, err := stream.Write([]byte(p)); err != nil {
			t.Fatalf("write %q: %v", p, err)
		}
	}

	for _, want := range payloads {
		typ, got, err := clientConn.Read(ctx)
		if err != nil {
			t.Fatalf("client read: %v", err)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("expected binary, got %v", typ)
		}
		if string(got) != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
