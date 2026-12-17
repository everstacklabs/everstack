package apps

import (
	"context"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/registry"
	"github.com/google/uuid"
)

type ReleaseEvent struct {
	Tenant, Label, ReleaseID, Placement, Origin string
	Action                                      ReleaseAction
}
type BuildEvent struct {
	ReleaseEvent
	AttemptID, Machine string
}

// ReleaseObserver receives only identifiers, a bounded outcome and elapsed
// time. The observer must respect the detached context's two-second budget.
type ReleaseObserver interface {
	ReleaseQueued(context.Context, ReleaseEvent)
	BuildStarted(context.Context, BuildEvent)
	BuildFinished(context.Context, BuildEvent, string, time.Duration)
	ReleaseFinished(context.Context, ReleaseEvent, string)
}

// Legacy flat specs do not persist the submitting UI action. Their execution
// is a deployment. The queue event carries the exact submitted action.
func (j job) releaseEvent() ReleaseEvent {
	return ReleaseEvent{Tenant: j.Tenant, Label: j.Label, ReleaseID: j.Key, Origin: j.ID, Action: ActionDeploy}
}

// observing is false unless an observer records the tenant, so every other
// tenant keeps the plain build path and runs no placement lookup.
func (s *Service) observing(tenant string) bool {
	return len(s.Observers) != 0 && s.Projects.EnabledFor(tenant) &&
		slices.ContainsFunc(s.Observers, func(o ReleaseObserver) bool { return projects.Observes(o, tenant) })
}

// Resolve missing attribution only after the writer commits. An unavailable
// observer read must never abort a release or run while holding its locks.
func (s *Service) observe(parent context.Context, event *ReleaseEvent, send func(context.Context, ReleaseObserver)) {
	if !s.observing(event.Tenant) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	if event.Placement == "" {
		placement, err := releasePlacement(ctx, s.DB, event.Tenant, event.Label, event.Origin)
		if err != nil {
			return
		}
		event.Placement = placement
	}
	for _, observer := range s.Observers {
		if ctx.Err() != nil {
			return
		}
		if !projects.Observes(observer, event.Tenant) {
			continue
		}
		_ = registry.Observe(ctx, func(clean context.Context) error {
			send(clean, observer)
			return nil
		})
	}
}

func (s *Service) observeQueued(ctx context.Context, e ReleaseEvent) {
	s.observe(ctx, &e, func(ctx context.Context, o ReleaseObserver) { o.ReleaseQueued(ctx, e) })
}

func (s *Service) observeFinished(ctx context.Context, e ReleaseEvent, result string) {
	s.observe(ctx, &e, func(ctx context.Context, o ReleaseObserver) { o.ReleaseFinished(ctx, e, result) })
}

// An attempt measures exactly one guest invocation. Retries, recovery and
// scale-out each get a fresh ID. Checkout and adoption do not count.
func (s *Service) buildGuest(ctx context.Context, j job, id string, command []string) error {
	if !s.observing(j.Tenant) {
		_, err := s.guest(ctx, id, 3*time.Minute, command...)
		return err
	}
	event := BuildEvent{ReleaseEvent: j.releaseEvent(), AttemptID: uuid.NewString(), Machine: id}
	s.observe(ctx, &event.ReleaseEvent, func(ctx context.Context, o ReleaseObserver) { o.BuildStarted(ctx, event) })
	started := time.Now()
	_, err := s.guest(ctx, id, 3*time.Minute, command...)
	elapsed := time.Since(started)
	result := "succeeded"
	if err != nil {
		result = "failed"
		if ctx.Err() != nil {
			result = "canceled"
		}
	}
	s.observe(ctx, &event.ReleaseEvent, func(ctx context.Context, o ReleaseObserver) { o.BuildFinished(ctx, event, result, elapsed) })
	return err
}
