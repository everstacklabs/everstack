// Package qualification measures a real, disposable sandbox against an isolated
// Postgres ledger. It never needs a deployed gateway, an API key or a VM host.
package qualification

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database/migrations"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/docker"
	"github.com/google/uuid"
)

type measurement struct {
	FirstMS int64   `json:"first_command_ms"`
	ReadyMS int64   `json:"workload_ready_ms"`
	DoneMS  int64   `json:"result_ms"`
	Passed  bool    `json:"passed"`
	Seconds int64   `json:"charged_seconds"`
	USD     float64 `json:"recorded_usd"`
}

func percentile(values []int64, p float64) int64 {
	v := slices.Clone(values)
	slices.Sort(v)
	return v[int(math.Ceil(p*float64(len(v))))-1]
}

// TestDockerTaskCost includes one deliberately rejected attempt per five
// successful tasks. Every attempt has a fresh sandbox. Readiness requires
// actual Python imports, file writes and a working test harness in /workspace.
// A process start, a shell prompt and a successful task are different events.
func TestDockerTaskCost(t *testing.T) {
	image := os.Getenv("EVS_QUALIFY_PYTHON_IMAGE")
	if image == "" {
		t.Skip("set EVS_QUALIFY_PYTHON_IMAGE to a trusted, pre-pulled Python image ID")
	}
	if !strings.HasPrefix(image, "sha256:") || len(image) != 71 {
		t.Fatal("supply the local sha256 image ID")
	}
	u, err := url.Parse(os.Getenv(pgscratch.EnvDSN))
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("use a disposable loopback PostgreSQL test cluster")
	}
	q := u.Query()
	q.Set("search_path", "everstack,public")
	u.RawQuery = q.Encode()
	t.Setenv(pgscratch.EnvDSN, u.String())
	db := pgscratch.New(t, "sandbox_task")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if err = migrations.Ensure(t.Context(), db, "postgres"); err != nil {
		t.Fatal(err)
	}
	owner := uuid.NewString()
	b, err := docker.New(docker.DockerConfig{LabelPrefix: "everstack.qualification." + owner})
	if err != nil {
		t.Fatal(err)
	}
	global := sandbox.DefaultGlobalSandboxConfig()
	global.Enabled = true
	global.WarmImages = nil
	m := sandbox.NewManager(b, global)
	m.SetDBForTest(db)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := m.DestroyAll(ctx); err != nil {
			t.Error(err)
		}
		if remaining, err := b.List(ctx); err != nil || len(remaining) > 0 {
			t.Errorf("disposable machines remain: count=%d, err=%v", len(remaining), err)
		}
	})
	cfg := sandbox.DefaultSandboxConfig()
	cfg.Enabled = true
	cfg.NetworkMode = "deny"
	cfg.Image = image
	cfg.CPULimit = 1
	cfg.MemoryMB = 1024
	const tasks = 20
	begin := time.Now()
	var first, ready []int64
	var cost float64
	var completed, attempts int
	for task := 0; task < tasks; task++ {
		for retry := 0; retry < 2; retry++ {
			fail := task%5 == 0 && retry == 0
			session := "qualification-" + uuid.NewString()
			start := time.Now()
			inst, err := m.GetOrCreate(t.Context(), session, owner, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if inst.Config.NetworkMode != sandbox.NetworkDeny {
				t.Fatal("workload requires offline isolation")
			}
			exec := func(command ...string) *sandbox.ExecResult {
				t.Helper()
				result, err := m.Exec(t.Context(), session, sandbox.ExecRequest{Command: command, Timeout: 15 * time.Second, MaxOutputBytes: 4096, SilentLog: true})
				if err != nil || result == nil || result.TimedOut {
					t.Fatalf("workload exec: %v", err)
				}
				return result
			}
			sample := measurement{}
			if res := exec("/bin/pwd"); res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "/workspace" {
				t.Fatalf("first command failed: %v", res)
			}
			sample.FirstMS = time.Since(start).Milliseconds()
			res := exec("python", "-c", `from pathlib import Path
import unittest
Path("total.py").write_text("def total(xs): return 0\n")
Path("test.py").write_text("from total import total\nassert total([1, 2, 3]) == 6\nassert total([]) == 0\nassert total([-1, 1]) == 0\n")
from total import total
assert total([]) == 0
print("ready")`)
			if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "ready" {
				t.Fatalf("project setup: %v", res)
			}
			sample.ReadyMS = time.Since(start).Milliseconds()
			body := "sum(xs)"
			if fail {
				body = "len(xs)"
			}
			res = exec("python", "-c", fmt.Sprintf(`from pathlib import Path
Path("total.py").write_text("def total(xs): return %s\n")
exec(Path("test.py").read_text())
print("pass")`, body))
			sample.DoneMS = time.Since(start).Milliseconds()
			sample.Passed = res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "pass"
			if sample.Passed == fail || fail && !strings.Contains(res.Stderr, "AssertionError") {
				t.Fatalf("unexpected project outcome: %v", res)
			}
			if err = m.Destroy(t.Context(), session); err != nil {
				t.Fatal(err)
			}
			var count int
			if err = db.QueryRowContext(t.Context(), `SELECT count(*),COALESCE(sum(duration_seconds),0),COALESCE(sum(cost_total_usd),0)
				FROM sandbox_usage_records WHERE sandbox_id=$1 AND tenant_id=$2`, inst.ID, owner).Scan(&count, &sample.Seconds, &sample.USD); err != nil || count != 1 || sample.USD <= 0 || sample.Seconds < 1 {
				t.Fatalf("expected one settled run: count=%d result=%+v err=%v", count, sample, err)
			}
			first = append(first, sample.FirstMS)
			ready = append(ready, sample.ReadyMS)
			attempts++
			cost += sample.USD
			line, _ := json.Marshal(sample)
			t.Logf("attempt %s", line)
			if sample.Passed {
				completed++
				break
			}
		}
	}
	usage, err := m.ComputeUsage(t.Context(), db, owner, sandbox.UsageRange{Start: begin, End: time.Now(), Limit: 250})
	if err != nil || completed != tasks || attempts != 24 || usage.Total != attempts || usage.EstimatedCount != 0 ||
		math.Abs(usage.SettledUSD-cost) > 1e-10 {
		t.Fatalf("report mismatch: completed=%d attempts=%d err=%v", completed, attempts, err)
	}
	t.Logf("docker image=%s attempts=%d completed=%d charged_seconds=%d total_usd=%.12f compute_usd_per_completed_task=%.12f first_command_ms_p50=%d first_command_ms_p95=%d workload_ready_ms_p50=%d workload_ready_ms_p95=%d",
		image, attempts, completed, usage.ComputeSeconds, cost, cost/float64(completed), percentile(first, .50), percentile(first, .95), percentile(ready, .50), percentile(ready, .95))
}
