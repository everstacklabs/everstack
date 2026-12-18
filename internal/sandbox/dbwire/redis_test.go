package dbwire

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedisUpstream(t *testing.T) {
	upstream := stream([]byte("+OK\r\n+PONG\r\n"))
	welcome, err := Open(t.Context(), "redis", upstream, serverPass)
	require.NoError(t, err)
	require.Equal(t, "*3\r\n$4\r\nAUTH\r\n$3\r\napp\r\n$22\r\nmanaged-database-token\r\n", upstream.out.String())
	require.Equal(t, "+OK\r\n", string(welcome))
	require.Equal(t, "+PONG\r\n", upstream.in.String())
	upstream.check(t)

	for _, response := range []string{"-WRONGPASS " + serverPass + " private-db.cluster.local\r\n", "+OK", "+NO\r\n", "+OK\n\n"} {
		c := stream([]byte(response))
		welcome, err := Open(t.Context(), "redis", c, serverPass)
		require.Nil(t, welcome)
		require.Equal(t, errHandshake, err)
		c.check(t)
	}
}

func TestRedisLocalAuthAndHelloPipelines(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		proto string
	}{
		{"auth", []string{"AUTH", "app", localPass}, ""},
		{"resp2", []string{"hello", "2", "auth", "app", localPass}, "2"},
		{"resp3", []string{"HELLO", "3", "AUTH", "app", localPass}, "3"},
		{"go-redis", []string{"hello", "3", "auth", "app", localPass, "setname", "test"}, "3"},
		{"name-first", []string{"Hello", "3", "SetName", localPass, "Auth", "app", localPass}, "3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pipeline := append(redisCommand("CLIENT", "SETINFO", "LIB-NAME", "node-redis"), redisCommand("PING")...)
			client := stream(append(redisCommand(tt.args...), pipeline...))
			remote := stream(nil)
			finish, err := Accept(t.Context(), "redis", client, localPass)
			require.NoError(t, err)
			require.Zero(t, client.out.Len())
			require.NoError(t, finish([]byte("+OK\r\n"), remote))
			require.Equal(t, pipeline, client.in.Bytes())
			if tt.proto != "" {
				require.Equal(t, "*2\r\n$5\r\nHELLO\r\n$1\r\n"+tt.proto+"\r\n", remote.out.String())
				require.Zero(t, client.out.Len())
				remote.check(t)
			} else {
				require.Zero(t, remote.out.Len())
				require.Equal(t, "+OK\r\n", client.out.String())
			}
			client.check(t)
		})
	}
}

func TestRedisRejectsMalformedOrUnauthenticated(t *testing.T) {
	for _, data := range [][]byte{
		redisCommand("AUTH", localPass),
		redisCommand("AUTH", "default", localPass),
		redisCommand("AUTH", "app", "wrong"),
		redisCommand("HELLO", "3"),
		redisCommand("HELLO", "4", "AUTH", "app", localPass),
		redisCommand("HELLO", "3", "AUTH", "app", "wrong"),
		redisCommand("HELLO", "3", "AUTH", "app", localPass, "SELECT", "1"),
		redisCommand("HELLO", "3", "AUTH", "app", localPass, "AUTH", "x"),
		append(redisCommand("PING"), redisCommand("AUTH", "app", localPass)...),
		[]byte("AUTH app " + localPass + "\r\n"),
		[]byte("*3\r\n$9999999999999999999999999\r\n"),
		[]byte("*999999999\r\n"),
		[]byte("*3\r\n$-1\r\n"),
		[]byte("*3\r\n$04\r\nAUTH\r\n"),
		[]byte("*3\r\n$4\r\nAUTHxx"),
		[]byte("*3\r\n$4\nAUTH\r\n"),
		[]byte("*3\r\n+AUTH\r\n"),
	} {
		client := stream(data)
		finish, err := Accept(t.Context(), "redis", client, localPass)
		require.Nil(t, finish)
		require.Equal(t, errHandshake, err)
		require.Zero(t, client.out.Len())
		client.check(t)
	}
}

func TestRedisInvalidWelcomeNeverEnablesRelay(t *testing.T) {
	for _, data := range []string{"", "-ERR private-db\r\n", "+OK\r\n+EXTRA\r\n", strings.Repeat("a", MaxWelcomeSize+1)} {
		client := stream(redisCommand("HELLO", "3", "AUTH", "app", localPass))
		remote := stream(nil)
		finish, err := Accept(t.Context(), "redis", client, localPass)
		require.NoError(t, err)
		require.ErrorIs(t, finish([]byte(data), remote), errHandshake)
		require.Zero(t, remote.out.Len())
		require.Zero(t, client.out.Len())
	}
}
