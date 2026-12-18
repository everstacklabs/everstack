//go:build dbinspect_images

package dbinspect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Run with -tags=dbinspect_images and cached managed-service images. No host
// mounts, network, published ports, registry pulls, or existing credentials.
// All fixture input, including the disposable password, is sent on stdin.
func databaseImage(t *testing.T, kind string) func(Request) (Result, error) {
	t.Helper()
	var seed [32]byte
	rand.Read(seed[:])
	password := hex.EncodeToString(seed[:])
	image := "pgvector/pgvector:pg16"
	bridge := []string{"/bin/bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/5432; cat <&3 & pid=$!; cat >&3; kill $pid"}
	setup := strings.ReplaceAll(pgFixture, "__PASSWORD__", password)
	if kind == Redis {
		image = "redis:7-alpine"
		bridge = []string{"nc", "127.0.0.1", "6379"}
		setup = strings.NewReplacer("__PASSWORD__", password, "__HASH__", fmt.Sprintf("%x", sha256.Sum256([]byte(password)))).Replace(redisFixture)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	// Register cleanup before starting Docker. A daemon timeout can leave
	// a created container even if docker run never returns its ID.
	id := "dbinspect-" + strings.ToLower(rand.Text())
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		err := exec.CommandContext(cleanup, "docker", "rm", "-f", id).Run()
		if err != nil && !t.Failed() {
			t.Errorf("removing disposable container %s: %v", id, err)
		}
	})
	err := exec.CommandContext(ctx, "docker", "run", "-d", "--name", id, "--rm", "--pull=never", "--network=none",
		"--read-only", "--user=999:999", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--memory=512m",
		"--tmpfs=/tmp:uid=999,gid=999,mode=0700", "--entrypoint=/bin/sleep", image, "90").Run()
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", id, "/bin/sh", "-se")
	cmd.Stdin = strings.NewReader(setup)
	require.NoError(t, cmd.Run())

	return func(req Request) (Result, error) {
		// Relay stdin/stdout inside this isolated container into a single
		// net.Conn. The inspector never sees a service name or address.
		conn, peer := net.Pipe()
		child, stop := context.WithCancel(ctx)
		cmd := exec.CommandContext(child, "docker", append([]string{"exec", "-i", id}, bridge...)...)
		cmd.Stdin, cmd.Stdout = peer, peer
		require.NoError(t, cmd.Start())
		defer func() {
			peer.Close()
			stop()
			_ = cmd.Wait()
		}()
		return Inspect(ctx, kind, conn, password, req)
	}
}

const pgFixture = `
initdb --auth-local=trust --auth-host=scram-sha-256 -U postgres --no-sync -D /tmp/pg >/dev/null
pg_ctl -D /tmp/pg -w -l /dev/null -o "-h 127.0.0.1 -k /tmp" start >/dev/null
psql -X -w -U postgres -h /tmp -v ON_ERROR_STOP=1 >/dev/null <<'SQL'
CREATE ROLE app LOGIN NOSUPERUSER PASSWORD '__PASSWORD__';
CREATE DATABASE app OWNER app;
\connect app
SET ROLE app;
CREATE SCHEMA "sales.east";
CREATE TABLE "sales.east"."Orders""; --" ("from" integer, "a""b" text, "notes" text, "bytes" bytea);
INSERT INTO "sales.east"."Orders""; --" SELECT i, NULL, repeat('é',600), decode(string_agg(md5(j::text),''),'hex')
 FROM generate_series(1,51) i CROSS JOIN generate_series(1,1400) j GROUP BY i;
CREATE TABLE public.t (a integer, b text);
INSERT INTO public.t VALUES (42, '');
CREATE TABLE public.guarded (id integer);
INSERT INTO public.guarded VALUES (1);
CREATE FUNCTION public.guard() RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
BEGIN
  INSERT INTO public.t VALUES (99, 'unexpected');
  RETURN true;
END
$$;
ALTER TABLE public.guarded ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.guarded FORCE ROW LEVEL SECURITY;
CREATE POLICY rule ON public.guarded FOR SELECT USING (public.guard());
CREATE VIEW public.hidden AS SELECT 1 AS x;
CREATE TABLE public.empty ();
CREATE TABLE public.wide AS SELECT 1 AS x;
DO $$ BEGIN FOR i IN 1..40 LOOP EXECUTE format('ALTER TABLE public.wide ADD COLUMN col%s text', i); END LOOP; END $$;
SQL
`

const redisFixture = `
printf 'user default reset off\nuser app reset on #__HASH__ ~* &* +@read +@write +@connection +@transaction +@pubsub -@admin -@dangerous -@scripting\n' >/tmp/users.acl
redis-server --bind 127.0.0.1 --dir /tmp --aclfile /tmp/users.acl --save '' --daemonize yes --logfile /dev/null
for i in $(seq 1 50); do redis-cli ping >/dev/null 2>&1 && break; sleep 0.1; done
redis-cli >/dev/null <<'REDIS'
AUTH app __PASSWORD__
SET greeting hello
RPUSH items first second
SADD tags blue
HSET address city London
ZADD score 1.5 one
XADD events * hello world
REDIS
`

func TestPostgresImage(t *testing.T) {
	inspect := databaseImage(t, Postgres)
	_, err := inspect(Request{Action: "probe"})
	require.NoError(t, err)

	out, err := inspect(Request{Action: "tables"})
	require.NoError(t, err)
	require.Equal(t, []string{"Schema", "Table"}, out.Columns)
	require.Len(t, out.Rows, 5)
	require.Equal(t, []*string{cell("sales.east"), cell(`Orders"; --`)}, out.Rows[4])

	out, err = inspect(Request{Action: "rows", Schema: "sales.east", Table: `Orders"; --`})
	require.NoError(t, err)
	require.True(t, out.Truncated)
	require.Len(t, out.Rows, maxRows)
	require.Equal(t, []string{"from", `a"b`, "notes", "bytes"}, out.Columns)
	require.Nil(t, out.Rows[0][1])
	require.Equal(t, strings.Repeat("é", maxCellBytes/2), *out.Rows[0][2])
	require.Equal(t, omitted, *out.Rows[0][3])

	for _, table := range []string{"hidden", "missing", `t"; DROP TABLE t; --`} {
		_, err := inspect(Request{Action: "rows", Table: table})
		require.ErrorIs(t, err, ErrNotFound)
	}
	// A SELECT can invoke an application-defined row security policy.
	// This policy tries to write. The database must reject the statement.
	_, err = inspect(Request{Action: "rows", Table: "guarded"})
	require.Equal(t, ErrUnavailable, err)
	out, err = inspect(Request{Action: "rows", Table: "t"})
	require.NoError(t, err)
	require.False(t, out.Truncated)
	require.Equal(t, [][]*string{{cell("42"), cell("")}}, out.Rows)

	out, err = inspect(Request{Action: "rows", Table: "empty"})
	require.NoError(t, err)
	require.Equal(t, result(), out)
	out, err = inspect(Request{Action: "rows", Table: "wide"})
	require.NoError(t, err)
	require.True(t, out.Truncated)
	require.Len(t, out.Columns, maxColumns)
	require.Len(t, out.Rows[0], maxColumns)
}

func TestRedisImage(t *testing.T) {
	inspect := databaseImage(t, Redis)
	_, err := inspect(Request{Action: "probe"})
	require.NoError(t, err)
	out, err := inspect(Request{Action: "keys"})
	require.NoError(t, err)
	require.Equal(t, []string{"Key", "Token"}, out.Columns)
	require.Len(t, out.Rows, 6)
	values := map[string]string{
		"greeting": "hello", "items": "first", "tags": "blue",
		"address": "city = London", "score": "one @ 1.5", "events": "1 entry",
	}
	for _, key := range out.Rows {
		value, err := inspect(Request{Action: "value", Key: *key[1]})
		require.NoError(t, err)
		require.Equal(t, []string{"Type", "TTL", "Value"}, value.Columns)
		require.Equal(t, "-1", *value.Rows[0][1])
		require.Equal(t, values[*key[0]], *value.Rows[0][2])
	}
	_, err = inspect(Request{Action: "value", Key: base64.RawURLEncoding.EncodeToString([]byte("missing"))})
	require.ErrorIs(t, err, ErrNotFound)
}
