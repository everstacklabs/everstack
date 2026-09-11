package openaiapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type sharedLeaseState struct {
	mu      sync.Mutex
	holder  string
	expires time.Time
}

type stalledLeaseStore struct{ *restartStore }

func (*stalledLeaseStore) AcquireSessionLease(context.Context, Ownership, string, string, time.Duration) (bool, error) {
	return true, nil
}
func (*stalledLeaseStore) RenewSessionLease(ctx context.Context, _ Ownership, _, _ string, _ time.Duration) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}
func (*stalledLeaseStore) ReleaseSessionLease(context.Context, Ownership, string, string) error {
	return nil
}

type delayedAcquireLeaseStore struct {
	*stalledLeaseStore
	delay time.Duration
}

func (s *delayedAcquireLeaseStore) AcquireSessionLease(context.Context, Ownership, string, string, time.Duration) (bool, error) {
	time.Sleep(s.delay)
	return true, nil
}

type lateRenewLeaseStore struct {
	*stalledLeaseStore
	delay time.Duration
}

func (s *lateRenewLeaseStore) RenewSessionLease(context.Context, Ownership, string, string, time.Duration) (bool, error) {
	time.Sleep(s.delay)
	return true, nil
}

type leasedRecoveryStore struct {
	*recoveryStore
	leases *sharedLeaseState
}

func (s *leasedRecoveryStore) AcquireSessionLease(_ context.Context, _ Ownership, _, holder string, ttl time.Duration) (bool, error) {
	s.leases.mu.Lock()
	defer s.leases.mu.Unlock()
	if s.leases.holder != "" && s.leases.holder != holder && time.Now().Before(s.leases.expires) {
		return false, nil
	}
	s.leases.holder, s.leases.expires = holder, time.Now().Add(ttl)
	return true, nil
}
func (s *leasedRecoveryStore) RenewSessionLease(_ context.Context, _ Ownership, _, holder string, ttl time.Duration) (bool, error) {
	s.leases.mu.Lock()
	defer s.leases.mu.Unlock()
	if s.leases.holder != holder || time.Now().After(s.leases.expires) {
		return false, nil
	}
	s.leases.expires = time.Now().Add(ttl)
	return true, nil
}
func (s *leasedRecoveryStore) ReleaseSessionLease(_ context.Context, _ Ownership, _, holder string) error {
	s.leases.mu.Lock()
	defer s.leases.mu.Unlock()
	if s.leases.holder == holder {
		s.leases.holder = ""
	}
	return nil
}

type countingRecoveryEnvironment struct {
	recoveryEnvironment
	mu           sync.Mutex
	reconciles   int
	relinquishes int
}

type countingRecoveryUpstream struct {
	recoveryUpstream
	mu      sync.Mutex
	streams int
}

func (u *countingRecoveryUpstream) StreamEvents(ctx context.Context, _ ConnectionSecret, _ string, _ func(UpstreamEvent) error) error {
	u.mu.Lock()
	u.streams++
	u.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}
func (e *countingRecoveryEnvironment) Reconcile(_ context.Context, r EnvironmentReconcileRequest) (*EnvironmentState, error) {
	e.mu.Lock()
	e.reconciles++
	e.mu.Unlock()
	return &EnvironmentState{SandboxID: r.SandboxID, Status: "pending"}, nil
}
func (e *countingRecoveryEnvironment) Relinquish(context.Context, Ownership, string) error {
	e.mu.Lock()
	e.relinquishes++
	e.mu.Unlock()
	return nil
}

func TestTwoServicesLeaseOneRecoveryOwnerAndTakeOverAfterShutdown(t *testing.T) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "user", Role: "admin"}
	base := &restartStore{owner: o, connection: Connection{ID: "connection", credentialRef: `encrypted:{"api_key":"app"}`, executorRef: `encrypted:{"executor_key":"executor"}`}, session: &Session{ID: "session", ConnectionID: "connection", UpstreamSessionID: "upstream", UpstreamEnvironmentID: "environment", SandboxID: "sandbox", Status: "active", Readiness: "pending", CleanupStatus: "active", Environment: EnvironmentSpec{Type: "self_hosted"}}}
	record := RecoveryRecord{Ownership: o, Session: *base.session}
	leasing := &sharedLeaseState{}
	env1, env2 := &countingRecoveryEnvironment{}, &countingRecoveryEnvironment{}
	upstream := &countingRecoveryUpstream{}
	s1, err := NewService(&leasedRecoveryStore{recoveryStore: &recoveryStore{restartStore: base, records: []RecoveryRecord{record}}, leases: leasing}, testCipher{}, upstream, env1, nil, Config{LeaseDuration: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := NewService(&leasedRecoveryStore{recoveryStore: &recoveryStore{restartStore: base, records: []RecoveryRecord{record}}, leases: leasing}, testCipher{}, upstream, env2, nil, Config{LeaseDuration: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	s1.SetRecoveryAuthorizer(allowRecovery{})
	s2.SetRecoveryAuthorizer(allowRecovery{})
	if err = s1.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = s2.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	if env1.reconciles+env2.reconciles != 1 {
		t.Fatalf("reconciles=%d, want one owner", env1.reconciles+env2.reconciles)
	}
	deadline := time.Now().Add(time.Second)
	for {
		upstream.mu.Lock()
		streams := upstream.streams
		upstream.mu.Unlock()
		if streams == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("streams=%d, want one owner", streams)
		}
		time.Sleep(time.Millisecond)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = s1.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if err = s2.StartRecovery(context.Background()); err != nil {
		t.Fatal(err)
	}
	if env2.reconciles != 1 {
		t.Fatalf("takeover reconciles=%d, want 1", env2.reconciles)
	}
	_ = s2.Close(closeCtx)
}

func TestLeaseDeadlineRelinquishesExecutorWhenRenewalStalls(t *testing.T) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance", PrincipalID: "user", Role: "admin"}
	env := &countingRecoveryEnvironment{}
	s, err := NewService(&stalledLeaseStore{restartStore: &restartStore{}}, testCipher{}, &ambiguousUpstream{}, env, nil, Config{LeaseDuration: 60 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if owned, _, err := s.acquireSessionOwnership(context.Background(), o, "session"); err != nil || !owned {
		t.Fatalf("owned=%v err=%v", owned, err)
	}
	deadline := time.Now().Add(150 * time.Millisecond)
	for {
		env.mu.Lock()
		relinquished := env.relinquishes
		env.mu.Unlock()
		if relinquished == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("executor ownership remained active past lease deadline")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDelayedLeaseResponseDoesNotCreateAlreadyExpiredLocalOwner(t *testing.T) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance"}
	store := &delayedAcquireLeaseStore{stalledLeaseStore: &stalledLeaseStore{restartStore: &restartStore{}}, delay: 50 * time.Millisecond}
	s, err := NewService(store, testCipher{}, &ambiguousUpstream{}, nil, nil, Config{LeaseDuration: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	owned, _, err := s.acquireSessionOwnership(context.Background(), o, "session")
	if owned || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("owned=%v err=%v", owned, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.Close(ctx)
}

func TestLateRenewalResponseCannotExtendLocalOwnership(t *testing.T) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance"}
	env := &countingRecoveryEnvironment{}
	store := &lateRenewLeaseStore{stalledLeaseStore: &stalledLeaseStore{restartStore: &restartStore{}}, delay: 100 * time.Millisecond}
	s, err := NewService(store, testCipher{}, &ambiguousUpstream{}, env, nil, Config{LeaseDuration: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if owned, _, err := s.acquireSessionOwnership(context.Background(), o, "session"); err != nil || !owned {
		t.Fatalf("owned=%v err=%v", owned, err)
	}
	deadline := time.Now().Add(70 * time.Millisecond)
	for {
		env.mu.Lock()
		n := env.relinquishes
		env.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late renewal response extended expired ownership")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.Close(ctx)
}
