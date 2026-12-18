package billingmeter

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// Modality metric_type values, pinned so the ledger vocabulary cannot drift
// across call sites.
const (
	MetricChat        = "chat"
	MetricEmbeddings  = "embeddings"
	MetricResponses   = "responses"
	MetricImage       = "image"
	MetricAudioInput  = "audio_input"
	MetricAudioOutput = "audio_output"
	MetricModeration  = "moderation"
	MetricRerank      = "rerank"
)

// Provenance of the key that served a settle unit. Only platform provenance is
// ever metered; it is derived from ownership (a provider configuration with
// organization_id IS NULL on a shared gateway), never from a key's label.
const (
	ProvenancePlatform = "platform"
	ProvenanceBYOK     = "byok"
)

// SettleUnit is one provider attempt's wallet debit, captured by value at
// dispatch. Everything is plain data so no request state outlives the request
// through the settle queue or the outbox.
type SettleUnit struct {
	// ID is the settle unit id minted at dispatch; the idempotency key is
	// "inference:" + ID.
	ID string
	// OrgID is the billable organization (resolved from the request tenant).
	OrgID string
	// Modality is the metric_type (MetricChat, MetricEmbeddings, ...).
	Modality string
	// Micros is the wallet charge in micro-dollars, already marked up.
	Micros int64
	// At is the time the attempt completed; it selects the ledger period.
	At time.Time
	// Metadata is stored on the ledger row: correlation id, provider, model,
	// key id, provenance, internal flag. Keys are strings and values are JSON
	// scalars.
	Metadata map[string]any
	// Attempt is the unit's billed-attempt record (billing.inference_attempts).
	// With it, a unit is written even when it charges nothing (a BYOK
	// attempt, a platform retry), and its role and provenance decide whether
	// Micros may be debited at all. Nil for legacy callers.
	Attempt *AttemptRecord
}

// A UUID has one representation in inference_attempts. Use the same key in
// the ledger and outbox, while preserving opaque legacy request IDs.
func (u SettleUnit) unitID() string {
	id := strings.TrimSpace(u.ID)
	if parsed, err := uuid.Parse(id); err == nil {
		return parsed.String()
	}
	return id
}

// IdempotencyKey is the ledger key for this settle unit.
func (u SettleUnit) IdempotencyKey() string {
	return "inference:" + u.unitID()
}

// Metadata keys written on every inference debit row. Downstream tooling
// (the byok-correction job, attribution in S11) reads these.
const (
	MetaCorrelationID = "correlation_id"
	MetaProvider      = "provider"
	MetaModel         = "model"
	MetaKeyID         = "key_id"
	MetaProvenance    = "provenance"
	MetaInternal      = "internal"
	MetaInternalKind  = "internal_kind"
	MetaCatalogUSD    = "catalog_usd"
	MetaPricing       = "pricing"
	MetaMarkup        = "markup"
	// MetaUsageEstimated is true when the provider reported no usage and
	// the unit was settled on the gateway's character estimate.
	MetaUsageEstimated = "usage_estimated"
	// MetaAdmissionEstimate is the G1 admission estimate in micros (the
	// reservation S5 would have placed), so the estimator's error can be
	// measured per ledger row against amount_micros.
	MetaAdmissionEstimate = "admission_estimate_micros"
	// MetaAbortedInThinking is true when the stream broke off while the
	// provider still held reasoning it had not emitted (an Anthropic
	// thinking block mid-generation). The estimate includes that reasoning.
	MetaAbortedInThinking = "aborted_in_thinking"
)

// MetaAPIKeyID is the gateway API key the request authenticated with
// (api_keys.id), written on every inference debit row that has one. MetaKeyID
// is the upstream provider key; the two are never the same thing.
const MetaAPIKeyID = "api_key_id"

// QuoteMicros applies markup to the unrounded decimal price, then rounds
// once, half up. A valid sub-micro price may round to zero. An out-of-range
// amount is not a zero-price quote and must never wrap into a credit.
func QuoteMicros(usd decimal.Decimal, markup float64) (int64, bool) {
	if usd.IsNegative() || markup <= 0 || math.IsNaN(markup) || math.IsInf(markup, 0) {
		return 0, false
	}
	if markup != 1 {
		usd = usd.Mul(decimal.NewFromFloat(markup))
	}
	micros := usd.Shift(6).Round(0)
	if micros.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, false
	}
	return micros.IntPart(), true
}

// MicrosFor is the compatibility path for a USD value supplied as a float.
// New catalog settlements pass the original decimal quote to QuoteMicros.
func MicrosFor(catalogUSD, markup float64) int64 {
	if catalogUSD <= 0 || math.IsNaN(catalogUSD) || math.IsInf(catalogUSD, 0) {
		return 0
	}
	if markup <= 0 {
		markup = 1
	}
	amount, _ := QuoteMicros(decimal.NewFromFloat(catalogUSD), markup)
	return amount
}

// ListPriceMicros converts a catalog USD cost into micro-dollars at list
// price, with no markup: the estimate of what a customer's own provider key
// (BYOK) was billed. Markup is Everstack's rate card and the customer's
// provider does not charge it (docs/design/spend-limits-v2.md 4.1).
func ListPriceMicros(catalogUSD float64) int64 {
	return MicrosFor(catalogUSD, 1)
}

// Attempt roles.
const (
	// RoleServed is an attempt whose result was returned to the caller.
	RoleServed = "served"
	// RoleRaceLoser is a leg of a customer-enabled parallel race that did not
	// win.
	RoleRaceLoser = "race_loser"
	// RoleFailedFallback is an attempt of a customer-enabled fallback chain
	// that failed, after which the next target was tried.
	RoleFailedFallback = "failed_fallback"
	// RoleRetry is a repeat of the same target the customer's routing asked
	// for.
	RoleRetry = "retry"
	// RolePlatformRetry is a repeat the platform made for its own reasons
	// (another platform key after a key-level failure). Never charged.
	RolePlatformRetry = "platform_retry"
	// RoleInterrupted is an attempt that broke off (a stream that failed
	// part way) with nothing configured to take over. Charged for the
	// tokens it generated.
	RoleInterrupted = "interrupted"
)

// RoleCharged reports whether an attempt in role is chargeable at all. The
// provenance (platform only) and the token count still apply.
func RoleCharged(role string) bool {
	switch role {
	case RoleServed, RoleRaceLoser, RoleFailedFallback, RoleRetry, RoleInterrupted:
		return true
	default:
		return false
	}
}

// ValidRole reports whether role is one of the recorded roles.
func ValidRole(role string) bool {
	return RoleCharged(role) || role == RolePlatformRetry
}

// AttemptPricing is the immutable list-price basis for a settled attempt.
// The only customer charge is the separately recorded ledger amount. The
// one-hour count is a subset of writes and all cache tokens are in input.
type AttemptPricing struct {
	RequestedModel     string  `json:"requested_model"`
	PricedModel        string  `json:"priced_model,omitempty"`
	RateVersion        string  `json:"rate_version,omitempty"`
	CatalogUSD         float64 `json:"catalog_usd,omitempty"`
	CatalogUSDDecimal  string  `json:"catalog_usd_decimal,omitempty"`
	Markup             float64 `json:"markup,omitempty"`
	CacheReadTokens    int     `json:"cache_read_tokens"`
	CacheWriteTokens   int     `json:"cache_write_tokens"`
	CacheWrite1hTokens int     `json:"cache_write_1h_tokens"`
}

// AttemptRecord is the display record of one provider attempt, captured by
// value at settle time. It travels with its SettleUnit through the settle
// queue and the outbox.
type AttemptRecord struct {
	RequestID    string `json:"request_id"`
	Role         string `json:"role"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Provenance   string `json:"provenance"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Estimated    bool   `json:"estimated"`
	Internal     bool   `json:"internal"`
	// APIKeyID is the gateway API key (api_keys.id) the request
	// authenticated with; empty when it used none (session, agent trigger,
	// internal call). Not the provider key, which is MetaKeyID.
	APIKeyID string `json:"api_key_id,omitempty"`
	// EstCostMicros is a BYOK attempt's cost at catalog list price, with no
	// markup (docs/design/spend-limits-v2.md 4.1). Nil on platform attempts,
	// whose cost is the charged amount, so the two are never summed twice.
	// Zero when the model is unpriced or the attempt generated nothing.
	EstCostMicros *int64          `json:"est_cost_micros,omitempty"`
	Pricing       *AttemptPricing `json:"pricing,omitempty"`
	// Unpriced marks reported usage for which no reliable cost is known.
	Unpriced bool `json:"unpriced,omitempty"`
	// Retain this across outbox retries so a replay replaces the budget
	// estimate in the same statement that persists the actual amount.
	SpendReserved bool `json:"spend_reserved,omitempty"`
}

// UsageDelta is one organization's pending increment.
type UsageDelta struct {
	Requests     int64
	InputTokens  int64
	OutputTokens int64
}

// AdmissionRequest is one shadow admission the provider middleware hands the
// meter at dispatch. Plain data, captured by value.
type AdmissionRequest struct {
	Surface    string
	OrgID      string
	ResolveErr error
	Provider   string
	// Model is the requested model (logged); ModelLabel is the bounded
	// metric label (the catalog name, or the resource kind for compute).
	// Empty ModelLabel falls back to Model.
	Model      string
	ModelLabel string
	Modality   string
	KeyID      string
	SettleUnit string
	// CorrelationID ties the shadow decision to the request's trace.
	CorrelationID  string
	EstimateMicros int64
	FreeAllowed    bool
	Internal       bool
	Inflight       int
	InflightCap    int
}

// SpendAttempt is one dispatched attempt as the v2 evaluator sees it.
type SpendAttempt struct {
	// AttemptID identifies a provider attempt for durable reservations.
	// Empty for an optional capability's admission-only check.
	AttemptID string
	// Unpriced indicates a model without a trustworthy cost estimate.
	Unpriced bool
	OrgID    string
	// APIKeyID is the verified gateway API key id; "" when none.
	APIKeyID string
	// EstimateMicros is the attempt's estimated cost: list price on BYOK,
	// the marked-up charge on a platform key (what each settles as).
	EstimateMicros int64
	// Internal calls bypass organization limits, but not inherited key budgets.
	Internal bool
}

// PendingSpend is what AdmitSpend added to P; ReleaseSpend removes it. The
// zero value releases nothing.
type PendingSpend struct {
	org, key    string
	micros      int64
	reservation string
}

// SpendV2Limit is one v2 limit row.
type SpendV2Limit struct {
	ID          string `json:"id"`
	APIKeyID    string `json:"api_key_id"` // "" on an organization row
	Period      string `json:"period"`
	LimitMicros int64  `json:"limit_micros"`
}

// Scope is the limit's scope label.
func (l SpendV2Limit) Scope() string {
	if l.APIKeyID != "" {
		return SpendScopeAPIKey
	}
	return SpendScopeOrganization
}

func spendUnavailable() error {
	return connect.NewError(connect.CodeUnavailable, errors.New("spend limits could not be checked; retry shortly"))
}

// ReasonSpendLimitExceeded is the machine-readable refusal reason.
const ReasonSpendLimitExceeded = "spend_limit_exceeded"

// Scope and basis labels of billing_spend_limit_evaluated_total.
const (
	SpendScopeNone           = "none"
	SpendScopeOrganization   = "organization"
	SpendScopeAPIKey         = "api_key"
	SpendBasisPlatformCredit = "platform_credit"
	SpendBasisAllInference   = "all_inference"
)

func spendPeriodStarts(now time.Time) (day, month time.Time) {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC),
		time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// SpendLimitExceededError is the refusal a customer sees when a spend limit
// is enforced. Its message names the limit, the period and when it resets,
// and nothing internal.
type SpendLimitExceededError struct {
	Scope       string
	Basis       string
	Period      string
	LimitMicros int64
	ResetsAt    time.Time
}

func (e *SpendLimitExceededError) Error() string {
	amount := fmt.Sprintf("$%d.%02d", e.LimitMicros/1_000_000, (e.LimitMicros%1_000_000)/10_000)
	if e.Basis == SpendBasisAllInference {
		subject := "Your organization"
		if e.Scope == SpendScopeAPIKey {
			subject = "This API key"
		}
		return fmt.Sprintf("%s has reached its %s inference spend limit of %s. New inference requests resume at %s, or when an owner or admin raises the limit.", subject, e.Period, amount, e.ResetsAt.UTC().Format(time.RFC3339))
	}
	period := "monthly"
	if e.Period == "daily" {
		period = "daily"
	}
	return fmt.Sprintf("Your organization has reached its %s spend limit of %s. "+
		"Requests that use Everstack credit resume when the limit resets at 00:00 UTC on %s. "+
		"To change the limit, contact support@everstack.ai.",
		period, amount, e.ResetsAt.UTC().Format("2 January 2006"))
}

// Reason is the machine-readable refusal reason.
func (e *SpendLimitExceededError) Reason() string { return ReasonSpendLimitExceeded }

// HTTPStatusCode is 402: the refusal is not retried or failed over
// (retrypolicy reads this), and matches the self-hosted REST spend refusal.
func (e *SpendLimitExceededError) HTTPStatusCode() int { return http.StatusPaymentRequired }

// SpendV2LimitError preserves the existing non-retryable 402 quota contract and
// names the key or organization scope, without revealing credentials.
func SpendV2LimitError(l SpendV2Limit, now time.Time) error {
	day, month := spendPeriodStarts(now)
	resets := month.AddDate(0, 1, 0)
	if l.Period == "daily" {
		resets = day.AddDate(0, 0, 1)
	}
	e := connect.NewError(connect.CodeResourceExhausted, &SpendLimitExceededError{Scope: l.Scope(), Basis: SpendBasisAllInference, Period: l.Period, LimitMicros: l.LimitMicros, ResetsAt: resets})
	if d, err := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: ReasonSpendLimitExceeded, Domain: "everstack.ai", Metadata: map[string]string{"scope": l.Scope(), "basis": SpendBasisAllInference, "period": l.Period, "resets_at": resets.Format(time.RFC3339), "limit_micros": strconv.FormatInt(l.LimitMicros, 10)}}); err == nil {
		e.AddDetail(d)
	}
	return e
}

// ProvenanceTrial marks a provider built on the model trial's row.
const ProvenanceTrial = "trial"

// Model trial refusal reasons, the code a /v1 caller reads in error.code and
// a Connect caller in ErrorInfo.reason (docs/design/free-trial-onboarding.md
// 3.6).
const (
	ReasonModelTrialExhausted        = "model_trial_exhausted"
	ReasonModelTrialExpired          = "model_trial_expired"
	ReasonModelTrialPaused           = "model_trial_paused"
	ReasonModelTrialRateLimited      = "model_trial_rate_limited"
	ReasonModelTrialTextOnly         = "model_trial_text_only"
	ReasonModelTrialToolsUnsupported = "model_trial_tools_unsupported"
	ReasonModelTrialInputTooLarge    = "model_trial_input_too_large"
	ReasonModelTrialModelUnsupported = "model_trial_model_unsupported"
	ReasonModelTrialNotEligible      = "model_trial_not_eligible"
)

// ErrModelTrialRefused matches any ModelTrialRefusedError via errors.Is.
var ErrModelTrialRefused = errors.New("model trial refused")

// ModelTrialRefusedError is a terminal refusal of a free request: it is never
// retried and never fails over to the fallback plan (gw.IsNonRetriableError
// and retrypolicy recognise it through ModelTrialRefusal), because a retry or
// a fallback target would either be refused again or be served on a key the
// caller did not choose. Message is customer copy: no internal ids.
type ModelTrialRefusedError struct {
	Reason  string
	Message string
	// RetryAfter is set for ReasonModelTrialRateLimited.
	RetryAfter time.Duration
}

func (e *ModelTrialRefusedError) Error() string {
	if e.Message == "" {
		return e.Reason
	}
	return e.Message
}

// ModelTrialRefusal names the refusal; its presence is what makes the error
// terminal to the retry and fallback logic.
func (e *ModelTrialRefusedError) ModelTrialRefusal() string { return e.Reason }

// HTTPStatusCode is 429 for the per-organization interval (an SDK retry
// after Retry-After is the desired outcome) and 402 for every other refusal
// (OpenAI SDKs do not retry 402).
func (e *ModelTrialRefusedError) HTTPStatusCode() int {
	if e.Reason == ReasonModelTrialRateLimited {
		return http.StatusTooManyRequests
	}
	return http.StatusPaymentRequired
}

// RetryAfterSeconds is the Retry-After value for a rate-limited refusal,
// rounded up, at least 1.
func (e *ModelTrialRefusedError) RetryAfterSeconds() int {
	s := int((e.RetryAfter + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

// Is lets errors.Is(err, ErrModelTrialRefused) match.
func (e *ModelTrialRefusedError) Is(target error) bool { return target == ErrModelTrialRefused }

// AsModelTrialRefusal finds a model trial refusal in err's chain.
func AsModelTrialRefusal(err error) (*ModelTrialRefusedError, bool) {
	var e *ModelTrialRefusedError
	if errors.As(err, &e) && e != nil {
		return e, true
	}
	return nil, false
}

// ModelTrialConnectError renders a model trial refusal in err's chain as a
// Connect ResourceExhausted error carrying the reason as a
// google.rpc.ErrorInfo detail, the shape that survives the gRPC hop to
// grpc-gateway, where middleware.SpendLimitStatus answers /v1 with 402 (or
// 429 with Retry-After for the interval). ok is false when err holds no
// refusal.
func ModelTrialConnectError(err error) (*connect.Error, bool) {
	e, ok := AsModelTrialRefusal(err)
	if !ok {
		return nil, false
	}
	cErr := connect.NewError(connect.CodeResourceExhausted, e)
	meta := map[string]string{}
	if e.Reason == ReasonModelTrialRateLimited {
		meta["retry_after_seconds"] = strconv.Itoa(e.RetryAfterSeconds())
	}
	if detail, derr := connect.NewErrorDetail(&errdetails.ErrorInfo{
		Reason: e.Reason, Domain: "everstack.ai", Metadata: meta,
	}); derr == nil {
		cErr.AddDetail(detail)
	}
	return cErr, true
}

// ModelTrialNote carries the organization's remaining free requests from the
// trial gate, deep in the provider stack, up to the handler that sets the
// x-evs-model-trial response header.
type ModelTrialNote struct {
	mu        sync.Mutex
	remaining int
	set       bool
}

type modelTrialNoteKey struct{}

// WithModelTrialNote returns ctx carrying a fresh note, and the note.
func WithModelTrialNote(ctx context.Context) (context.Context, *ModelTrialNote) {
	n := &ModelTrialNote{}
	return context.WithValue(ctx, modelTrialNoteKey{}, n), n
}

// NoteModelTrialRemaining records the remaining count on ctx's note, if any.
func NoteModelTrialRemaining(ctx context.Context, remaining int) {
	n, _ := ctx.Value(modelTrialNoteKey{}).(*ModelTrialNote)
	if n == nil {
		return
	}
	n.mu.Lock()
	n.remaining, n.set = remaining, true
	n.mu.Unlock()
}

// Remaining reports the last remaining count noted, if a free request was
// taken for this request.
func (n *ModelTrialNote) Remaining() (int, bool) {
	if n == nil {
		return 0, false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.remaining, n.set
}

// ResolveOrg maps a request tenant id to its billable organization id. The tenant
// is either an organization itself or a managed instance whose owning org lives
// in everstack.managed_instances. Returns ("", false) when the tenant maps to no
// org (usage is then not billed). Mirrors the billing service's resolver so both
// sides bill the same organization.
func ResolveOrg(ctx context.Context, db *sqlx.DB, tenantID string) (string, bool, error) {
	tenantID = strings.TrimSpace(tenantID)
	if db == nil || tenantID == "" {
		return "", false, nil
	}
	var orgID string
	err := db.GetContext(ctx, &orgID, `SELECT id::text FROM everstack.organizations WHERE id::text = $1`, tenantID)
	if err == nil {
		return orgID, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	err = db.GetContext(ctx, &orgID, `SELECT organization_id::text FROM everstack.managed_instances WHERE id::text = $1`, tenantID)
	if err == nil {
		return orgID, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return "", false, err
}

var spendLimitEnforced atomic.Bool

// SetSpendLimitEnforcement switches Cloud organization spend limits between shadow
// (false, the default) and enforce (true).
func SetSpendLimitEnforcement(enforce bool) { spendLimitEnforced.Store(enforce) }

// SpendLimitEnforced reports whether Cloud organization spend limits refuse
// requests. Customer-set per-key blocking budgets always enforce.
func SpendLimitEnforced() bool { return spendLimitEnforced.Load() }

// ParseSpendLimitEnforcement reads EVS_SPEND_LIMIT_ENFORCEMENT: "" or
// "shadow" is shadow, "enforce" is enforce. Any other value is an error and
// reads as shadow, so a typo never starts refusing customers.
func ParseSpendLimitEnforcement(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "shadow":
		return false, nil
	case "enforce":
		return true, nil
	default:
		return false, fmt.Errorf("EVS_SPEND_LIMIT_ENFORCEMENT must be shadow or enforce, got %q", s)
	}
}

// HandOff transfers this reservation to the settlement queue or the race
// coordinator. Until the attempt commits, other gateways still see its hold.
func (p *PendingSpend) HandOff() bool {
	if p.reservation == "" {
		return false
	}
	p.reservation = ""
	return true
}

// SpendLimit is one block-action limit and what was spent against it in
// its current period.
type SpendLimit struct {
	Period      string // daily | monthly
	LimitMicros int64
	SpentMicros int64
}

// SpendLimitError builds the refusal for a limit that is over at now, as a
// Connect ResourceExhausted error (the self-hosted spend refusal's code; never
// a code the dashboard reads as a lost session).
func SpendLimitError(l SpendLimit, now time.Time) error {
	day, month := spendPeriodStarts(now)
	resets := month.AddDate(0, 1, 0)
	if l.Period == "daily" {
		resets = day.AddDate(0, 0, 1)
	}
	cErr := connect.NewError(connect.CodeResourceExhausted, &SpendLimitExceededError{
		Period: l.Period, LimitMicros: l.LimitMicros, ResetsAt: resets,
	})
	// The reason as a google.rpc.ErrorInfo detail is what survives the gRPC
	// hop to grpc-gateway: the HTTP layer (middleware.SpendLimitStatus)
	// reads it to answer 402 instead of the 429 ResourceExhausted maps to.
	if detail, err := connect.NewErrorDetail(&errdetails.ErrorInfo{
		Reason: ReasonSpendLimitExceeded,
		Domain: "everstack.ai",
		Metadata: map[string]string{
			"period":       l.Period,
			"limit_micros": strconv.FormatInt(l.LimitMicros, 10),
		},
	}); err == nil {
		cErr.AddDetail(detail)
	}
	return cErr
}

// ModelTrialRefusal builds the refusal for reason with its customer copy.
// model names the trial's model; maxInputBytes and retryAfter fill the
// reasons that quote them.
func ModelTrialRefusal(reason, model string, maxInputBytes int, retryAfter time.Duration, resumesAt time.Time) *ModelTrialRefusedError {
	ownKey := "Add your own OpenAI or Anthropic key to keep going."
	var msg string
	switch reason {
	case ReasonModelTrialExhausted:
		msg = "You have used all your free requests. " + ownKey
	case ReasonModelTrialExpired:
		msg = "Your free requests have expired. " + ownKey
	case ReasonModelTrialPaused:
		if !resumesAt.IsZero() {
			msg = "Free requests are paused until 00:00 UTC. Add your own OpenAI or Anthropic key to keep going now."
		} else {
			msg = "Free requests are paused. Add your own OpenAI or Anthropic key to keep going now."
		}
	case ReasonModelTrialRateLimited:
		e := &ModelTrialRefusedError{Reason: reason, RetryAfter: retryAfter}
		e.Message = fmt.Sprintf("Free requests are limited to one every few seconds. Try again in %d seconds.", e.RetryAfterSeconds())
		return e
	case ReasonModelTrialTextOnly:
		msg = "Free requests are text only. Add your own key to send images or files."
	case ReasonModelTrialToolsUnsupported, ReasonModelTrialModelUnsupported:
		msg = fmt.Sprintf("Free requests cover chat with %s only. Add your own key to use tools or other models.", model)
	case ReasonModelTrialInputTooLarge:
		msg = fmt.Sprintf("Free requests accept up to %d bytes of text per request. Add your own key to send longer prompts.", maxInputBytes)
	default:
		reason = ReasonModelTrialNotEligible
		msg = "Free requests are not available for this organization. " + ownKey
	}
	return &ModelTrialRefusedError{Reason: reason, Message: msg}
}
