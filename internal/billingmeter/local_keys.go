package billingmeter

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// LocalKeyMeter accounts for self-hosted BYOK inference in the gateway DB. It
// never debits a wallet or contacts the Cloud billing or license service. Key
// row locks serialize budget edits, admission and settlement across replicas.
// A durable estimate stays reserved until settlement, including across process
// restarts. An unknown outcome never silently gives that budget back.
type LocalKeyMeter struct {
	db  *sqlx.DB
	now func() time.Time
}

func NewLocalKeyMeter(db *sqlx.DB) *LocalKeyMeter {
	return &LocalKeyMeter{db: db, now: func() time.Time { return time.Now().UTC() }}
}
func (m *LocalKeyMeter) Active() bool                                        { return m != nil && m.db != nil }
func (*LocalKeyMeter) Markup() float64                                       { return 1 }
func (*LocalKeyMeter) CountUsage(string, UsageDelta)                         {} // Displayed from the local attempt ledger.
func (*LocalKeyMeter) ShadowAdmit(AdmissionRequest)                          {} // No platform wallet admission.
func (*LocalKeyMeter) AdmitSpend(context.Context, SpendAttempt) PendingSpend { return PendingSpend{} }
func (*LocalKeyMeter) ReleaseSpend(PendingSpend)                             {} // Settlement replaces the durable reservation.
// RecordFailedAttempts ensures completed failures replace their reservations
// even when the caller does not label retry or race attempts.
func (*LocalKeyMeter) RecordFailedAttempts() bool { return true }
func (*LocalKeyMeter) ResolveOrg(ctx context.Context) (string, bool, error) {
	tenant := contextkeys.GetTenantID(ctx)
	return tenant, tenant != "", nil
}

// LocalKeyLimits is also the command/event representation. Nil preserves a
// window and zero removes its cap. No remote subscription is required.
type LocalKeyLimits struct {
	DailyMicros   *int64 `json:"daily_micros,omitempty"`
	MonthlyMicros *int64 `json:"monthly_micros,omitempty"`
}

func (l *LocalKeyLimits) Validate() error {
	if l == nil {
		return nil
	}
	if l.DailyMicros == nil && l.MonthlyMicros == nil {
		return errors.New("at least one spend window is required")
	}
	for _, amount := range []*int64{l.DailyMicros, l.MonthlyMicros} {
		if amount != nil && (*amount < 0 || (*amount > 0 && *amount < 1_000_000) || *amount > 100_000_000_000) {
			return errors.New("spend limit must be zero to remove it, or between 1 and 100000 USD")
		}
	}
	return nil
}

// UpdateLocalKeyLimits requires the caller to hold the key's row lock and to
// have verified its owner. The latest policy is authoritative, not a projection
// to truncate when rebuilding api_keys from events.
func UpdateLocalKeyLimits(ctx context.Context, tx *sqlx.Tx, tenant, key string, limits *LocalKeyLimits, at time.Time) error {
	if limits == nil {
		return nil
	}
	if err := limits.Validate(); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO api_key_local_spend_limits (tenant_id,api_key_id,daily_micros,monthly_micros,updated_at)
      VALUES ($1,$2,COALESCE($3,0),COALESCE($4,0),$5)
      ON CONFLICT (tenant_id,api_key_id) DO UPDATE SET daily_micros=COALESCE($3,api_key_local_spend_limits.daily_micros),
        monthly_micros=COALESCE($4,api_key_local_spend_limits.monthly_micros),updated_at=$5
      WHERE api_key_local_spend_limits.updated_at <= $5`, tenant, key, limits.DailyMicros, limits.MonthlyMicros, at)
	return err
}

func lockLocalKey(ctx context.Context, tx *sqlx.Tx, tenant, key string, active bool) error {
	query := `SELECT id::text FROM api_keys WHERE id::text=$1 AND COALESCE(NULLIF(instance_id,''),org_id)=$2`
	if active {
		query += ` AND NOT COALESCE(revoked,FALSE)`
	}
	var id string
	return tx.GetContext(ctx, &id, query+` FOR UPDATE`, key, tenant)
}
func (m *LocalKeyMeter) AcquireSpend(ctx context.Context, a SpendAttempt) (PendingSpend, error) {
	if !m.Active() || a.APIKeyID == "" {
		return PendingSpend{}, nil
	}
	if a.OrgID == "" {
		return PendingSpend{}, spendUnavailable()
	}
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		return PendingSpend{}, spendUnavailable()
	}
	defer tx.Rollback()
	if err = lockLocalKey(ctx, tx, a.OrgID, a.APIKeyID, true); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PendingSpend{}, connect.NewError(connect.CodePermissionDenied, errors.New("API key is no longer active in this tenant"))
		}
		return PendingSpend{}, spendUnavailable()
	}
	var limits struct {
		Daily   int64 `db:"daily_micros"`
		Monthly int64 `db:"monthly_micros"`
	}
	err = tx.GetContext(ctx, &limits, `SELECT daily_micros,monthly_micros FROM api_key_local_spend_limits WHERE tenant_id=$1 AND api_key_id=$2`, a.OrgID, a.APIKeyID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PendingSpend{}, spendUnavailable()
	}
	now := m.now()
	day, month := spendPeriodStarts(now)
	if limits.Daily > 0 || limits.Monthly > 0 {
		var used struct {
			Day   int64 `db:"day"`
			Month int64 `db:"month"`
		}
		err = tx.GetContext(ctx, &used, `SELECT
          COALESCE(SUM(spent_micros+pending_micros) FILTER(WHERE day=$3::date),0)::BIGINT AS day,
          COALESCE(SUM(spent_micros+pending_micros),0)::BIGINT AS month
          FROM api_key_local_spend_daily WHERE tenant_id=$1 AND api_key_id=$2 AND day >= $4::date AND day <= $3::date`, a.OrgID, a.APIKeyID, day.Format(time.DateOnly), month.Format(time.DateOnly))
		if err != nil {
			return PendingSpend{}, spendUnavailable()
		}
		for _, window := range []struct {
			period      string
			limit, used int64
		}{{"daily", limits.Daily, used.Day}, {"monthly", limits.Monthly, used.Month}} {
			if window.limit > 0 && window.used >= window.limit {
				return PendingSpend{}, SpendV2LimitError(SpendV2Limit{APIKeyID: a.APIKeyID, Period: window.period, LimitMicros: window.limit}, now)
			}
		}
		if a.Unpriced {
			return PendingSpend{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("this operation has no spend estimate; use priced chat, Responses, or embeddings with a spend-limited API key"))
		}
	}
	if a.AttemptID != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO api_key_local_spend_attempts(id,tenant_id,api_key_id,started_at,reserved_micros,unpriced) VALUES($1,$2,$3,$4,$5,$6)`, a.AttemptID, a.OrgID, a.APIKeyID, now, max(0, a.EstimateMicros), a.Unpriced)
		if err != nil {
			return PendingSpend{}, spendUnavailable()
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO api_key_local_spend_daily (tenant_id,api_key_id,day,pending_micros,attempts,unpriced_attempts)
          VALUES($1,$2,$3::date,$4,1,$5)
          ON CONFLICT(tenant_id,api_key_id,day) DO UPDATE SET pending_micros=api_key_local_spend_daily.pending_micros+$4,
            attempts=api_key_local_spend_daily.attempts+1,unpriced_attempts=api_key_local_spend_daily.unpriced_attempts+$5`, a.OrgID, a.APIKeyID, day.Format(time.DateOnly), max(0, a.EstimateMicros), boolCount(a.Unpriced))
		if err != nil {
			return PendingSpend{}, spendUnavailable()
		}
	}
	if err = tx.Commit(); err != nil {
		return PendingSpend{}, spendUnavailable()
	}
	return PendingSpend{}, nil
}

// Settle is idempotent and detached from client cancellation. If persistence
// fails, the reservation survives conservatively; no budget is released merely
// because the provider returned. Actual cost can exceed its estimate, so this
// is an admission cutoff and not a guaranteed maximum provider invoice.
func (m *LocalKeyMeter) Settle(ctx context.Context, u SettleUnit) {
	if !m.Active() || u.Attempt == nil || u.Attempt.APIKeyID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := m.settle(ctx, u); err != nil {
		logger.WithFields("api_key_id", u.Attempt.APIKeyID, "attempt_id", u.ID, "error", err.Error()).Error("local API key usage settlement failed; reservation retained")
	}
}
func (m *LocalKeyMeter) settle(ctx context.Context, u SettleUnit) error {
	if u.Attempt == nil || u.Attempt.APIKeyID == "" {
		return nil
	}
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockLocalKey(ctx, tx, u.OrgID, u.Attempt.APIKeyID, false); err != nil {
		return err
	}
	cost := int64(0)
	if u.Attempt.EstCostMicros != nil {
		cost = max(0, *u.Attempt.EstCostMicros)
	}
	var hold struct {
		Reserved int64     `db:"reserved_micros"`
		Unpriced bool      `db:"unpriced"`
		Started  time.Time `db:"started_at"`
	}
	err = tx.GetContext(ctx, &hold, `SELECT reserved_micros,unpriced,started_at FROM api_key_local_spend_attempts WHERE id=$1 AND tenant_id=$2 AND api_key_id=$3 AND cost_micros IS NULL`, u.ID, u.OrgID, u.Attempt.APIKeyID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} // Already settled or never admitted.
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE api_key_local_spend_attempts SET cost_micros=$4,input_tokens=$5,output_tokens=$6,unpriced=$7,settled_at=$8
      WHERE id=$1 AND tenant_id=$2 AND api_key_id=$3 AND cost_micros IS NULL`, u.ID, u.OrgID, u.Attempt.APIKeyID, cost, max(0, u.Attempt.InputTokens), max(0, u.Attempt.OutputTokens), u.Attempt.Unpriced, m.now())
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE api_key_local_spend_daily SET spent_micros=spent_micros+$4,pending_micros=pending_micros-$5,
      input_tokens=input_tokens+$6,output_tokens=output_tokens+$7,unpriced_attempts=unpriced_attempts+$8
      WHERE tenant_id=$1 AND api_key_id=$2 AND day=$3::date`, u.OrgID, u.Attempt.APIKeyID, hold.Started.UTC().Format(time.DateOnly), cost, hold.Reserved, max(0, u.Attempt.InputTokens), max(0, u.Attempt.OutputTokens), boolCount(u.Attempt.Unpriced)-boolCount(hold.Unpriced))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errors.New("missing local key spend counter; reservation retained")
	}
	return tx.Commit()
}

func boolCount(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

type LocalKeyWindow struct {
	SpentMicros      int64
	PendingMicros    int64
	InputTokens      int64
	OutputTokens     int64
	Attempts         int64
	UnpricedAttempts int64
}
type LocalKeySpend struct {
	DailyMicros   int64
	MonthlyMicros int64
	Today, Month  LocalKeyWindow
}

func (m *LocalKeyMeter) ReadSpend(ctx context.Context, tenant string, keys []string) (map[string]LocalKeySpend, error) {
	out := make(map[string]LocalKeySpend, len(keys))
	if !m.Active() || tenant == "" {
		return nil, fmt.Errorf("local API key spend store unavailable")
	}
	if len(keys) == 0 {
		return out, nil
	}
	var limits []struct {
		Key     string `db:"api_key_id"`
		Daily   int64  `db:"daily_micros"`
		Monthly int64  `db:"monthly_micros"`
	}
	if err := m.db.SelectContext(ctx, &limits, `SELECT api_key_id,daily_micros,monthly_micros FROM api_key_local_spend_limits WHERE tenant_id=$1 AND api_key_id=ANY($2)`, tenant, pq.Array(keys)); err != nil {
		return nil, err
	}
	for _, l := range limits {
		out[l.Key] = LocalKeySpend{DailyMicros: l.Daily, MonthlyMicros: l.Monthly}
	}
	// Two grouped windows in one query; cost and pending estimates stay separate
	// in the UI, although admission counts both.
	now := m.now()
	day, month := spendPeriodStarts(now)
	var rows []struct {
		Key      string `db:"api_key_id"`
		Window   string `db:"window"`
		Cost     int64  `db:"cost"`
		Pending  int64  `db:"pending"`
		Input    int64  `db:"input"`
		Output   int64  `db:"output"`
		Attempts int64  `db:"attempts"`
		Unpriced int64  `db:"unpriced"`
	}
	err := m.db.SelectContext(ctx, &rows, `SELECT a.api_key_id,w.name AS window,
      SUM(a.spent_micros)::BIGINT AS cost,SUM(a.pending_micros)::BIGINT AS pending,
      SUM(a.input_tokens)::BIGINT AS input,SUM(a.output_tokens)::BIGINT AS output,
      SUM(a.attempts)::BIGINT AS attempts,SUM(a.unpriced_attempts)::BIGINT AS unpriced
      FROM api_key_local_spend_daily a
      CROSS JOIN (VALUES ('today',$3::date),('month',$4::date)) w(name,start_at)
      WHERE a.tenant_id=$1 AND a.api_key_id=ANY($2) AND a.day>=w.start_at AND a.day<=$3::date
      GROUP BY a.api_key_id,w.name`, tenant, pq.Array(keys), day.Format(time.DateOnly), month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		v := out[r.Key]
		w := LocalKeyWindow{SpentMicros: r.Cost, PendingMicros: r.Pending, InputTokens: r.Input, OutputTokens: r.Output, Attempts: r.Attempts, UnpricedAttempts: r.Unpriced}
		if r.Window == "today" {
			v.Today = w
		} else {
			v.Month = w
		}
		out[r.Key] = v
	}
	return out, nil
}
