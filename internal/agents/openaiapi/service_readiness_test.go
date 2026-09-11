package openaiapi

import (
	"context"
	"errors"
	"testing"
)

type readinessStore struct {
	*restartStore
	updates   int
	readiness string
	updateErr error
}

func (s *readinessStore) UpdateSessionState(_ context.Context, _ Ownership, _ string, status, readiness, lastErr string) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	s.updates++
	s.session.Status = status
	s.session.Readiness = readiness
	s.session.LastError = lastErr
	s.readiness = readiness
	return nil
}

type readinessEnvironment struct {
	recoveryEnvironment
	requests   []EnvironmentObserveRequest
	missing    bool
	observeErr error
}

func (e *readinessEnvironment) Observe(_ context.Context, req EnvironmentObserveRequest) (*EnvironmentState, error) {
	e.requests = append(e.requests, req)
	if e.missing {
		return nil, errEnvironmentNotBound
	}
	if e.observeErr != nil {
		return nil, e.observeErr
	}
	return &EnvironmentState{Status: req.Status}, nil
}

func newReadinessService() (*Service, *readinessStore, *readinessEnvironment, Ownership) {
	o := Ownership{OrganizationID: "org", InstanceID: "instance"}
	store := &readinessStore{restartStore: &restartStore{
		owner:   o,
		session: &Session{ID: "session", Status: "active", Readiness: "connected"},
	}}
	environment := &readinessEnvironment{}
	return &Service{store: store, environments: environment}, store, environment, o
}

func TestDisconnectedEventPersistsPendingWithoutLocalBinding(t *testing.T) {
	service, store, environment, owner := newReadinessService()
	environment.missing = true

	err := service.observeEnvironmentEvent(context.Background(), owner, "session", UpstreamEvent{
		ID: "disconnect-1", Type: "agent.session.environment.disconnected",
	}, true)
	if err != nil {
		t.Fatalf("disconnected event stopped durable consumption: %v", err)
	}
	if store.readiness != "pending" || store.session.Status != "active" {
		t.Fatalf("persisted session = %+v", store.session)
	}
	if len(environment.requests) != 1 || environment.requests[0].Status != "pending" {
		t.Fatalf("observe requests = %+v", environment.requests)
	}

	if err = service.observeEnvironmentEvent(context.Background(), owner, "session", UpstreamEvent{
		ID: "connected-without-binding", Type: "agent.session.environment.connected",
	}, true); err != nil {
		t.Fatalf("missing local binding stopped durable consumption: %v", err)
	}
	if store.readiness != "pending" {
		t.Fatalf("missing binding invented readiness %q", store.readiness)
	}
}

func TestReplayedConnectedEventCannotMarkReplacementReady(t *testing.T) {
	service, store, environment, owner := newReadinessService()
	store.session.Readiness = "pending"

	if err := service.observeEnvironmentEvent(context.Background(), owner, "session", UpstreamEvent{
		ID: "old-connected", Type: "agent.session.environment.connected",
	}, false); err != nil {
		t.Fatal(err)
	}
	if len(environment.requests) != 0 || store.updates != 0 || store.session.Readiness != "pending" {
		t.Fatalf("replayed event changed readiness: requests=%d updates=%d readiness=%q", len(environment.requests), store.updates, store.session.Readiness)
	}
}

func TestDisconnectedEventDoesNotHideStoreFailure(t *testing.T) {
	service, store, _, owner := newReadinessService()
	want := errors.New("database unavailable")
	store.updateErr = want

	err := service.observeEnvironmentEvent(context.Background(), owner, "session", UpstreamEvent{
		ID: "disconnect-1", Type: "agent.session.environment.disconnected",
	}, true)
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want database failure", err)
	}
}

func TestEnvironmentObservationDoesNotHideOwnershipFailure(t *testing.T) {
	service, store, environment, owner := newReadinessService()
	want := errors.New("environment is not owned by authenticated instance")
	environment.observeErr = want
	err := service.observeEnvironmentEvent(context.Background(), owner, "session", UpstreamEvent{
		ID: "connected-foreign", Type: "agent.session.environment.connected",
	}, true)
	if !errors.Is(err, want) || store.updates != 0 {
		t.Fatalf("ownership failure hidden: err=%v updates=%d", err, store.updates)
	}
}
