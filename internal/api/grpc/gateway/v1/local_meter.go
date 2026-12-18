package v1

import (
	"strconv"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

// localMeterFor never constructs the Cloud meter or its settlement worker.
func (s *Server) localMeterFor() *billingmeter.LocalKeyMeter {
	if s == nil || s.ctx == nil || s.isSharedMode() || enterprise.ManagedGateway() {
		return nil
	}
	s.localKeyOnce.Do(func() {
		db, _ := s.ctx.Value(contextkeys.PrimaryDB).(*sqlx.DB)
		if db != nil {
			s.localKeyMeter = billingmeter.NewLocalKeyMeter(db)
		}
	})
	return s.localKeyMeter
}

// tenantProvenance reports whether a configuration of provenance p belongs
// to the tenant (self-hosted, or BYOK on a shared gateway), as opposed to a
// platform or trial row merged in by the gateway.
func tenantProvenance(p string) bool {
	return p == "" || p == billingmeter.ProvenanceBYOK
}

// modelTrialHeader is the x-evs-model-trial value for a response served on
// the model trial ("remaining=<n>"), or ok false when no free request was
// taken for it.
func modelTrialHeader(n *billingmeter.ModelTrialNote) (string, bool) {
	remaining, ok := n.Remaining()
	if !ok {
		return "", false
	}
	return "remaining=" + strconv.Itoa(remaining), true
}
