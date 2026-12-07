package runtime

import (
	"context"
	"testing"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
)

func TestOnboardingAgentTurnFinishes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		terminal, fail bool
	}{
		{name: "waiting for input"}, {name: "completed", terminal: true}, {name: "failed", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := onboardingtest.Install(t)
			registry := gw.NewRegistry()
			if !tc.fail {
				registry.Register(cacheUsageProvider{model: "model"})
			}
			manager := NewSessionManager(NewEngine(registry, gw.NewRouter(registry, nil), nil), nil, nil, nil)
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				manager.GracefulShutdown(ctx)
			}()
			cfg := DefaultLoopConfig()
			cfg.EnableStreaming = false
			cfg.MaxIterations = 5
			input := &LoopInput{TenantID: "tenant", AgentID: "agent", SessionID: "session", Model: "@openai/model", UserInput: "hello"}
			_, err := manager.PrepareSession(context.Background(), "session", "agent", "tenant", input, SessionRunnerConfig{LoopConfig: cfg, ForceTerminalStatus: tc.terminal})
			if err != nil {
				t.Fatal(err)
			}
			manager.mu.RLock()
			runner := manager.runners["session"]
			manager.mu.RUnlock()
			if err := manager.LaunchSession(context.Background(), "session", input); err != nil {
				t.Fatal(err)
			}
			runner.Wait()
			if !tc.fail {
				recorder.Want(t, "tenant", "a2")
			}
			recorder.None(t)
		})
	}
}
