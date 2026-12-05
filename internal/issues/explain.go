package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/billing"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"golang.org/x/sync/singleflight"
)

// ProviderSource returns one atomic, tenant-scoped provider bundle.
type ProviderSource interface {
	ProviderBundleForRequest(ctx context.Context) (*gw.Registry, *gw.Router, error)
}

func (s *Service) WithProviderSource(source ProviderSource) *Service {
	s.providerSource = source
	return s
}

// These are the same trace-store reads used by GetIssue. Explain needs no
// triage state: an issue must actually have events in the requested window.
type explanationStore interface {
	GetIssue(context.Context, string, string, time.Time, time.Time, time.Time) (*IssueAgg, error)
	LatestEvent(context.Context, string, string, time.Time, time.Time) (*EventDetail, error)
	Breadcrumbs(context.Context, string, string) ([]SpanCrumb, error)
	AffectedUsers(context.Context, string, string, time.Time, time.Time) (int64, int64, error)
}

const explainTTL = 10 * time.Minute
const explainFailureTTL = 2 * time.Minute
const explainCacheSize = 200 // per tenant, so tenants cannot evict each other
const explainRateWindow = 10 * time.Minute
const explainRateLimit = 20

type explainKey struct{ Tenant, Fingerprint string }
type explainEntry struct {
	diagnosis Diagnosis
	err       error
	at        time.Time
	order     uint64
}
type explainState struct {
	mu       sync.Mutex
	cache    map[explainKey]explainEntry
	calls    map[string][]time.Time
	group    singleflight.Group
	sequence uint64
}

func (e *explainState) lookup(key explainKey, now time.Time) (*Diagnosis, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	entry, ok := e.cache[key]
	if !ok {
		return nil, nil
	}
	ttl := explainTTL
	if entry.err != nil {
		ttl = explainFailureTTL
	}
	if now.Sub(entry.at) >= ttl {
		delete(e.cache, key)
		return nil, nil
	}
	if entry.err != nil {
		return nil, entry.err
	}
	copy := entry.diagnosis
	return &copy, nil
}

func (e *explainState) get(key explainKey, now time.Time) *Diagnosis {
	d, _ := e.lookup(key, now)
	return d
}
func (e *explainState) put(key explainKey, d *Diagnosis, now time.Time) {
	e.putResult(key, d, nil, now)
}
func (e *explainState) putResult(key explainKey, d *Diagnosis, err error, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cache == nil {
		e.cache = make(map[explainKey]explainEntry)
	}
	count := 0
	var oldest explainKey
	var oldestOrder uint64
	for k, v := range e.cache {
		ttl := explainTTL
		if v.err != nil {
			ttl = explainFailureTTL
		}
		if now.Sub(v.at) >= ttl {
			delete(e.cache, k)
			continue
		}
		if k.Tenant != key.Tenant {
			continue
		}
		count++
		if oldestOrder == 0 || v.order < oldestOrder {
			oldest, oldestOrder = k, v.order
		}
	}
	if _, exists := e.cache[key]; !exists && count >= explainCacheSize {
		delete(e.cache, oldest)
	}
	e.sequence++
	entry := explainEntry{err: err, at: now, order: e.sequence}
	if d != nil {
		entry.diagnosis = *d
	}
	e.cache[key] = entry
}

func (e *explainState) allow(tenant string, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.calls == nil {
		e.calls = make(map[string][]time.Time)
	}
	// Remove idle tenants as well as expired calls in the current tenant.
	for id, calls := range e.calls {
		first := 0
		for first < len(calls) && now.Sub(calls[first]) >= explainRateWindow {
			first++
		}
		if first == len(calls) {
			delete(e.calls, id)
		} else {
			e.calls[id] = calls[first:]
		}
	}
	if len(e.calls[tenant]) >= explainRateLimit {
		return false
	}
	e.calls[tenant] = append(e.calls[tenant], now)
	return true
}

// A billing refusal did not make a provider call. Release its reservation so
// correcting the connection or budget can be retried immediately.
func (e *explainState) refund(tenant string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	calls := e.calls[tenant]
	for i, when := range calls {
		if when.Equal(at) {
			e.calls[tenant] = append(calls[:i], calls[i+1:]...)
			if len(e.calls[tenant]) == 0 {
				delete(e.calls, tenant)
			}
			return
		}
	}
}

func noExplainProvider() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("Connect a model provider to use Explain with AI"))
}

// explainModel mirrors the Assistant: providers are sorted by name, prefer
// anthropic then openai, preserving each provider's configured model order.
// Explicit provider references prevent ambiguous model IDs routing elsewhere.
func explainModel(reg *gw.Registry, router *gw.Router, catalogs ...ModelCatalog) string {
	var cat ModelCatalog
	if len(catalogs) > 0 {
		cat = catalogs[0]
	}
	models := router.ConfiguredModels()
	sort.SliceStable(models, func(i, j int) bool {
		rank := func(name string) string {
			switch strings.ToLower(name) {
			case "anthropic":
				return "0"
			case "openai":
				return "1"
			default:
				return "2" + strings.ToLower(name)
			}
		}
		return rank(models[i].ProviderName) < rank(models[j].ProviderName)
	})
	unknown := ""
	for _, route := range models {
		runtimeName := route.RuntimeProviderName
		if runtimeName == "" {
			runtimeName = route.ProviderName
		}
		if _, ok := reg.Get(runtimeName); ok && strings.TrimSpace(route.ModelName) != "" {
			ref := "@" + runtimeName + "/" + route.ModelName
			var definition *catalog.ModelDefinition
			known := false
			if cat != nil {
				definition, known = cat.ResolveModel(route.ProviderName, route.ModelName)
			}
			if known && definition != nil {
				for _, capability := range definition.Capabilities {
					switch strings.ToLower(capability) {
					case "chat", "completions", "text-generation", "text_generation":
						return ref
					}
				}
			} else if !known && unknown == "" {
				unknown = ref
			}
		}
	}
	return unknown
}

// ExplainIssue validates and checks the requested tenant/window before even
// consulting the cache. A cached explanation cannot make an absent issue exist.
func (s *Service) ExplainIssue(ctx context.Context, fp string, from, to time.Time) (*Diagnosis, error) {
	tenant := contextkeys.GetTenantID(ctx)
	if tenant == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("tenant required"))
	}
	if strings.TrimSpace(fp) == "" || !to.After(from) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fingerprint and a valid time window required"))
	}
	if to.Sub(from) > MaxWindow {
		from = to.Add(-MaxWindow)
	}
	agg, err := s.explainStore.GetIssue(ctx, tenant, fp, from, to, s.retentionStart())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("The issue could not be loaded. Try again."))
	}
	if agg == nil {
		return nil, connect.NewError(connect.CodeNotFound, ErrNotFound)
	}
	key := explainKey{tenant, fp}
	if d, err := s.explain.lookup(key, s.now()); d != nil || err != nil {
		return d, err
	}
	flightKey, _ := json.Marshal(key)
	result := s.explain.group.DoChan(string(flightKey), func() (value any, callErr error) {
		dispatched := false
		defer func() {
			if r := recover(); r != nil {
				logger.WithFields("panic", scrubText(fmt.Sprint(r))).Error("issues: Explain with AI panicked")
				value = nil
				callErr = connect.NewError(connect.CodeInternal, errors.New("Explain with AI failed. Try again."))
			}
			if dispatched && callErr != nil {
				s.explain.putResult(key, nil, callErr, s.now())
			}
		}()
		if d, err := s.explain.lookup(key, s.now()); d != nil || err != nil {
			return d, err
		}
		// Keep the request's tenant, billing and attribution context. This is
		// an ordinary billable call, never an internal platform call. The call is
		// shared by every waiter on this key, so it must not die with the first
		// caller's request: keep its values, drop its cancellation, bound it here.
		callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		callCtx = contextkeys.WithFeature(callCtx, "issues.explain")
		var err error
		detail := &IssueDetail{Issue: mergeIssue(*agg, nil)}
		detail.LatestEvent, err = s.explainStore.LatestEvent(callCtx, tenant, fp, from, to)
		if err != nil || detail.LatestEvent == nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The latest issue event could not be loaded. Try again."))
		}
		detail.Breadcrumbs, err = s.explainStore.Breadcrumbs(callCtx, tenant, detail.LatestEvent.TraceID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The issue's span chain could not be loaded. Try again."))
		}
		detail.Users, _, err = s.explainStore.AffectedUsers(callCtx, tenant, fp, from, to)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The issue's counts could not be loaded. Try again."))
		}
		system, user, err := buildExplainPrompt(detail)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if s.providerSource == nil {
			return nil, noExplainProvider()
		}
		reg, router, err := s.providerSource.ProviderBundleForRequest(callCtx)
		if err != nil {
			return nil, explainCallError(err)
		}
		if reg == nil || router == nil {
			return nil, noExplainProvider()
		}
		model := explainModel(reg, router, s.catalog)
		if model == "" {
			return nil, noExplainProvider()
		}
		provider, route, err := router.ResolveWithContext(callCtx, model)
		if err != nil {
			return nil, noExplainProvider()
		}
		chat, ok := provider.(gw.ChatProvider)
		if !ok {
			return nil, noExplainProvider()
		}
		reservedAt := s.now()
		if !s.explain.allow(tenant, reservedAt) {
			return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("Explain with AI is limited to 20 explanations every 10 minutes. Try again shortly."))
		}
		dispatched = true
		resp, err := chat.Chat(callCtx, gw.ChatCompletionRequest{
			Model: route.ModelName,
			Messages: []gw.Message{
				{Role: gw.RoleSystem, Content: []gw.ContentPart{{Type: "text", Text: &system}}},
				{Role: gw.RoleUser, Content: []gw.ContentPart{{Type: "text", Text: &user}}},
			},
			Sampling: gw.SamplingParams{MaxTokens: 2000, ReasoningEffort: "low"},
		})
		if err != nil {
			var admission *billing.PreDispatchError
			if errors.As(err, &admission) {
				dispatched = false
				s.explain.refund(tenant, reservedAt)
			}
			return nil, explainCallError(err)
		}
		var answer strings.Builder
		if len(resp.Choices) > 0 {
			for _, part := range resp.Choices[0].Message.Content {
				if part.Text != nil {
					answer.WriteString(*part.Text)
				}
			}
		}
		d, err := parseExplainAnswer(answer.String(), route.ModelName)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The model's answer could not be read. Try again."))
		}
		s.explain.put(key, d, s.now())
		return d, nil
	})
	select {
	case <-ctx.Done():
		return nil, explainCallError(ctx.Err())
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		copy := *r.Val.(*Diagnosis)
		return &copy, nil
	}
}

func explainCallError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		// Billing/spend/trial denials already carry a readable message and
		// structured details. Preserve both, including through wrappers.
		return ce
	}
	if errors.Is(err, billing.ErrUnpricedModel) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("Explain with AI timed out. Try again."))
	}
	if errors.Is(err, context.Canceled) {
		return connect.NewError(connect.CodeCanceled, err)
	}
	return connect.NewError(connect.CodeInternal, errors.New("Explain with AI failed. Try again."))
}
