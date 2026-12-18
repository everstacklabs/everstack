// Package onboardingtest captures real asynchronous Mark calls without a database server.
package onboardingtest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"github.com/everstacklabs/everstack/internal/onboarding"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

type Mark struct {
	Tenant, ID string
	Detail     []byte
}
type Recorder struct{ marks chan Mark }
type recorderDriver struct{}
type recorderConn struct{ recorder *Recorder }

var nextID atomic.Uint64
var recorders sync.Map

func init() { sql.Register("onboarding-recorder", recorderDriver{}) }
func (recorderDriver) Open(id string) (driver.Conn, error) {
	r, ok := recorders.Load(id)
	if !ok {
		return nil, errors.New("unknown recorder")
	}
	return recorderConn{r.(*Recorder)}, nil
}
func (recorderConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (recorderConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }
func (recorderConn) Close() error                        { return nil }
func (c recorderConn) ExecContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
	detail, _ := args[2].Value.([]byte)
	c.recorder.marks <- Mark{Tenant: args[0].Value.(string), ID: args[1].Value.(string), Detail: detail}
	return driver.RowsAffected(1), nil
}

// Install enables the default onboarding writer until test cleanup.
func Install(t testing.TB) *Recorder {
	t.Helper()
	r := &Recorder{marks: make(chan Mark, 64)}
	id := fmt.Sprint(nextID.Add(1))
	recorders.Store(id, r)
	db, err := sql.Open("onboarding-recorder", id)
	if err != nil {
		t.Fatal(err)
	}
	onboarding.SetDefault(onboarding.NewStore(sqlx.NewDb(db, "onboarding-recorder"), nil))
	t.Cleanup(func() { onboarding.SetDefault(nil); db.Close(); recorders.Delete(id) })
	return r
}
func (r *Recorder) Want(t testing.TB, tenant, id string) Mark {
	t.Helper()
	select {
	case m := <-r.marks:
		if m.Tenant != tenant || m.ID != id {
			t.Fatalf("mark=%+v want %s/%s", m, tenant, id)
		}
		return m
	case <-time.After(time.Second):
		t.Fatalf("missing mark %s/%s", tenant, id)
		return Mark{}
	}
}
func (r *Recorder) None(t testing.TB) {
	t.Helper()
	select {
	case m := <-r.marks:
		t.Fatalf("unexpected mark: %+v", m)
	case <-time.After(25 * time.Millisecond):
	}
}
