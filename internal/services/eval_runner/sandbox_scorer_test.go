package eval_runner

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type onboardingBackend struct {
	sandbox.Backend
	created sandbox.InstanceConfig
}

func (*onboardingBackend) Name() string                                      { return "onboarding-test" }
func (*onboardingBackend) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }
func (*onboardingBackend) Healthy(context.Context) error                     { return nil }
func (*onboardingBackend) Destroy(context.Context, string) error             { return nil }
func (b *onboardingBackend) Create(_ context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, error) {
	b.created = cfg
	return &sandbox.Instance{ID: id, Config: cfg, Status: sandbox.StatusRunning, CreatedAt: time.Now()}, nil
}
func TestSandboxPreservesAgentProvenance(t *testing.T) {
	recorder := onboardingtest.Install(t)
	backend := &onboardingBackend{}
	manager := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{MaxSandboxes: 4, DefaultImage: sandbox.DefaultDevImage})
	t.Cleanup(func() {
		if err := manager.DestroyAll(context.Background()); err != nil {
			t.Error(err)
		}
	})
	scorer := NewSandboxScorer(manager)
	if err := scorer.ensureSandbox(context.Background(), "eval-session", "tenant", ScoreConfig{ScorerLanguage: "python"}); err != nil {
		t.Fatal(err)
	}
	if !backend.created.AgentSession {
		t.Fatal("internal sandbox classified as user sandbox")
	}
	if backend.created.NetworkMode != sandbox.NetworkDeny || len(backend.created.AllowedHosts) != 0 {
		t.Fatal("scorers must run offline, even on gateways without an egress controller")
	}
	recorder.None(t)
}

func (*onboardingBackend) Stats(context.Context, string) (*sandbox.ContainerStats, error) {
	return nil, nil
}
