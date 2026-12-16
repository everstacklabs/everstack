package apps

import (
	"context"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
	"github.com/jmoiron/sqlx"
)

type VariableKind int

const (
	VariableValue VariableKind = iota + 1
	VariableRef
)

// Kind is zero for ambiguous input or an omitted value. A pointer to an
// empty string is still a literal value.
func (in VariableInput) Kind() VariableKind {
	switch {
	case in.ServiceID == "" && in.Value != nil:
		return VariableValue
	case in.ServiceID != "" && in.Value == nil:
		return VariableRef
	default:
		return 0
	}
}

type VariableReference interface {
	Kind() string
	Field() string
	Validate(name, id string) error
	CheckTx(ctx context.Context, tx *sqlx.Tx, scope VariableScope, id string) error
}

type VariableScope struct {
	Tenant, Label, Placement, Project, Environment string
}

type VariableReferences struct {
	wiring registry.Wiring
	fields map[string]VariableReference
}

func (r *VariableReferences) Register(ref VariableReference) {
	r.wiring.Register(func() {
		if ref == nil || ref.Kind() == "" || ref.Kind() == "database" || ref.Field() == "" ||
			ref.Field() == "service_id" || ref.Field() == "name" || ref.Field() == "value" || ref.Field() == "secret" || r.fields[ref.Field()] != nil {
			panic("hosting: invalid or duplicate variable reference")
		}
		if r.fields == nil {
			r.fields = make(map[string]VariableReference)
		}
		for _, other := range r.fields {
			if ref.Kind() == other.Kind() {
				panic("hosting: duplicate variable reference kind")
			}
		}
		r.fields[ref.Field()] = ref
	})
}

// The database reference is always available, including in a zero-value
// registry, and cannot be replaced with a less restrictive implementation.
func (r *VariableReferences) lookup(field string) VariableReference {
	if r != nil {
		r.wiring.Freeze()
	}
	if field == "service_id" {
		return databaseReference{}
	}
	if r == nil {
		return nil
	}
	return r.fields[field]
}

// Reference inspects only typed wire fields. A new reference needs a matching
// member here and in the sealed payload before the reader can use it.
func (in VariableInput) Reference(r *VariableReferences) (VariableReference, string, bool) {
	if in.Kind() == VariableRef {
		return r.lookup("service_id"), in.ServiceID, true
	}
	return nil, "", false
}

type databaseReference struct {
	// Only the locked apply path supplies a binding. A decoded request has
	// no database access and cannot manufacture a push proof.
	stage                   *variableStage
	name, version, previous string
}

func (databaseReference) Kind() string  { return "database" }
func (databaseReference) Field() string { return "service_id" }
func (databaseReference) Validate(name, id string) error {
	if !toolbox.ValidReleaseID(id) || appservices.Kind(name) == "" {
		return ErrVariables
	}
	return nil
}

func (d databaseReference) CheckTx(ctx context.Context, tx *sqlx.Tx, scope VariableScope, id string) error {
	if tx == nil || d.stage == nil || d.stage.Service == nil || d.version == "" {
		return ErrVariablesUnavailable
	}
	s := d.stage
	ref := appservices.Reference{Tenant: scope.Tenant, Label: scope.Label, Version: d.version, Kind: appservices.Kind(d.name), ID: id}
	switch {
	case s.proof != nil:
		if !s.Databases.CanPushUse(s.proof, ref) {
			return appservices.ErrForbidden
		}
		return s.Databases.BindPush(ctx, tx, ref, s.Projects, s.proof)
	case s.detachOnly:
		// Unlinking grants no new access. Preserve the other reviewed
		// bindings even when the database is temporarily unavailable.
		var copied bool
		return tx.GetContext(ctx, &copied, `INSERT INTO sandbox_app_environment_services (tenant_id,app_label,version,kind,service_id)
 SELECT tenant_id,app_label,$3,kind,service_id FROM sandbox_app_environment_services
 WHERE tenant_id=$1 AND app_label=$2 AND version=$6 AND kind=$4 AND service_id=$5 RETURNING true`,
			scope.Tenant, scope.Label, d.version, ref.Kind, id, d.previous)
	default:
		return s.Databases.Bind(ctx, tx, ref, len(s.cfg.VariableChanges) > 0, s.Projects)
	}
}
