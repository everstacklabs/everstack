package serve

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func TestGroupingHTTPBusy(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[0].context(t.Context(), "one")
	p := h.create(t, "one")
	placed := h.place(t, "one", p)
	tx, err := h.store.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SELECT id FROM hosting_projects WHERE tenant_id='one' AND id=$1 FOR UPDATE`, p.ID)
	require.NoError(t, err)
	project := projectRoot + "/" + p.ID
	for _, suffix := range []string{"", "/environments/" + p.ProductionID + "/placements/" + placed.ComponentID} {
		t.Run(suffix, func(t *testing.T) {
			require.Contains(t, h.call(t, ctx, "DELETE", project+suffix, `{"revision":2}`, 409), projects.ErrBusy.Error())
		})
	}
	require.NoError(t, tx.Rollback())
	h.call(t, ctx, "DELETE", project, `{"revision":2}`, 204)
}
