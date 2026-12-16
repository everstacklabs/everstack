package dbinspect

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"
)

const fakePassword = "synthetic-secret"

type testConn struct {
	net.Conn
	in       *bytes.Reader
	out      bytes.Buffer
	closes   int
	deadline time.Time
}

func testSocket(input string) *testConn           { return &testConn{in: bytes.NewReader([]byte(input))} }
func (c *testConn) Close() error                  { c.closes++; return nil }
func (c *testConn) Read(p []byte) (int, error)    { return c.in.Read(p) }
func (c *testConn) Write(p []byte) (int, error)   { return c.out.Write(p) }
func (c *testConn) SetDeadline(d time.Time) error { c.deadline = d; return nil }

func TestInvalidRequestsCloseWithoutIO(t *testing.T) {
	for _, tc := range []struct {
		kind string
		req  Request
	}{
		{"", Request{Action: "probe"}},
		{"mysql", Request{Action: "probe"}},
		{Postgres, Request{}},
		{Postgres, Request{Action: "SELECT 1"}},
		{Postgres, Request{Action: "keys"}},
		{Postgres, Request{Action: "tables", Schema: "public"}},
		{Postgres, Request{Action: "rows"}},
		{Postgres, Request{Action: "rows", Table: "foo", Cursor: "1"}},
		{Postgres, Request{Action: "rows", Table: "other\x00x"}},
		{Postgres, Request{Action: "rows", Table: "users", Schema: "pg_catalog"}},
		{Postgres, Request{Action: "rows", Table: "users", Schema: "information_schema"}},
		{Postgres, Request{Action: "rows", Table: "users", Schema: "pg_temp"}},
		{Postgres, Request{Action: "rows", Table: strings.Repeat("é", 32)}},
		{Postgres, Request{Action: "rows", Table: "\xff"}},
		{Redis, Request{Action: "probe", Table: "x"}},
		{Redis, Request{Action: "tables"}},
		{Redis, Request{Action: "keys", Key: "YQ"}},
		{Redis, Request{Action: "keys", Cursor: "0\r\nINFO"}},
		{Redis, Request{Action: "keys", Cursor: "18446744073709551616"}},
		{Redis, Request{Action: "keys", Cursor: "00"}},
		{Redis, Request{Action: "keys", Cursor: "-1"}},
		{Redis, Request{Action: "value"}},
		{Redis, Request{Action: "value", Key: "YQ=="}},
		{Redis, Request{Action: "value", Key: "YQ\n"}},
		{Redis, Request{Action: "value", Key: "YQ", Cursor: "1"}},
		{Redis, Request{Action: "value", Key: base64.RawURLEncoding.EncodeToString(make([]byte, maxKeyBytes+1))}},
	} {
		c := testSocket("")
		out, err := Inspect(t.Context(), tc.kind, c, fakePassword, tc.req)
		require.ErrorIs(t, err, ErrInvalid, "%+v", tc)
		require.Equal(t, Result{}, out)
		require.Zero(t, c.out.Len())
		require.Equal(t, 1, c.closes)
	}
}

func TestAuthenticationFailsClosed(t *testing.T) {
	for _, msg := range []pgproto3.BackendMessage{
		&pgproto3.AuthenticationOk{},
		&pgproto3.AuthenticationCleartextPassword{},
		&pgproto3.AuthenticationMD5Password{},
		&pgproto3.AuthenticationSASL{AuthMechanisms: []string{"unsupported"}},
		&pgproto3.ErrorResponse{Message: "server details " + fakePassword, Code: "42P01"},
	} {
		input, err := msg.Encode(nil)
		require.NoError(t, err)
		c := testSocket(string(input))
		out, err := Inspect(t.Context(), Postgres, c, fakePassword, Request{Action: "probe"})
		require.Equal(t, ErrUnavailable, err)
		require.Equal(t, Result{}, out)
		require.Equal(t, 1, c.closes)
		require.NotContains(t, c.out.String(), fakePassword)
		startup, err := pgproto3.NewBackend(&c.out, io.Discard).ReceiveStartupMessage()
		require.NoError(t, err)
		require.Equal(t, map[string]string{"user": "app", "database": "app", "client_encoding": "UTF8"}, startup.(*pgproto3.StartupMessage).Parameters)
	}
	for _, password := range []string{"", strings.Repeat("x", 1025)} {
		c := testSocket("")
		_, err := Inspect(t.Context(), Redis, c, password, Request{Action: "probe"})
		require.Equal(t, ErrUnavailable, err)
		require.Zero(t, c.out.Len())
		require.Equal(t, 1, c.closes)
	}
	_, err := Inspect(t.Context(), Redis, nil, fakePassword, Request{Action: "probe"})
	require.Equal(t, ErrUnavailable, err)
}

func TestCancellationAndDeadline(t *testing.T) {
	t.Run("blocked handshake", func(t *testing.T) {
		client, peer := net.Pipe()
		defer peer.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		_, err := Inspect(ctx, Postgres, client, fakePassword, Request{Action: "probe"})
		require.Equal(t, ErrUnavailable, err)
		_, err = peer.Read(make([]byte, 1))
		require.ErrorIs(t, err, io.EOF)
	})
	t.Run("after authentication", func(t *testing.T) {
		client, peer := net.Pipe()
		defer peer.Close()
		require.NoError(t, peer.SetDeadline(time.Now().Add(2*time.Second)))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := Inspect(ctx, Redis, client, fakePassword, Request{Action: "probe"})
			done <- err
		}()
		_, err := io.ReadFull(peer, make([]byte, len(authFrame)))
		require.NoError(t, err)
		_, err = io.WriteString(peer, "+OK\r\n")
		require.NoError(t, err)
		_, err = io.ReadFull(peer, make([]byte, len(pingFrame)))
		require.NoError(t, err)
		cancel()
		select {
		case err := <-done:
			require.Equal(t, ErrUnavailable, err)
		case <-time.After(time.Second):
			t.Fatal("blocked read outlived cancellation")
		}
		_, err = peer.Read(make([]byte, 1))
		require.ErrorIs(t, err, io.EOF)
	})
}

func TestPreviewAndJSON(t *testing.T) {
	raw := strings.Repeat("a", maxCellBytes-1)
	for _, suffix := range []string{"é", "中", "😃"} {
		got, cut := preview([]byte(raw + suffix))
		require.True(t, cut)
		require.Equal(t, raw, got)
	}
	got, _ := preview([]byte{0xff, 0xfe})
	require.True(t, utf8.ValidString(got))
	var req Request
	require.NoError(t, json.Unmarshal([]byte(`{"action":"rows","schema":"public","table":"example"}`), &req))
	require.Equal(t, Request{Action: "rows", Schema: "public", Table: "example"}, req)
	out := result("present", "absent")
	out.Rows = append(out.Rows, []*string{cell(""), nil})
	b, err := json.Marshal(out)
	require.NoError(t, err)
	require.JSONEq(t, `{"columns":["present","absent"],"rows":[["",null]]}`, string(b))
	b, err = json.Marshal(result())
	require.NoError(t, err)
	require.JSONEq(t, `{"columns":[],"rows":[]}`, string(b))
}

func FuzzInspectReplies(f *testing.F) {
	f.Add(byte(0), []byte("*2\r\n$1\r\n0\r\n*1\r\n$3\r\nabc\r\n"))
	f.Add(byte(1), []byte("+hash\r\n:-1\r\n*2\r\n$3\r\nkey\r\n$3\r\nval\r\n"))
	f.Add(byte(2), []byte{'D', 0, 0, 0, 6, 0, 0})
	f.Add(byte(2), []byte{'R', 0x7f, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, phase byte, packet []byte) {
		if len(packet) > 128<<10 {
			t.Skip()
		}
		r := bytes.NewReader(packet)
		var out Result
		var err error
		switch phase % 3 {
		case 0:
			out, err = inspectRedis(r, io.Discard, Request{Action: "keys"})
		case 1:
			out, err = inspectRedis(r, io.Discard, Request{Action: "value", Key: "YQ"})
		case 2:
			out, err = inspectPostgres(r, io.Discard, Request{Action: "tables"})
		}
		if err != nil {
			require.True(t, err == ErrUnavailable || err == ErrNotFound)
			require.Equal(t, Result{}, out)
			return
		}
		require.LessOrEqual(t, len(out.Rows), max(maxTables, maxScanPage))
		for _, row := range out.Rows {
			require.Len(t, row, len(out.Columns))
			for _, v := range row {
				if v != nil {
					require.True(t, utf8.ValidString(*v))
					require.LessOrEqual(t, len(*v), base64.RawURLEncoding.EncodedLen(maxKeyBytes))
				}
			}
		}
	})
}
