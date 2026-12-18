package kube

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/stretchr/testify/require"
)

// Opt in with EVS_TEST_APP_SERVICE_IMAGES=1 and locally cached images.
// Run the template commands twice over the same disposable data directory,
// with no network, host mounts, Kubernetes credentials or registry pulls.
func TestTemplateImages(t *testing.T) {
	if os.Getenv("EVS_TEST_APP_SERVICE_IMAGES") != "1" {
		t.Skip("requires cached test images and a local Docker daemon")
	}
	for _, kind := range []string{appservices.Postgres, appservices.Redis} {
		t.Run(kind, func(t *testing.T) {
			d, _ := testDriver(t)
			r := testResource(kind)
			s, err := d.resources(r)
			require.NoError(t, err)
			pod := s.set.want.Spec.Template.Spec
			c := pod.Containers[0]
			args := []string{"run", "--rm", "--pull=never", "--network=none", "--read-only",
				"--user=999:999", "--cap-drop=ALL", "--security-opt=no-new-privileges",
				"--memory=512m", "--cpus=1", "--tmpfs=/tmp:uid=999,gid=999,mode=0700",
				"--tmpfs=/credentials:uid=999,gid=999,mode=0700", "--tmpfs=/data:uid=999,gid=999,mode=0770",
				"-i", "--entrypoint=/bin/sh", c.Image, "-s", "--"}
			args = append(args, c.Command...)
			args = append(args, c.Args...)
			script := "set -eu\npassword=" + r.Password + "\n"
			for name, data := range s.secret.want.Data {
				script += "printf %s '" + string(data) + "' > /credentials/" + name + "\n"
			}
			if kind == appservices.Postgres {
				script += "export PGDATA=" + c.Env[0].Value + "\ninitialize() (\n" + pod.InitContainers[0].Command[2] + "\n)\n" + checkPostgres
			} else {
				script += checkRedis
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "docker", args...)
			cmd.Stdin = strings.NewReader(script)
			out, err := cmd.CombinedOutput()
			if bytes.Contains(out, []byte(r.Password)) || bytes.Contains(out, []byte("SCRAM-SHA-256$")) {
				t.Fatal("database credentials appeared in template logs")
			}
			require.NoError(t, err, "%s", out)
			require.Contains(t, string(out), "restart passed")
		})
	}
}

const checkPostgres = `
# Inspect arguments after shell expansion without printing them. Only the
# test clients use PGPASSWORD. The bootstrap reads the verifier server-side.
check_args() {
	case "$*" in
		*"$password"*|*'SCRAM-SHA-256$'*) exit 1 ;;
	esac
}
psql() { check_args "$@"; command psql "$@"; }
pg_ctl() { check_args "$@"; command pg_ctl "$@"; }
initdb() { check_args "$@"; command initdb "$@"; }
query() {
	PGPASSWORD="$password" psql -X -w -At -h 127.0.0.1 -U app -d app -v ON_ERROR_STOP=1 -c "$1"
}
# A malformed verifier must not become a login password or publish PGDATA.
mv /credentials/scram /credentials/original
printf %s 'SCRAM-SHA-256$16384:malformed' > /credentials/scram
if initialize; then exit 1; fi
test ! -e "$PGDATA"
mv /credentials/original /credentials/scram
for run in 1 2; do
	initialize
	"$@" >/tmp/server.log 2>&1 &
	pid=$!
	for attempt in $(seq 1 100); do
		pg_isready -q -h 127.0.0.1 -U app -d app && break
		sleep 0.1
	done
	test "$(query "select rolsuper or rolcreatedb or rolcreaterole or rolreplication or rolbypassrls from pg_roles where rolname = current_user")" = f
	test "$(psql -X -w -At -h /tmp -U postgres -c "select passwd is null from pg_shadow where usename = 'postgres'")" = t
	test "$(psql -X -w -At -h /tmp -U postgres -c "select rolpassword = pg_read_file('/credentials/scram') from pg_authid where rolname = 'app'")" = t
	if PGPASSWORD="$password" psql -X -w -h 127.0.0.1 -U postgres -d app -c 'select 1' 2>/dev/null; then exit 1; fi
	if PGPASSWORD=wrong psql -X -w -h 127.0.0.1 -U app -d app -c 'select 1' 2>/dev/null; then exit 1; fi
	if PGPASSWORD="$(cat /credentials/scram)" psql -X -w -h 127.0.0.1 -U app -d app -c 'select 1' 2>/dev/null; then exit 1; fi
	if test "$run" = 1; then query 'create table persisted as select 42 as value'; fi
	test "$(query 'select value from persisted')" = 42
	pg_ctl -D "$PGDATA" -w -m fast stop
	wait "$pid"
	cat /tmp/server.log
	if test "$run" = 1; then
		mv "$PGDATA/.everstack-scram-v1" /tmp/marker
		if initialize; then exit 1; fi
		mv /tmp/marker "$PGDATA/.everstack-scram-v1"
	fi
done
echo "restart passed"
`

const checkRedis = `
query() {
	REDISCLI_AUTH="$password" redis-cli --user app --raw "$@"
}
for run in 1 2; do
	"$@" >/tmp/server.log 2>&1 &
	pid=$!
	for attempt in $(seq 1 100); do
		test "$(query ping 2>/dev/null)" = PONG && break
		sleep 0.1
	done
	redis-cli ping | grep -q NOAUTH
	for command in 'config get dir' 'acl list' 'client kill type normal' 'flushall' 'eval return 0' 'save'; do
		query $command | grep -q NOPERM
	done
	if test "$run" = 1; then test "$(query set persisted 42)" = OK; fi
	test "$(query get persisted)" = 42
	kill -TERM "$pid"
	wait "$pid"
done
echo "restart passed"
`
