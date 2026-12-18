package apps

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type futureReference struct{ field, kind string }

func (f futureReference) Field() string                                                { return f.field }
func (f futureReference) Kind() string                                                 { return f.kind }
func (futureReference) Validate(string, string) error                                  { return nil }
func (futureReference) CheckTx(context.Context, *sqlx.Tx, VariableScope, string) error { return nil }

func TestTypedVariableReferences(t *testing.T) {
	var refs VariableReferences
	future := futureReference{"future_id", "future"}
	refs.Register(future)
	for _, bad := range []VariableReference{nil, future, futureReference{"service_id", "another"}, futureReference{"other_id", "database"}, futureReference{"value", "another"}, futureReference{"other_id", "future"}} {
		require.Panics(t, func() { refs.Register(bad) })
	}
	id := uuid.NewString()
	secret := true
	db := VariableInput{Name: "DATABASE_URL", Secret: &secret, ServiceID: id}
	require.Equal(t, VariableRef, db.Kind())
	ref, got, ok := db.Reference(&refs)
	require.True(t, ok)
	require.Equal(t, "database", ref.Kind())
	require.Equal(t, "service_id", ref.Field())
	require.Equal(t, id, got)
	require.NoError(t, ref.Validate(db.Name, id))
	require.ErrorIs(t, ref.Validate("OTHER", id), ErrVariables)
	require.ErrorIs(t, ref.Validate(db.Name, "other"), ErrVariables)
	require.ErrorIs(t, ref.CheckTx(t.Context(), nil, VariableScope{}, id), ErrVariablesUnavailable)
	require.Panics(t, func() { refs.Register(futureReference{"late_id", "late"}) })
	value := variable("LITERAL", "", false)
	require.Equal(t, VariableValue, value.Kind())
	_, _, ok = value.Reference(&refs)
	require.False(t, ok)
	patch := VariablePatch{Version: "v", Set: []VariableInput{db, value}, Remove: []string{"OLD"}}
	require.NoError(t, patch.validateWith(&refs))
	raw, err := json.Marshal(patch)
	require.NoError(t, err)
	require.JSONEq(t, `{"version":"v","set":[{"name":"DATABASE_URL","service_id":"`+id+`","value":null,"secret":true},{"name":"LITERAL","value":"","secret":false}],"remove":["OLD"]}`, string(raw))
	patch.Set[0].Value = value.Value
	require.Zero(t, patch.Set[0].Kind())
	require.ErrorIs(t, patch.validateWith(&refs), ErrVariables)
}

func TestRunFreezesReleaseRegistration(t *testing.T) {
	s := &Service{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.Run(ctx)
	require.Panics(t, func() {
		s.SpecKeys.Register("ship", SpecKey{Owner: "late", Validate: func(json.RawMessage, SpecView) error { return nil }})
	})
	require.Panics(t, func() {
		s.ReleaseGuards.Add("late", func(context.Context, *sqlx.Tx, ReleaseCheck) error { return nil })
	})
	require.Panics(t, func() { s.VariableReferences.Register(futureReference{"late_id", "late"}) })
}
