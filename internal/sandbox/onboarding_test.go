package sandbox

import (
	"context"
	"errors"
	"golang.org/x/sync/semaphore"
	"testing"

	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
)

func TestOnboardingExecUserSandboxesOnly(t *testing.T) {
	for _, tc := range []struct {
		name, agent string
		ephemeral   bool
		marked      bool
	}{
		{"user", "", false, true}, {"persistent agent", "agent", false, false}, {"ephemeral agent", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := onboardingtest.Install(t)
			inst := &Instance{ID: "sandbox", AgentID: tc.agent, Config: InstanceConfig{TenantID: "tenant", AgentSession: tc.ephemeral}}
			m := &SandboxManager{}
			// No cache entry: ownership must come from the resolved instance.
			m.recordExecDone(inst, "sandbox", "session", "tenant", "done", nil, nil, "")
			if tc.marked {
				r.Want(t, "tenant", "s2")
				m.recordExecDone(inst, "sandbox", "session", "tenant", "done again", nil, nil, "")
			}
			r.None(t)
		})
	}
}

func TestOnboardingShellOpensBothAddressingModes(t *testing.T) {
	r := onboardingtest.Install(t)
	inst := &Instance{ID: "sandbox", Config: InstanceConfig{TenantID: "tenant", SessionID: "session"}}
	m := &SandboxManager{backend: &codingAgentWriteBackend{}, instances: map[string]*Instance{"session": inst}, instancesBySandbox: map[string]*Instance{"sandbox": inst}}
	shell, err := m.Shell(context.Background(), "session", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	shell.Conn.Close()
	r.Want(t, "tenant", "s3")
	shell, err = m.ShellBySandboxID(context.Background(), "sandbox", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	shell.Conn.Close()
	r.None(t)
}

type onboardingCreateBackend struct {
	Backend
	fail bool
}

func (*onboardingCreateBackend) Name() string { return "docker" }
func (b *onboardingCreateBackend) Create(_ context.Context, id string, cfg InstanceConfig) (*Instance, error) {
	if b.fail {
		return nil, errors.New("failed")
	}
	return &Instance{ID: id, Config: cfg, Status: StatusRunning}, nil
}

func TestOnboardingSandboxCreate(t *testing.T) {
	for _, tc := range []struct {
		name, agent             string
		ephemeral, fail, marked bool
	}{
		{"user", "", false, false, true}, {"persistent agent", "agent", false, false, false}, {"ephemeral agent", "", true, false, false}, {"failed", "", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := onboardingtest.Install(t)
			m := &SandboxManager{backend: &onboardingCreateBackend{fail: tc.fail}, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}, troopers: map[string]*Instance{}}
			_, err := m.ExecuteCreate(context.Background(), "sandbox", InstanceConfig{TenantID: "tenant", SessionID: "session", AgentID: tc.agent, AgentSession: tc.ephemeral})
			if (err != nil) != tc.fail {
				t.Fatalf("create error: %v", err)
			}
			if tc.marked {
				r.Want(t, "tenant", "s1")
			}
			r.None(t)
		})
	}
}

func TestOnboardingGetOrCreateExcludesAgentToolContext(t *testing.T) {
	for _, agent := range []bool{false, true} {
		t.Run(map[bool]string{false: "user", true: "agent tool"}[agent], func(t *testing.T) {
			r := onboardingtest.Install(t)
			backend := &agentNameCaptureBackend{}
			m := &SandboxManager{backend: backend, globalConfig: GlobalSandboxConfig{DefaultImage: DefaultDevImage, MaxSandboxes: 10}, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}, troopers: map[string]*Instance{}, createSem: semaphore.NewWeighted(1)}
			ctx := context.Background()
			if agent {
				ctx = WithAgentSandbox(ctx)
			}
			cfg := DefaultSandboxConfig()
			cfg.Name = "example"
			cfg.Enabled = true
			inst, err := m.GetOrCreate(ctx, "session", "tenant", cfg)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Config.AgentSession != agent {
				t.Fatalf("agent provenance=%v", inst.Config.AgentSession)
			}
			if !agent {
				r.Want(t, "tenant", "s1")
			}
			r.None(t)
		})
	}
}
