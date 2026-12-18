package sandbox

import (
	"context"
	"sync"
	"testing"
	"time"
)

// blockingExecBackend holds every exec until release is closed, so a test can
// look at the sandbox while a command is still running.
type blockingExecBackend struct {
	Backend
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingExecBackend) Exec(_ context.Context, _ string, _ ExecRequest) (*ExecResult, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return &ExecResult{}, nil
}

// A command that runs longer than the idle window must keep its sandbox
// awake: the idle checker only sees last_used_at, which used to move when the
// command started and ended but not while it ran.
func TestRunningCommandKeepsSandboxAwake(t *testing.T) {
	prev := execKeepAliveInterval
	execKeepAliveInterval = 10 * time.Millisecond
	t.Cleanup(func() { execKeepAliveInterval = prev })

	for _, tc := range []struct {
		name string
		run  func(m *SandboxManager) error
	}{
		{"by session", func(m *SandboxManager) error {
			_, err := m.Exec(context.Background(), "sess-1", ExecRequest{Command: []string{"sleep", "600"}})
			return err
		}},
		{"by sandbox id", func(m *SandboxManager) error {
			_, err := m.ExecBySandboxID(context.Background(), "sbx_1", ExecRequest{Command: []string{"sleep", "600"}})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &blockingExecBackend{started: make(chan struct{}), release: make(chan struct{})}
			stale := time.Now().Add(-time.Hour)
			inst := &Instance{ID: "sbx_1", LastUsedAt: stale, Config: InstanceConfig{WorkDir: "/workspace", SessionID: "sess-1"}}
			m := &SandboxManager{
				backend:            b,
				instances:          map[string]*Instance{"sess-1": inst},
				instancesBySandbox: map[string]*Instance{"sbx_1": inst},
			}
			done := make(chan error, 1)
			go func() { done <- tc.run(m) }()
			<-b.started

			// Let the start-of-command touch land, then age it out and
			// check that the running command refreshes it again.
			time.Sleep(20 * time.Millisecond)
			m.mu.Lock()
			inst.LastUsedAt = stale
			m.mu.Unlock()
			deadline := time.Now().Add(2 * time.Second)
			for {
				m.mu.Lock()
				refreshed := inst.LastUsedAt.After(stale)
				m.mu.Unlock()
				if refreshed {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("a running command did not refresh the sandbox's last activity")
				}
				time.Sleep(5 * time.Millisecond)
			}

			close(b.release)
			if err := <-done; err != nil {
				t.Fatalf("exec: %v", err)
			}
		})
	}
}
