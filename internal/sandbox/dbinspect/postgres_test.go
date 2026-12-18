package dbinspect

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"
)

// A post-SCRAM transcript lets the default suite exercise malformed protocol
// frames and assert the precise SQL and bindings without requiring a server.
type pgReplies struct{ bytes.Buffer }

func (r *pgReplies) send(t *testing.T, msg pgproto3.BackendMessage) {
	t.Helper()
	data, err := msg.Encode(nil)
	require.NoError(t, err)
	r.Write(data)
}

func (r *pgReplies) query(t *testing.T, status byte, names []string, rows ...[][]byte) {
	t.Helper()
	r.send(t, &pgproto3.ParseComplete{})
	r.send(t, &pgproto3.BindComplete{})
	if names == nil {
		r.send(t, &pgproto3.NoData{})
	} else {
		desc := &pgproto3.RowDescription{}
		for _, name := range names {
			desc.Fields = append(desc.Fields, pgproto3.FieldDescription{Name: []byte(name)})
		}
		r.send(t, desc)
	}
	for _, row := range rows {
		r.send(t, &pgproto3.DataRow{Values: row})
	}
	r.send(t, &pgproto3.CommandComplete{CommandTag: []byte("ignored")})
	r.send(t, &pgproto3.ReadyForQuery{TxStatus: status})
}

func (r *pgReplies) begin(t *testing.T) {
	for range 4 {
		r.query(t, 'T', nil)
	}
}

func TestPostgresRowsProtocol(t *testing.T) {
	var server pgReplies
	server.begin(t)
	server.query(t, 'T', nil) // relation lock
	server.query(t, 'T', []string{"attname"}, [][]byte{[]byte(`a"b`)}, [][]byte{[]byte("from")})
	var rows [][][]byte
	for range maxRows + 1 {
		rows = append(rows, [][]byte{[]byte(strings.Repeat("x", 1024)), nil})
	}
	server.query(t, 'T', []string{`a"b`, "from"}, rows...)
	server.query(t, 'I', nil)
	req := Request{Action: "rows", Schema: "example.schema", Table: `x"; SELECT 2; --`}
	var sent bytes.Buffer
	out, err := inspectPostgres(&server, &sent, req)
	require.NoError(t, err)
	require.True(t, out.Truncated)
	require.Equal(t, []string{`a"b`, "from"}, out.Columns)
	require.Len(t, out.Rows, maxRows)
	require.Equal(t, []*string{cell(strings.Repeat("x", maxCellBytes)), nil}, out.Rows[0])

	b := pgproto3.NewBackend(&sent, io.Discard)
	var queries []string
	var params []string
	for {
		msg, err := b.Receive()
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		require.NoError(t, err)
		switch m := msg.(type) {
		case *pgproto3.Parse:
			queries = append(queries, m.Query)
		case *pgproto3.Bind:
			for _, p := range m.Parameters {
				params = append(params, string(p))
			}
		case *pgproto3.Describe, *pgproto3.Execute, *pgproto3.Sync:
		default:
			t.Fatalf("unexpected frontend message %T", msg)
		}
	}
	require.Len(t, queries, 8)
	require.Equal(t, []string{"BEGIN READ ONLY", "SET LOCAL search_path = pg_catalog", "SET LOCAL statement_timeout = 2500", "SET LOCAL lock_timeout = 1000"}, queries[:4])
	require.Equal(t, `LOCK TABLE ONLY "example.schema"."x""; SELECT 2; --" IN ACCESS SHARE MODE`, queries[4])
	require.Contains(t, queries[5], "n.nspname = $1 AND c.relname = $2")
	require.Equal(t, []string{req.Schema, req.Table}, params)
	require.Contains(t, queries[6], `pg_catalog.pg_column_size(t."a""b")`)
	require.Contains(t, queries[6], `FROM "example.schema"."x""; SELECT 2; --" AS t LIMIT 51`)
	require.Equal(t, "ROLLBACK", queries[7])
}

func TestPostgresProbeAndCatalog(t *testing.T) {
	var server pgReplies
	server.begin(t)
	server.query(t, 'T', []string{"?column?"}, [][]byte{[]byte("1")})
	server.query(t, 'I', nil)
	var sent bytes.Buffer
	out, err := inspectPostgres(&server, &sent, Request{Action: "probe"})
	require.NoError(t, err)
	require.Equal(t, result(), out)
	require.Contains(t, sent.String(), "SELECT 1\x00")
	server.begin(t)
	var rows [][][]byte
	for range maxTables + 1 {
		rows = append(rows, [][]byte{[]byte("public"), []byte("items")})
	}
	server.query(t, 'T', []string{"Schema", "Table"}, rows...)
	server.query(t, 'I', nil)
	out, err = inspectPostgres(&server, io.Discard, Request{Action: "tables"})
	require.NoError(t, err)
	require.Equal(t, []string{"Schema", "Table"}, out.Columns)
	require.Len(t, out.Rows, maxTables)
	require.True(t, out.Truncated)
}

func TestPostgresRejectsUnexpectedReplies(t *testing.T) {
	for _, tc := range []struct {
		msg  pgproto3.BackendMessage
		want error
	}{
		{&pgproto3.ErrorResponse{Code: "42P01", Message: fakePassword}, ErrNotFound},
		{&pgproto3.ErrorResponse{Code: "3F000", Detail: "SELECT " + fakePassword}, ErrNotFound},
		{&pgproto3.ErrorResponse{Code: "57014", Message: "timeout " + fakePassword}, ErrUnavailable},
		{&pgproto3.AuthenticationCleartextPassword{}, ErrUnavailable},
		{&pgproto3.ReadyForQuery{TxStatus: 'T'}, ErrUnavailable},
		{&pgproto3.CommandComplete{}, ErrUnavailable},
	} {
		var server pgReplies
		server.begin(t)
		server.send(t, tc.msg)
		out, err := inspectPostgres(&server, io.Discard, Request{Action: "rows", Table: "t"})
		require.Equal(t, tc.want, err)
		require.Equal(t, Result{}, out)
	}
	var server pgReplies
	server.query(t, 'I', nil) // BEGIN did not enter a transaction.
	_, err := inspectPostgres(&server, io.Discard, Request{Action: "tables"})
	require.Equal(t, ErrUnavailable, err)
	server.begin(t)
	server.Write([]byte{'D', 0x7f, 0xff, 0xff, 0xff}) // outsize frame, no body
	_, err = inspectPostgres(&server, io.Discard, Request{Action: "probe"})
	require.Equal(t, ErrUnavailable, err)
	server.begin(t)
	server.query(t, 'T', []string{"?column?"}, [][]byte{[]byte("2")})
	_, err = inspectPostgres(&server, io.Discard, Request{Action: "probe"})
	require.Equal(t, ErrUnavailable, err)
}
