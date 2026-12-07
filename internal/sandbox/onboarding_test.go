package sandbox

import (
	"context"
	"errors"
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/semaphore"
	"testing"
	"time"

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

type onboardingExecBackend struct {
	Backend
	fail bool
}

func (b *onboardingExecBackend) Exec(context.Context, string, ExecRequest) (*ExecResult, error) {
	if b.fail {
		return nil, errors.New("backend unavailable")
	}
	return &ExecResult{ExitCode: 7}, nil
}

func TestOnboardingExecRequiresExecutedCommand(t *testing.T) {
	for _, byID := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("byID=%v/fail=%v", byID, fail), func(t *testing.T) {
				r := onboardingtest.Install(t)
				inst := &Instance{ID: "sandbox", Config: InstanceConfig{TenantID: "tenant", SessionID: "session"}}
				m := &SandboxManager{backend: &onboardingExecBackend{fail: fail}, instances: map[string]*Instance{"session": inst}, instancesBySandbox: map[string]*Instance{"sandbox": inst}}
				var result *ExecResult
				var err error
				if byID {
					result, err = m.ExecBySandboxID(context.Background(), "sandbox", ExecRequest{Command: []string{"false"}})
				} else {
					result, err = m.Exec(context.Background(), "session", ExecRequest{Command: []string{"false"}})
				}
				if (err != nil) != fail {
					t.Fatalf("exec err=%v", err)
				}
				if !fail {
					if result.ExitCode != 7 {
						t.Fatal("expected nonzero exit")
					}
					r.Want(t, "tenant", "s2")
				}
				r.None(t)
			})
		}
	}
}

func TestOnboardingShellExcludesAgentSandboxes(t *testing.T) {
	for _, byID := range []bool{false, true} {
		for _, ephemeral := range []bool{false, true} {
			t.Run(fmt.Sprintf("byID=%v/ephemeral=%v", byID, ephemeral), func(t *testing.T) {
				r := onboardingtest.Install(t)
				inst := &Instance{ID: "sandbox", Config: InstanceConfig{TenantID: "tenant", SessionID: "session", AgentSession: ephemeral}}
				if !ephemeral {
					inst.AgentID = "agent"
				}
				m := &SandboxManager{backend: &codingAgentWriteBackend{}, instances: map[string]*Instance{"session": inst}, instancesBySandbox: map[string]*Instance{"sandbox": inst}}
				var shell *ShellSession
				var err error
				if byID {
					shell, err = m.ShellBySandboxID(context.Background(), "sandbox", nil, "")
				} else {
					shell, err = m.Shell(context.Background(), "session", nil, "")
				}
				if err != nil {
					t.Fatal(err)
				}
				shell.Conn.Close()
				r.None(t)
			})
		}
	}
}

func TestRestoredSandboxHydratesAgentProvenance(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inst := &Instance{ID: "sandbox", Status: StatusStopped, Config: InstanceConfig{TenantID: "tenant", SessionID: "session"}}
	m := &SandboxManager{db: sqlx.NewDb(db, "sqlmock"), instances: map[string]*Instance{"session": inst}}
	mock.ExpectQuery(`(?s)SELECT.*agent_session.*FROM sandbox_instances`).WithArgs("sandbox").
		WillReturnRows(sqlmock.NewRows([]string{"name", "billing_started_at", "billing_ended_at", "last_used_at", "idle_retention_secs", "keep_warm", "agent_id", "persistent", "agent_session"}).AddRow("", nil, nil, nil, 0, false, nil, false, true))
	m.hydrateRestoredInstanceMetadataFromDB()
	if isUserSandbox(inst) || !inst.Config.AgentSession {
		t.Fatal("restored agent sandbox classified as user sandbox")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOnboardingRecreatedCronSandboxPreservesAgentProvenance(t *testing.T) {
	r := onboardingtest.Install(t)
	m := &SandboxManager{backend: &agentNameCaptureBackend{}, globalConfig: GlobalSandboxConfig{DefaultImage: DefaultDevImage, MaxSandboxes: 10}, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}, troopers: map[string]*Instance{}, createSem: semaphore.NewWeighted(1)}
	inst, err := m.GetOrRecreate(context.Background(), "cron-session", "tenant", []byte(`{"image":"alpine","agent_session":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Config.AgentSession {
		t.Fatal("cron recreation lost agent provenance")
	}
	r.None(t)
}

func TestWarmInstanceCacheRestoresAgentProvenance(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprint(cached), func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			inst := &Instance{ID: "sandbox", Config: InstanceConfig{SessionID: "session"}}
			m := &SandboxManager{db: sqlx.NewDb(db, "sqlmock"), instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}}
			if cached {
				m.instances["session"] = inst
			}
			mock.ExpectQuery(`(?s)SELECT.*FROM sandbox_instances`).WillReturnRows(sqlmock.NewRows([]string{
				"id", "session_id", "instance_id", "container_id", "backend", "status", "lifecycle_state", "created_at", "billing_started_at", "billing_ended_at", "last_used_at", "name", "agent_id", "persistent", "config", "image", "short_code", "agent_target", "keep_warm",
			}).AddRow("sandbox", "session", nil, "container", "docker", "running", "running", time.Now(), nil, nil, nil, "", nil, false, []byte(`{"tenant_id":"tenant","agent_session":true}`), "alpine", "abc123", nil, false))
			if !m.warmInstanceCache() {
				t.Fatal("warm cache failed")
			}
			if !m.instances["session"].Config.AgentSession || isUserSandbox(m.instances["session"]) {
				t.Fatal("warmed agent sandbox classified as user sandbox")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
