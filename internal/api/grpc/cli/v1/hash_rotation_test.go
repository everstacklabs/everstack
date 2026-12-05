package v1

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/jmoiron/sqlx"
)

func TestCLIHashRotationFallback(t *testing.T) {
	if os.Getenv("EVS_HASH_ROTATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCLIHashRotationFallback$", "-test.count=1")
		cmd.Env = append(os.Environ(), "EVS_HASH_ROTATION_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("rotation subprocess failed: %s", out)
		}
		return
	}
	t.Setenv("EVS_API_KEY_HASH_SECRET", strings.Repeat("n", 40))
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-test"}`)
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := NewCLIServer(sqlx.NewDb(raw, "sqlmock"))
	header := http.Header{}
	header.Set("x-evs-api-key", "evs_sk_rotation_test")
	next, _ := apikeylib.HashWithSecret("evs_sk_rotation_test", strings.Repeat("n", 40))
	old, _ := apikeylib.HashWithSecret("evs_sk_rotation_test", "legacy-test")
	for _, bot := range []bool{false, true} {
		hash := next
		var surfaces interface{}
		if bot {
			hash = apikeylib.StoredHashPrefix + next
			surfaces = "{mcp}"
		}
		mock.ExpectQuery("SELECT .*hash_version.* FROM api_keys WHERE").WithArgs(next, apikeylib.StoredHashPrefix+next, int64(1), old, apikeylib.StoredHashPrefix+old, int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "hash", "hash_version", "user_id", "org_id", "instance_id", "surfaces"}).AddRow("key", hash, 1, "creator", "organization", "instance", surfaces))
		got, err := s.resolveAPIKeyContext(context.Background(), header)
		if bot {
			if err == nil {
				t.Fatal("bot key escalated through CLI fallback")
			}
		} else if err != nil || got.UserID != "creator" || got.OrgID != "organization" {
			t.Fatal("CLI rotation changed creator identity", err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
