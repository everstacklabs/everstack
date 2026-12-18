package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/servicelink"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"github.com/everstacklabs/everstack/internal/services/encryption"
)

const (
	maxVariables        = 64
	maxVariableBytes    = 16 << 10
	maxEnvironmentBytes = 64 << 10
)

var (
	variableName            = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)
	ErrVariables            = errors.New("invalid application variables")
	ErrVariablesChanged     = errors.New("application variables changed, reload and review them before deploying")
	ErrVariablesUnavailable = errors.New("application variables are unavailable")
)

// VariablePatch lives only in the incoming request. Replacing a sealed value
// always requires a new value. There is no operation to reveal an old secret.
type VariablePatch struct {
	Version string          `json:"version"`
	Set     []VariableInput `json:"set,omitempty"`
	Remove  []string        `json:"remove,omitempty"`
}

type VariableInput struct {
	ServiceID string  `json:"service_id,omitempty"`
	Name      string  `json:"name"`
	Value     *string `json:"value"`
	Secret    *bool   `json:"secret"`
}

// Variables is the read model. A secret has no value field, even when empty.
type Variables struct {
	Version   string         `json:"version"`
	Variables []VariableInfo `json:"variables"`
}

type VariableInfo struct {
	Name      string  `json:"name"`
	Secret    bool    `json:"secret"`
	Value     *string `json:"value,omitempty"`
	ServiceID string  `json:"service_id,omitempty"`
}

type storedVariable struct {
	Name      string
	Value     string
	Secret    bool
	ServiceID string
}

type environment []storedVariable

func (p *VariablePatch) changed() bool {
	return p != nil && len(p.Set)+len(p.Remove) != 0
}

func (p *VariablePatch) validate() error {
	return p.validateWith(nil)
}

func (p *VariablePatch) validateWith(refs *VariableReferences) error {
	if len(p.Set) > maxVariables || len(p.Remove) > maxVariables {
		return ErrVariables
	}
	seen := make(map[string]bool)
	validName := func(name string) bool {
		if !variableName.MatchString(name) || name == "PORT" || strings.HasPrefix(name, "EVS_") || seen[name] {
			return false
		}
		seen[name] = true
		return true
	}
	for _, v := range p.Set {
		if !validName(v.Name) || v.Secret == nil || v.Kind() == 0 {
			return ErrVariables
		}
		if ref, id, ok := v.Reference(refs); ok {
			if ref == nil || ref.Validate(v.Name, id) != nil || !*v.Secret {
				return ErrVariables
			}
			continue
		}
		if v.Value == nil || len(*v.Value) > maxVariableBytes ||
			!utf8.ValidString(*v.Value) || strings.IndexByte(*v.Value, 0) >= 0 {
			return ErrVariables
		}
	}
	for _, name := range p.Remove {
		if !validName(name) {
			return ErrVariables
		}
	}
	return nil
}

func (env environment) apply(p *VariablePatch) (environment, []string, error) {
	values := make(map[string]storedVariable, len(env))
	for _, v := range env {
		values[v.Name] = v
	}
	var changed []string
	for _, name := range p.Remove {
		if _, ok := values[name]; !ok {
			return nil, nil, ErrVariablesChanged
		}
		delete(values, name)
		changed = append(changed, name)
	}
	for _, input := range p.Set {
		v := storedVariable{Name: input.Name, ServiceID: input.ServiceID, Secret: *input.Secret}
		if input.Value != nil {
			v.Value = *input.Value
		}
		// Do not disclose whether a supplied value matched a stored secret.
		if old, ok := values[v.Name]; !ok || old.Secret || old != v {
			changed = append(changed, v.Name)
		}
		values[v.Name] = v
	}
	if len(values) > maxVariables {
		return nil, nil, ErrVariables
	}
	next := make(environment, 0, len(values))
	total := 0
	for _, v := range values {
		total += len(v.Name) + len(v.Value) + 2
		if v.ServiceID != "" {
			total += 160
		} // upper bound on a generated connection string
		if total > maxEnvironmentBytes {
			return nil, nil, ErrVariables
		}
		next = append(next, v)
	}
	slices.SortFunc(next, func(a, b storedVariable) int { return strings.Compare(a.Name, b.Name) })
	slices.Sort(changed)
	return next, changed, nil
}

// The reference is also inside the sealed payload so self-hosted gateways
// using the legacy cipher reject a ciphertext moved between rows.
type sealedEnvironment struct {
	Binding string
	Values  environment
}

func environmentRef(tenant, label, version string) string {
	return encryption.Reference("sandbox-app-environment", tenant, label, version)
}

func (s *Service) openEnvironment(tenant, label, version, ciphertext string) (environment, error) {
	ref := environmentRef(tenant, label, version)
	raw, err := s.Cipher.DecryptFor(tenant, ref, ciphertext)
	var payload sealedEnvironment
	if err != nil || json.Unmarshal([]byte(raw), &payload) != nil || payload.Binding != ref || payload.Values == nil {
		return nil, ErrVariablesUnavailable
	}
	return payload.Values, nil
}

func (s *Service) VariablesEnabled() bool {
	return s != nil && s.Cipher != nil && s.Transport != nil && s.Transport.ReleaseTransportEnabled()
}

func (s *Service) CanManageVariables(ctx context.Context, tenant string) bool {
	return s.VariablesEnabled() && (s.AllowVariables == nil || s.AllowVariables(ctx, tenant))
}

// The push gate permits reuse of one reviewed version, never an edit.
func (s *Service) CanManagePushVariables(proof *pushauth.PushAuthority, tenant, label, version string) bool {
	return s.VariablesEnabled() && proof.Variables(tenant, label, version)
}

// A protected VM can expose a credential through its filesystem, process
// tree, snapshots or shell. Keep its administrative surface scoped to users
// authorized to deploy code with those credentials, including after unlink.
func (s *Service) CanAccessMachine(ctx context.Context, tenant, id string) bool {
	if s.AllMachines(ctx, tenant) {
		return true
	}
	return sandbox.UnrestrictedMachine(ctx, s.DB, id)
}

// AllMachines is CanAccessMachine's tenant-wide grant. It needs no machine
// ID, so a reader can decide it before opening a snapshot.
func (s *Service) AllMachines(ctx context.Context, tenant string) bool {
	return s == nil || s.AllowVariables == nil || s.AllowVariables(ctx, tenant)
}

// PrivateMachines is CanAccessMachine's per-machine rule for many IDs at
// once, read through q so it can share the caller's snapshot. Callers
// without AllMachines must not see the returned IDs.
func (s *Service) PrivateMachines(ctx context.Context, q sqlx.QueryerContext, ids []string) (map[string]bool, error) {
	return sandbox.PrivateMachines(ctx, q, ids)
}

func (s *Service) Variables(ctx context.Context, tenant, id string) (Variables, error) {
	if !s.CanManageVariables(ctx, tenant) {
		return Variables{}, ErrVariablesUnavailable
	}
	var label, version, ciphertext string
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(a.label,''),COALESCE(e.version,''),COALESCE(e.ciphertext,'')
 FROM sandbox_instances s LEFT JOIN sandbox_apps a ON `+sameApp+`
 LEFT JOIN sandbox_app_environments e ON e.app_label=a.label AND e.tenant_id=a.tenant_id AND e.is_current
 WHERE s.id=$1 AND `+owner+`=$2`, id, tenant).Scan(&label, &version, &ciphertext)
	if err != nil {
		return Variables{}, err
	}
	out := Variables{Version: version, Variables: []VariableInfo{}}
	if version == "" {
		return out, nil
	}
	env, err := s.openEnvironment(tenant, label, version, ciphertext)
	if err != nil {
		return Variables{}, err
	}
	for _, v := range env {
		info := VariableInfo{Name: v.Name, Secret: v.Secret, ServiceID: v.ServiceID}
		if !v.Secret {
			info.Value = &v.Value
		}
		out.Variables = append(out.Variables, info)
	}
	return out, nil
}

// Called with the app row locked. Save and queue are one transaction. A
// failed deployment leaves the latest edits available for retry while the
// serving release (including replacement replicas) keeps its own snapshot.
func (s *Service) stageEnvironment(ctx context.Context, tx *sqlx.Tx, tenant, label string, p *VariablePatch, cfg *spec, detachOnly bool) error {
	return s.stageReleaseEnvironment(ctx, tx, tenant, label, p, cfg, detachOnly, nil)
}

func (s *Service) stageReleaseEnvironment(ctx context.Context, tx *sqlx.Tx, tenant, label string, p *VariablePatch, cfg *spec, detachOnly bool, proof *pushauth.PushAuthority) error {
	stage := variableStage{Service: s, cfg: cfg, detachOnly: detachOnly, proof: proof}
	return stage.applyVariablePatch(ctx, tx, VariableScope{Tenant: tenant, Label: label}, p)
}

// Keep release-specific capabilities private. They never cross the reference
// extension boundary or become fields on a request.
type variableStage struct {
	*Service
	cfg        *spec
	detachOnly bool
	proof      *pushauth.PushAuthority
}

func (s variableStage) applyVariablePatch(ctx context.Context, tx *sqlx.Tx, scope VariableScope, p *VariablePatch) error {
	tenant, label := scope.Tenant, scope.Label
	cfg, detachOnly, proof := s.cfg, s.detachOnly, s.proof
	if p != nil {
		if err := p.validateWith(&s.VariableReferences); err != nil {
			return err
		}
	}
	var version, ciphertext string
	err := tx.QueryRowContext(ctx, `SELECT version,ciphertext FROM sandbox_app_environments
 WHERE tenant_id=$1 AND app_label=$2 AND is_current`, tenant, label).Scan(&version, &ciphertext)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if (version != "" || p != nil) && !s.VariablesEnabled() {
		return ErrVariablesUnavailable
	}
	if proof != nil {
		if detachOnly || p.changed() || len(cfg.VariableChanges) != 0 || !proof.Variables(tenant, label, version) ||
			(version != "" && !s.CanManagePushVariables(proof, tenant, label, version)) {
			return appservices.ErrForbidden
		}
	} else if (version != "" || p != nil) && !s.CanManageVariables(ctx, tenant) {
		return appservices.ErrForbidden
	}
	if p != nil && p.Version != version {
		return ErrVariablesChanged
	}
	var env environment
	if version != "" {
		env, err = s.openEnvironment(tenant, label, version, ciphertext)
		if err != nil {
			return err
		}
		// An older client must not silently give a new source or replica
		// access to the application's credentials.
		if p == nil && len(env) > 0 {
			return ErrVariablesChanged
		}
		var inUse bool
		if err = tx.GetContext(ctx, &inUse, `SELECT EXISTS(SELECT 1 FROM sandbox_app_environment_services WHERE tenant_id=$1 AND app_label=$2)`, tenant, label); err != nil {
			return err
		}
		if proof == nil && (env.linked() || inUse) && !s.Databases.Can(ctx, tenant, appservices.Use) {
			return appservices.ErrForbidden
		}
		if proof != nil && env.linked() != cfg.Linked {
			return ErrVariablesChanged
		}
	}
	previous := env
	if p.changed() {
		env, cfg.VariableChanges, err = env.apply(p)
		if err != nil {
			return err
		}
		if len(cfg.VariableChanges) > 0 {
			version = uuid.NewString()
			ref := environmentRef(tenant, label, version)
			raw, err := json.Marshal(sealedEnvironment{Binding: ref, Values: env})
			if err != nil {
				return ErrVariablesUnavailable
			}
			sealed, err := s.Cipher.EncryptNewFor(tenant, ref, string(raw))
			if err != nil {
				return ErrVariablesUnavailable
			}
			if _, err = tx.ExecContext(ctx, `UPDATE sandbox_app_environments SET is_current=false
 WHERE tenant_id=$1 AND app_label=$2 AND is_current`, tenant, label); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_environments(tenant_id,app_label,version,ciphertext,is_current)
 VALUES($1,$2,$3,$4,true)`, tenant, label, version, sealed); err != nil {
				return err
			}
		}
	}
	if len(env) > 0 {
		cfg.VariableVersion = version
		cfg.Linked = env.linked()
		for _, m := range cfg.Machines {
			if _, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id)
 VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, m.ID, m.Incarnation, tenant); err != nil {
				return err
			}
		}
	}
	for _, v := range env {
		input := VariableInput{Name: v.Name, ServiceID: v.ServiceID}
		ref, id, ok := input.Reference(&s.VariableReferences)
		if !ok {
			continue
		}
		if ref == nil || ref.Validate(v.Name, id) != nil || !v.Secret {
			return ErrVariables
		}
		if db, ok := ref.(databaseReference); ok {
			db.stage, db.name, db.version = &s, v.Name, version
			if p != nil {
				db.previous = p.Version
			}
			ref = db
		}
		if err = ref.CheckTx(ctx, tx, scope, id); err != nil {
			return err
		}
	}
	if len(cfg.VariableChanges) > 0 {
		if s.Projects.For(tenant) != nil {
			changes := variableChanges(previous, env, cfg.VariableChanges)
			if err := s.Projects.VariablesChanged(ctx, tx, tenant, label, changes); err != nil {
				return err
			}
		}
		return pruneEnvironments(ctx, tx, tenant, label)
	}
	return nil
}

func (env environment) linked() bool {
	return slices.ContainsFunc(env, func(v storedVariable) bool { return v.ServiceID != "" })
}

// Retired and failed release history contains names, never a recoverable copy
// of a rotated secret. A rollback always uses today's reviewed configuration.
func pruneEnvironments(ctx context.Context, tx *sqlx.Tx, tenant, label string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sandbox_app_environments e
 WHERE e.tenant_id=$1 AND e.app_label=$2 AND NOT e.is_current
 AND NOT EXISTS (SELECT 1 FROM sandbox_apps a JOIN sandbox_app_releases r ON r.id=a.active_release
 WHERE a.tenant_id=e.tenant_id AND a.label=e.app_label AND r.app_label=e.app_label AND r.spec->>'variable_version'=e.version)`, tenant, label)
	return err
}

func (s *Service) releaseEnvironment(ctx context.Context, tenant, label, version, release string) (environment, error) {
	if version == "" {
		return nil, nil
	}
	var ciphertext string
	err := s.DB.GetContext(ctx, &ciphertext, `SELECT ciphertext FROM sandbox_app_environments
 WHERE tenant_id=$1 AND app_label=$2 AND version=$3`, tenant, label, version)
	if err != nil {
		return nil, ErrVariablesUnavailable
	}
	env, err := s.openEnvironment(tenant, label, version, ciphertext)
	if err != nil {
		return nil, err
	}
	for i, v := range env {
		if v.ServiceID == "" {
			continue
		}
		ref := appservices.Reference{Tenant: tenant, Label: label, Version: version, Kind: appservices.Kind(v.Name), ID: v.ServiceID}
		if !v.Secret || !toolbox.ValidReleaseID(release) {
			return nil, ErrVariablesUnavailable
		}
		env[i].Value, err = s.Databases.URL(ctx, ref, servicelink.Loopback(release))
		if err != nil {
			return nil, ErrVariablesUnavailable
		}
	}
	return env, nil
}

// DetachServices edits references only while the app is unpublished. Live
// releases always change their configuration via an atomic redeployment.
func (s *Service) DetachServices(ctx context.Context, tenant, id string, patch VariablePatch) error {
	if !s.Databases.Can(ctx, tenant, appservices.Use) {
		return appservices.ErrForbidden
	}
	if patch.validateWith(&s.VariableReferences) != nil || len(patch.Set) != 0 || len(patch.Remove) == 0 || patch.Version == "" {
		return ErrVariables
	}
	tx, err := s.beginWrite(ctx, tenant, id, nil, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var label string
	err = tx.GetContext(ctx, &label, `SELECT a.label FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND NOT a.published AND a.pending_release IS NULL AND a.active_release IS NULL FOR UPDATE OF a`, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChanged
	}
	if err != nil {
		return err
	}
	for _, name := range patch.Remove {
		var linked bool
		if err = tx.GetContext(ctx, &linked, `SELECT EXISTS(SELECT 1 FROM sandbox_app_environment_services
 WHERE tenant_id=$1 AND app_label=$2 AND version=$3 AND kind=$4)`, tenant, label, patch.Version, appservices.Kind(name)); err != nil {
			return err
		}
		if !linked {
			return ErrVariablesChanged
		}
	}
	if err = s.stageEnvironment(ctx, tx, tenant, label, &patch, &spec{}, true); err != nil {
		return err
	}
	return tx.Commit()
}

func variableChanges(previous, current environment, names []string) []projects.VariableChange {
	links := func(env environment) map[string]string {
		out := make(map[string]string)
		for _, v := range env {
			if v.ServiceID != "" {
				out[v.Name] = v.ServiceID
			}
		}
		return out
	}
	before, after := links(previous), links(current)
	var changes []projects.VariableChange
	for _, name := range names {
		if before[name] != "" && before[name] == after[name] {
			continue
		}
		changes = append(changes, projects.VariableChange{Name: name, Removed: before[name], Added: after[name]})
	}
	return changes
}
