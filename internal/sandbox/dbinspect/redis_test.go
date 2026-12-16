package dbinspect

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	authFrame = "*3\r\n$4\r\nAUTH\r\n$3\r\napp\r\n$16\r\n" + fakePassword + "\r\n"
	pingFrame = "*1\r\n$4\r\nPING\r\n"
)

func bulkString(s string) string { return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s) }

func fakeRedis(t *testing.T, req Request, reply string) (Result, string, error) {
	t.Helper()
	c := testSocket("+OK\r\n" + reply)
	start := time.Now()
	out, err := Inspect(t.Context(), Redis, c, fakePassword, req)
	require.Equal(t, 1, c.closes)
	require.True(t, c.deadline.After(start) && !c.deadline.After(time.Now().Add(timeout)))
	require.True(t, strings.HasPrefix(c.out.String(), authFrame))
	return out, strings.TrimPrefix(c.out.String(), authFrame), err
}

func TestRedisProbeAndRedaction(t *testing.T) {
	out, commands, err := fakeRedis(t, Request{Action: "probe"}, "+PONG\r\n")
	require.NoError(t, err)
	require.Equal(t, result(), out)
	require.Equal(t, pingFrame, commands)
	for _, reply := range []string{"-WRONGPASS " + fakePassword + "\r\n", "+OK\r\n-ERR AUTH " + fakePassword + "\r\n", "+OK\r\n+PONG\n", "+OK\r\n+OK\r\n"} {
		c := testSocket(reply)
		out, err := Inspect(t.Context(), Redis, c, fakePassword, Request{Action: "probe"})
		require.Equal(t, ErrUnavailable, err)
		require.Equal(t, Result{}, out)
		require.Equal(t, 1, c.closes)
	}
}

func TestRedisBinaryKeyRoundTrip(t *testing.T) {
	key := "\x00\xff\r\n*1\r\n$4\r\nPING\r\n"
	raw := "*2\r\n" + bulkString("18446744073709551615") + "*2\r\n" + bulkString("normal") + bulkString(key)
	out, commands, err := fakeRedis(t, Request{Action: "keys"}, raw)
	require.NoError(t, err)
	require.Equal(t, "*4\r\n"+bulkString("SCAN")+bulkString("0")+bulkString("COUNT")+bulkString("50"), commands)
	require.Equal(t, "18446744073709551615", out.NextCursor)
	require.False(t, out.Truncated)
	require.Equal(t, "normal", *out.Rows[0][0])
	require.Contains(t, *out.Rows[1][0], `\xff`)
	token := *out.Rows[1][1]
	require.Equal(t, base64.RawURLEncoding.EncodeToString([]byte(key)), token)
	out, commands, err = fakeRedis(t, Request{Action: "value", Key: token}, "+string\r\n:123\r\n"+bulkString("hello"))
	require.NoError(t, err)
	require.Equal(t, [][]*string{{cell("string"), cell("123"), cell("hello")}}, out.Rows)
	require.Equal(t, "*2\r\n"+bulkString("TYPE")+bulkString(key)+
		"*2\r\n"+bulkString("TTL")+bulkString(key)+
		"*4\r\n"+bulkString("GETRANGE")+bulkString(key)+bulkString("0")+bulkString("512"), commands)
	out, commands, err = fakeRedis(t, Request{Action: "keys", Cursor: "18446744073709551615"}, "*2\r\n"+bulkString("0")+"*0\r\n")
	require.NoError(t, err)
	require.Contains(t, commands, bulkString("18446744073709551615"))
	require.Equal(t, result("Key", "Token"), out)
}

func TestRedisScanIsBounded(t *testing.T) {
	header := "*2\r\n" + bulkString("0")
	for _, tc := range []struct {
		page  string
		count int
	}{
		{"*3\r\n" + bulkString("") + bulkString(strings.Repeat("a", maxKeyBytes+1)) + bulkString("ok"), 1},
		{"*9223372036854775807\r\n" + strings.Repeat(bulkString("ok"), maxScanPage), maxScanPage},
		{"*1\r\n$9223372036854775807\r\n" + strings.Repeat("a", maxKeyBytes), 0},
	} {
		out, _, err := fakeRedis(t, Request{Action: "keys"}, header+tc.page)
		require.NoError(t, err)
		require.True(t, out.Truncated)
		require.Len(t, out.Rows, tc.count)
		if tc.count == 1 {
			require.Equal(t, "ok", *out.Rows[0][0])
		}
	}
	for _, body := range []string{
		"*2\r\n" + bulkString("not-a-cursor") + "*0\r\n",
		header + "*1\r\n$2\r\na",
		header + "*1\r\n$-1\r\n",
		header + "*1\r\n$1\r\na!\n",
		"*" + strings.Repeat("1", 4097),
		header + "*1\r\n$18446744073709551615\r\n",
	} {
		out, _, err := fakeRedis(t, Request{Action: "keys"}, body)
		require.Equal(t, ErrUnavailable, err)
		require.Equal(t, Result{}, out)
	}
}

func TestRedisValueSamplesAndErrors(t *testing.T) {
	req := Request{Action: "value", Key: "YQ"}
	for _, tc := range []struct{ kind, reply, want, command string }{
		{"string", bulkString(""), "", "GETRANGE"},
		{"list", bulkString("first"), "first", "LINDEX"},
		{"set", bulkString("member"), "member", "SRANDMEMBER"},
		{"hash", "*2\r\n" + bulkString("key") + bulkString("value"), "key = value", "HRANDFIELD"},
		{"zset", "*2\r\n" + bulkString("a") + bulkString("4"), "a @ 4", "ZRANGE"},
		{"stream", ":1000000\r\n", "1000000 entries", "XLEN"},
	} {
		out, commands, err := fakeRedis(t, req, "+"+tc.kind+"\r\n:-1\r\n"+tc.reply)
		require.NoError(t, err)
		require.Contains(t, commands, bulkString(tc.command))
		require.Equal(t, [][]*string{{cell(tc.kind), cell("-1"), cell(tc.want)}}, out.Rows)
	}
	for _, reply := range []string{"+none\r\n", "+string\r\n:-2\r\n", "+list\r\n:-1\r\n$-1\r\n", "+hash\r\n:42\r\n*0\r\n"} {
		_, _, err := fakeRedis(t, req, reply)
		require.Equal(t, ErrNotFound, err)
	}
	for _, reply := range []string{"+other\r\n:3\r\n", "+string\r\n:-3\r\n", "+list\r\n:42\r\n-ERR " + fakePassword + "\r\n", "+hash\r\n:42\r\n*4\r\n"} {
		out, _, err := fakeRedis(t, req, reply)
		require.Equal(t, ErrUnavailable, err)
		require.Equal(t, Result{}, out)
	}
	// The peer stops sending after the preview. No allocation or drain of
	// the announced length is needed on this one-use connection.
	out, _, err := fakeRedis(t, req, "+list\r\n:-1\r\n$9223372036854775807\r\n"+strings.Repeat("v", maxCellBytes+1))
	require.NoError(t, err)
	require.True(t, out.Truncated)
	require.Equal(t, strings.Repeat("v", maxCellBytes), *out.Rows[0][2])
}
