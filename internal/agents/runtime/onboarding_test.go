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
		name                    string
		terminal, fail, timeout bool
	}{
		{name: "waiting for input"}, {name: "completed", terminal: true}, {name: "failed", fail: true}, {name: "timeout", timeout: true}, {name: "forced timeout", timeout: true, terminal: true},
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
			if tc.timeout {
				cfg.TurnTimeout = time.Nanosecond
			}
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
			if tc.timeout {
				state := runner.State()
				if state.FinishReason != "timeout" || state.IterationCount != 0 {
					t.Fatalf("timeout state=%+v", state)
				}
			}
			if !tc.fail && !tc.timeout {
				recorder.Want(t, "tenant", "a2")
			}
			recorder.None(t)
		})
	}
}

func TestSuccessfulOnboardingTurn(t *testing.T) {
	for _, reason := range []string{"stop", "end_turn", "timeout", "max_iterations", "max_steps", "max_tool_calls", "interrupted", "cancelled", "policy_blocked", "error", "token_budget_exhausted", "", "explicit_complete"} {
		for _, iterations := range []int32{0, 1} {
			want := iterations > 0 && (reason == "stop" || reason == "end_turn")
			if got := successfulOnboardingTurn(LoopState{FinishReason: reason, IterationCount: iterations}); got != want {
				t.Errorf("reason=%q iterations=%d got=%v", reason, iterations, got)
			}
		}
	}
}
