//go:build recoveryqualification

package sandbox

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	s3pkg "github.com/everstacklabs/everstack/internal/storage/s3"
	"github.com/google/uuid"
)

// QualifyWorkspaceTransfer produces only a synthetic archive. It uses
// a fresh, disconnected container as the source and removes both that container
// and the upload file before invoking a second manager. Copy the verified result
// to an isolated second host for the workload test. No CLI or database secrets
// are passed into the guest.
func QualifyWorkspaceTransfer(t *testing.T, backend Backend) {
	output := os.Getenv("EVS_QUALIFY_WORKSPACE_OUTPUT")
	image := os.Getenv("EVS_QUALIFY_PYTHON_IMAGE")
	if output == "" || image == "" {
		t.Skip("set the workspace qualification output and local image digest")
	}
	if !strings.HasPrefix(image, "sha256:") || len(image) != 71 {
		t.Fatal("use the pre-pulled image digest")
	}
	endpoint := os.Getenv("EVS_SANDBOX_WORKSPACE_S3_TEST_ENDPOINT")
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() != "127.0.0.1" {
		t.Fatal("use a disposable loopback object store")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	store, err := s3pkg.New(ctx, s3pkg.Config{
		Endpoint: endpoint, Region: "us-east-1", Bucket: "workspaces", ForcePathStyle: true,
		AccessKeyID:     os.Getenv("EVS_SANDBOX_WORKSPACE_S3_TEST_ACCESS_KEY"),
		SecretAccessKey: os.Getenv("EVS_SANDBOX_WORKSPACE_S3_TEST_SECRET_KEY"),
		WireChecksum:    s3pkg.WireChecksumContentMD5,
	})
	if err != nil {
		t.Fatal(err)
	}
	bucket := snapshot.NewFromObjectStore(store, "workspaces")
	id := "portable-" + uuid.NewString()
	owner := snapshot.WorkspaceOwner{TenantID: "test", SandboxID: id, Incarnation: "original", RunID: "first"}
	t.Cleanup(func() {
		if err := bucket.DeleteIncarnation(context.Background(), owner); err != nil {
			t.Error(err)
		}
	})
	db := pgscratch.New(t, "portable")
	ddl, err := os.ReadFile("../orchestrator/sandbox/testdata/sandbox_instances.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(ddl))
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,workspace_incarnation,workspace_run_id)
		VALUES($1,$1,$2,'docker','fixture','running',$3,$4)`, id, owner.TenantID, owner.Incarnation, owner.RunID)
	if err != nil {
		t.Fatal(err)
	}
	source := &SandboxManager{backend: backend, db: db, globalConfig: GlobalSandboxConfig{DataDir: t.TempDir()}}
	setTestWorkspaceStore(source, bucket)
	created := false
	t.Cleanup(func() {
		if created {
			_ = exec.Command("docker", "rm", "-f", id).Run()
		}
	})
	docker := func(args ...string) {
		t.Helper()
		if data, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("Docker %s: %s, %v", args[0], data, err)
		}
	}
	start := func() {
		t.Helper()
		docker("create", "--name", id, "--label", "everstack.qualification=portable", "--user", "1000:1000", "--network", "none",
			"--read-only", "--tmpfs", "/workspace:exec,size=16m,uid=1000,gid=1000", "--tmpfs", "/tmp:size=2m,uid=1000,gid=1000",
			"--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--memory", "96m", "--pids-limit", "24",
			image, "sleep", "infinity")
		created = true
		docker("start", id)
	}
	start()
	docker("exec", id, "python", "-c", `from pathlib import Path
import hashlib,os
p=Path('/workspace')
d=os.urandom(3*1024*1024+37)
(p/'payload').write_bytes(d)
(p/'.digest').write_text(hashlib.sha256(d).hexdigest())
(p/'answer').write_text('#!/bin/sh\necho 42\n')
(p/'answer').chmod(0o755)
(p/'answer-link').symlink_to('answer')
Path('/tmp/source-only').write_text('outside')
`)
	path := filepath.Join(source.dataDir(), "export.tar.gz")
	if err = source.saveWorkspaceArchive(ctx, id, path); err != nil {
		t.Fatal(err)
	}
	ref, err := source.persistWorkspace(ctx, id, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("source archive remains")
	}
	if _, ok := snapshot.WorkspaceReceipt(ref, owner); !ok {
		t.Fatal("upload receipt does not belong to the run")
	}
	docker("rm", "-f", id)
	created = false
	target := &SandboxManager{backend: backend, db: db, globalConfig: GlobalSandboxConfig{DataDir: t.TempDir()}}
	setTestWorkspaceStore(target, snapshot.NewFromObjectStore(store, "workspaces"))
	parsed, _, _ := snapshot.ParseWorkspaceRef(ref)
	foreign := owner
	foreign.TenantID = "different"
	if err = bucket.GetWorkspace(ctx, foreign, parsed, io.Discard); !errors.Is(err, snapshot.ErrWorkspaceRefForeign) {
		t.Fatalf("cross-tenant transfer: %v", err)
	}
	retired := owner
	retired.Incarnation = "replacement"
	if err = bucket.GetWorkspace(ctx, retired, parsed, io.Discard); !errors.Is(err, snapshot.ErrWorkspaceRefForeign) {
		t.Fatalf("different incarnation: %v", err)
	}
	corrupt := parsed
	corrupt.SHA256 = strings.Repeat("0", 64)
	truncated := parsed
	truncated.SizeBytes--
	missing := parsed
	missing.Key += ".missing"
	for _, bad := range []snapshot.WorkspaceRef{corrupt, truncated, missing} {
		dest, _, err := target.materializeWorkspace(ctx, owner.TenantID, id, "", bad.String())
		if !errors.Is(err, ErrWorkspaceRestoreFailed) || dest != "" {
			t.Fatalf("should refuse broken workspace: path=%s err=%v", dest, err)
		}
		items, err := os.ReadDir(filepath.Join(target.dataDir(), id))
		if err != nil || len(items) != 0 {
			t.Fatalf("failed download left staging files: %v", err)
		}
	}
	dest, downloaded, err := target.materializeWorkspace(ctx, owner.TenantID, id, "", ref)
	if err != nil || !downloaded {
		t.Fatalf("restore after source removal: %v", err)
	}
	start()
	if err := target.restoreWorkspaceArchive(ctx, id, dest); err != nil {
		t.Fatal(err)
	}
	docker("exec", id, "python", "-c", `from pathlib import Path
import hashlib,subprocess
p=Path('/workspace')
d=(p/'payload').read_bytes()
assert len(d)==3*1024*1024+37
assert hashlib.sha256(d).hexdigest()==(p/'.digest').read_text()
assert (p/'answer-link').is_symlink()
assert subprocess.check_output([p/'answer-link']).strip()==b'42'
assert not Path('/tmp/source-only').exists()
`)
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(out, f)
	closeErr := out.Close()
	if err != nil || closeErr != nil || n != parsed.SizeBytes {
		_ = os.Remove(output)
		t.Fatalf("export: %d bytes, copy=%v close=%v", n, err, closeErr)
	}
	t.Logf("verified bytes=%d sha256=%s", n, parsed.SHA256)
}
