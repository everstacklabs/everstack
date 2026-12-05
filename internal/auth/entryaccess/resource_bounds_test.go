package entryaccess

import (
	"context"
	"errors"
	"fmt"
	"github.com/jmoiron/sqlx"
	"sync/atomic"
	"testing"
	"time"
)

// Adapted from the review's Host cardinality overlay probe, with assertions
// and synchronous completion instead of a sleep and a log-only verdict.
func TestHostVariantsDoNotExpandWarningLedger(t *testing.T) {
	c := newChecker()
	var warnings atomic.Int64
	c.warn = func(string, ...any) { warnings.Add(1) }
	for i := 0; i < 5000; i++ {
		ctx := WithTargetResolver(context.Background(), fmt.Sprintf("rnd%d.example", i), func(context.Context) (Target, error) { return Target{}, errors.New("no rows") })
		c.allowed(ctx, nil, "user", Target{}, "local_session", Enforce)
	}
	if warnings.Load() != 1 || len(c.warnings) != 1 {
		t.Fatalf("warnings=%d ledger=%d, want one error bucket", warnings.Load(), len(c.warnings))
	}
}
func TestResolvedTargetIgnoresHostInDecisionKey(t *testing.T) {
	c, calls, _ := testChecker(snapshot{member: true, role: "owner"}, nil)
	for i := 0; i < 50; i++ {
		ctx := WithTargetResolver(context.Background(), fmt.Sprint(i), func(context.Context) (Target, error) {
			t.Error("resolver used for resolved target")
			return Target{}, nil
		})
		if !c.allowed(ctx, nil, "user", Target{InstanceID: "instance"}, "path", Enforce) {
			t.Fatal("owner denied")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("loads=%d, want one", calls.Load())
	}
}
func TestWarningLedgerHardCap(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		return snapshot{}, errors.New("unavailable")
	}
	for i := 0; i < 4200; i++ {
		c.allowed(context.Background(), nil, fmt.Sprint(i), Target{InstanceID: "instance"}, "path", Enforce)
	}
	if len(c.warnings) > 4096 {
		t.Fatalf("warnings=%d, exceeds hard cap", len(c.warnings))
	}
}
func TestDetachedLoadsBoundShadowAndWaitEnforce(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	started := make(chan struct{}, 256)
	release := make(chan struct{})
	defer close(release)
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		started <- struct{}{}
		<-release
		return snapshot{member: true, role: "owner"}, nil
	}
	for i := 0; i < 128; i++ {
		c.allowed(context.Background(), nil, fmt.Sprint(i), Target{InstanceID: "instance"}, "path", Shadow)
		<-started
	}
	// Duplicates must share a single completion signal without new waiters.
	for i := 0; i < 1000; i++ {
		if !c.allowed(context.Background(), nil, "0", Target{InstanceID: "instance"}, "path", Shadow) {
			t.Fatal("shadow denied")
		}
	}
	if !c.allowed(context.Background(), nil, "overflow", Target{InstanceID: "instance"}, "path", Shadow) {
		t.Fatal("full shadow denied")
	}
	select {
	case <-started:
		t.Fatal("load cap exceeded")
	case <-time.After(20 * time.Millisecond):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	now := time.Now()
	if c.allowed(ctx, nil, "deadline", Target{InstanceID: "instance"}, "path", Enforce) {
		t.Fatal("expired caller allowed")
	}
	if time.Since(now) < 40*time.Millisecond {
		t.Fatal("enforce denied immediately at cap")
	}
	select {
	case <-started:
		t.Fatal("waiting enforce started above cap")
	default:
	}
}
func TestEnforceAdmittedAfterLoadSlotReleased(t *testing.T) {
	c := newChecker()
	c.warn = func(string, ...any) {}
	started := make(chan struct{}, 256)
	release := make(chan struct{})
	c.load = func(context.Context, *sqlx.DB, Target, string) (snapshot, error) {
		started <- struct{}{}
		<-release
		return snapshot{member: true, role: "owner"}, nil
	}
	for i := 0; i < 128; i++ {
		c.allowed(context.Background(), nil, fmt.Sprint(i), Target{InstanceID: "instance"}, "path", Shadow)
		<-started
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- c.allowed(ctx, nil, "waiting", Target{InstanceID: "instance"}, "path", Enforce) }()
	select {
	case <-done:
		close(release)
		t.Fatal("enforce returned before capacity")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if !<-done {
		t.Fatal("enforce denied despite available slot before deadline")
	}
}
