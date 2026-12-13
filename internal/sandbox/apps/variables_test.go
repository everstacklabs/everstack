package apps

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/services/encryption"
)

func variable(name, value string, secret bool) VariableInput {
	return VariableInput{Name: name, Value: &value, Secret: &secret}
}

func variableService(t *testing.T) (*Service, *guest) {
	t.Helper()
	s, g := setup(t)
	c, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	s.Cipher = c
	return s, g
}

func TestVariableValidationAndLiteralFile(t *testing.T) {
	good := variable("X", "", false)
	for _, p := range []VariablePatch{
		{Set: []VariableInput{good, good}},
		{Set: []VariableInput{good}, Remove: []string{"X"}},
		{Set: []VariableInput{{Name: "TEST"}}},
		{Remove: []string{"FOO", "FOO"}},
		{Set: []VariableInput{variable("TEST", "a\x00b", false)}},
		{Set: []VariableInput{variable("TEST", strings.Repeat("x", maxVariableBytes+1), true)}},
		{Set: []VariableInput{variable("TEST", string([]byte{0xff}), false)}},
	} {
		if !errors.Is(p.validate(), ErrVariables) {
			t.Fatal("invalid update accepted")
		}
	}
	for _, name := range []string{"PORT", "EVS_PORT", "EVS_LINK_KEY", "A=B", "FOO\nBAR", "9", "NO.SPACE", "X-KEY", "", " ", strings.Repeat("x", 129)} {
		if (&VariablePatch{Remove: []string{name}}).validate() == nil {
			t.Fatalf("accepted invalid name %q", name)
		}
	}
	p := &VariablePatch{}
	for i := 0; i < 4; i++ {
		p.Set = append(p.Set, variable(fmt.Sprintf("V%d", i), strings.Repeat("x", maxVariableBytes), true))
	}
	if _, _, err := environment(nil).apply(p); !errors.Is(err, ErrVariables) {
		t.Fatal("total size cap ignored")
	}
	p = &VariablePatch{Set: []VariableInput{variable("_A", " spaces # ' \" \\ $FOO \x60 \nINJECT=yes\n", true), good}}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	env, _, err := environment(nil).apply(p)
	if err != nil {
		t.Fatal(err)
	}
	want := "X=\"\"\n_A=\" spaces # ' \\\" \\\\ \\$FOO \\\x60 \nINJECT=yes\n\"\n"
	if string(env.file()) != want {
		t.Fatalf("environment file did not preserve literal value: %q", env.file())
	}
}

func TestPGAppVariablesAndPinnedRedeploy(t *testing.T) {
	s, g := variableService(t)
	ctx := t.Context()
	before, err := s.Variables(ctx, "t", "main")
	if err != nil || len(before.Variables) != 0 || before.Version != "" {
		t.Fatal("initial state", err)
	}
	req := deployment()
	req.Source.Pool = []string{"replica"}
	req.Source.Minimum = 2
	const secret = "hidden-value"
	const plain = "eu-west"
	req.Variables = &VariablePatch{Set: []VariableInput{variable("REGION", plain, false), variable("DATABASE_URL", secret, true)}}
	d, err := s.Deploy(ctx, "t", "main", req)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.History) != 1 || !slices.Equal(d.History[0].VariableChanges, []string{"DATABASE_URL", "REGION"}) {
		t.Fatalf("missing changed names: %+v", d.History)
	}
	state, err := s.Variables(ctx, "t", "main")
	if err != nil || state.Version == "" || len(state.Variables) != 2 || !state.Variables[0].Secret || state.Variables[0].Value != nil || *state.Variables[1].Value != plain {
		t.Fatal("wrong variables response", err)
	}
	if _, err = s.Variables(ctx, "other", "main"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-tenant read", err)
	}
	var ciphertext, raw string
	if err = s.DB.QueryRowxContext(ctx, `SELECT e.ciphertext,r.spec::text FROM sandbox_app_environments e JOIN sandbox_app_releases r ON r.app_label=e.app_label WHERE r.id=$1`, d.Pending).Scan(&ciphertext, &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw+ciphertext, plain) || strings.Contains(raw+ciphertext, secret) || !strings.HasPrefix(ciphertext, "evscred:v1:") {
		t.Fatal("values in release data or unsealed storage")
	}
	if _, err = s.openEnvironment("t", "unrelated", state.Version, ciphertext); err == nil {
		t.Fatal("accepted moved ciphertext")
	}
	g.startOutput = "listening " + secret
	live := cycle(t, s)
	if live.Active != d.Pending {
		t.Fatal("start failed", live.History[0].Detail)
	}
	cycle(t, s)
	if len(g.files) != 2 {
		t.Fatalf("got %d environment writes, want primary and replica", len(g.files))
	}
	for path, body := range g.files {
		if !strings.Contains(path, ":/run/evs-releases/") || !strings.HasSuffix(path, ".env") || !strings.Contains(body, secret) || !strings.Contains(body, plain) {
			t.Fatal("bad file install")
		}
	}
	commands := strings.Join(g.commands, "\n")
	if !strings.Contains(commands, "--property=EnvironmentFile=/run/evs-releases/"+live.Active+".env") || strings.Contains(commands, secret) || strings.Contains(commands, plain) {
		t.Fatal("secret exposed or missing protected EnvironmentFile")
	}
	logs, err := s.ReleaseLogs(ctx, "t", "main", live.Active, "")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal([]any{logs, state, live})
	if strings.Contains(string(encoded), secret) || !strings.Contains(string(encoded), loghistory.Redacted) {
		t.Fatal("missing startup output redaction")
	}

	req.Port = 3001
	req.Variables = nil
	if _, err = s.Deploy(ctx, "t", "main", req); !errors.Is(err, ErrVariablesChanged) {
		t.Fatal("implicit inheritance", err)
	}
	patch := &VariablePatch{Version: state.Version, Set: []VariableInput{variable("DATABASE_URL", "rotated", true)}, Remove: []string{"REGION"}}
	change := Request{Public: true, Port: 3000, Redeploy: live.Active, Variables: patch}
	if _, err = s.Deploy(ctx, "t", "main", change); !errors.Is(err, ErrBusy) {
		t.Fatal("same port", err)
	}
	got, err := s.Variables(ctx, "t", "main")
	if err != nil || !reflect.DeepEqual(state, got) {
		t.Fatal("failed queue committed changes", err)
	}
	change.Port = 3001
	next, err := s.Deploy(ctx, "t", "main", change)
	if err != nil || next.History[0].Ref != sha || next.History[0].Build != req.Source.Build || next.History[0].HealthPath != req.HealthPath || next.History[0].Minimum != 2 {
		t.Fatal("source settings not preserved", err)
	}
	g.failBuild = true
	failed := cycle(t, s)
	if failed.Active != live.Active || failed.History[0].State != ReleaseFailed {
		t.Fatal("failed edit affected live route")
	}
	newState, err := s.Variables(ctx, "t", "main")
	if err != nil || newState.Version == state.Version || len(newState.Variables) != 1 {
		t.Fatal("failed edits unavailable for retry", err)
	}
	if _, err = s.Deploy(ctx, "t", "main", change); !errors.Is(err, ErrVariablesChanged) {
		t.Fatal("stale edit accepted", err)
	}
	g.failBuild = false
	g.files = nil
	g.units = map[string]bool{}
	cycle(t, s)
	if len(g.files) != 2 {
		t.Fatal("recovery did not reinstall original environment")
	}
	for _, body := range g.files {
		if !strings.Contains(body, secret) || strings.Contains(body, "rotated") {
			t.Fatal("old release started with new environment")
		}
	}
	g.files = nil
	rollback := Request{Public: true, Port: 3001, Rollback: live.Active, Variables: &VariablePatch{Version: newState.Version}}
	if _, err = s.Deploy(ctx, "t", "main", rollback); err != nil {
		t.Fatal(err)
	}
	live = cycle(t, s)
	if live.Port != 3001 || len(g.files) != 1 {
		t.Fatal("rollback did not deploy")
	}
	for _, body := range g.files {
		if !strings.Contains(body, "rotated") || strings.Contains(body, secret) {
			t.Fatal("rollback resurrected old credentials")
		}
	}
	var count int
	if err = s.DB.Get(&count, "SELECT count(*) FROM sandbox_app_environments"); err != nil || count != 1 {
		t.Fatal("retired credential retained", err)
	}
	if _, err = s.Deploy(ctx, "t", "main", change); !errors.Is(err, ErrChanged) {
		t.Fatal("replayed edit against replaced release", err)
	}
	if _, err = s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3002, Redeploy: live.Active, Variables: &VariablePatch{Version: newState.Version, Remove: []string{"DATABASE_URL"}}}); err != nil {
		t.Fatal(err)
	}
	g.files = nil
	if cycle(t, s).Port != 3002 || len(g.files) != 0 {
		t.Fatal("removed variable still installed")
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='reused' WHERE id='main'`)
	if v, err := s.Variables(ctx, "t", "main"); err != nil || v.Version != "" {
		t.Fatal("new incarnation inherited old version", err)
	}
}

func TestPGAppVariablesFailClosed(t *testing.T) {
	for _, operation := range []string{"corrupt", "write", "expired", "reassigned", "runner-changed", "runner-unknown", "disabled"} {
		t.Run(operation, func(t *testing.T) {
			s, g := variableService(t)
			ctx := t.Context()
			req := deployment()
			req.Source = &Source{Start: "npm start"}
			req.Variables = &VariablePatch{Set: []VariableInput{variable("TOKEN", "sensitive", true)}}
			if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
				t.Fatal(err)
			}
			j, err := s.claim(ctx)
			if err != nil {
				t.Fatal(err)
			}
			switch operation {
			case "corrupt":
				pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_environments SET ciphertext='broken'`)
			case "write":
				g.failWrite = true
			case "expired":
				pgscratch.MustExec(t, s.DB, `UPDATE sandbox_apps SET lease_until=now()-interval '1 minute'`)
			case "reassigned":
				pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET tenant_id='other' WHERE id='main'`)
			case "runner-changed":
				pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET config='{"owner_run_id":"other"}'`)
			case "runner-unknown":
				pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET config='{}'`)
			case "disabled":
				s.Transport = nil
			}
			s.process(ctx, j)
			if len(g.files) != 0 || len(g.units) != 0 {
				t.Fatal("launched or transferred data without authorization or decryption")
			}
		})
	}
}

func TestPGActiveAndFailedJournalSecrets(t *testing.T) {
	s, _ := variableService(t)
	ctx := t.Context()
	req := deployment()
	req.Variables = &VariablePatch{Set: []VariableInput{variable("ALIAS", "abc", true), variable("DATABASE_URL", "postgres://app:passphrase@localhost/db", true), variable("MULTI", "first\nsecond", true)}}
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	cycle(t, s)
	targets, err := s.followTargets(ctx, "")
	if err != nil || len(targets) != 1 {
		t.Fatal(err)
	}
	h := &fakeHistory{read: func(sandbox.ExecRequest) (*sandbox.ExecResult, error) {
		msg := journalLine("s=1;i=1", time.Now().UnixMicro(), "6", `"abc passphrase second"`)
		return &sandbox.ExecResult{Stdout: journalOutput(msg+"\n", "")}, nil
	}}
	s.History = h
	f := journalFollower{s: s, watches: map[string]*list.Element{}}
	f.pollOne(ctx, f.watch(targets[0]))
	j, err := s.claimAfterNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.releaseEnvironment(ctx, j.Tenant, j.Label, j.Config.VariableVersion, j.Key)
	if err != nil {
		t.Fatal(err)
	}
	j.redact = env.redactor()
	s.recordUnitTail(ctx, j, "main")
	if len(h.lines) != 2 {
		t.Fatal("expected active and failed unit logs")
	}
	for _, batch := range h.lines {
		if batch.Lines[0].Text != "[REDACTED] [REDACTED] [REDACTED]" {
			t.Fatal("sensitive journal text persisted")
		}
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_environments SET ciphertext='broken'`)
	f.pollOne(ctx, &journalWatch{target: targets[0]})
	if len(h.lines) != 2 {
		t.Fatal("retained output without redaction context")
	}
}

func (s *Service) claimAfterNow(ctx context.Context) (job, error) {
	if _, err := s.DB.ExecContext(ctx, "UPDATE sandbox_apps SET next_check=now()"); err != nil {
		return job{}, err
	}
	return s.claim(ctx)
}
