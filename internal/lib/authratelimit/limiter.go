package authratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// LimiterConfig wires a Limiter.
type LimiterConfig struct {
	// Store holds the counters. A Redis-backed store shares them between
	// replicas; a MemoryStore keeps them per process.
	Store Store
	// PerIP is charged once per guarded request, HTTP route or procedure
	// alike, against the caller's address.
	PerIP Rule
	// PerAccount maps a procedure name (the part after the last '/') to a
	// budget charged against the email the request carries. Per-IP limits
	// cannot see a distributed attack on one account; these can.
	PerAccount map[string]Rule
	// Procedure reports whether the interceptor guards a procedure name.
	Procedure func(name string) bool
}

// Limiter enforces fixed-window limits on authentication endpoints through a
// Store, for HTTP routes (Wrap) and Connect procedures (Interceptor).
type Limiter struct {
	store      Store
	perIP      Rule
	perAccount map[string]Rule
	procedure  func(string) bool
}

func NewLimiter(cfg LimiterConfig) *Limiter {
	procedure := cfg.Procedure
	if procedure == nil {
		procedure = func(string) bool { return false }
	}
	return &Limiter{
		store:      cfg.Store,
		perIP:      cfg.PerIP,
		perAccount: cfg.PerAccount,
		procedure:  procedure,
	}
}

// unavailableRetryAfter is what a caller is told when the required store is
// down: long enough not to hammer it, short enough to ride out a failover.
const unavailableRetryAfter = 5 * time.Second

// Wrap charges every request it sees to the caller's address. On a block it
// answers 429 with Retry-After; when a required store is down, 503.
func (l *Limiter) Wrap(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		decision, err := l.store.Consume(r.Context(), ipKey(ip), l.perIP)
		if err != nil {
			writeUnavailable(w, err, r.URL.Path)
			return
		}
		if !decision.Allowed {
			retryAfter := retryAfterSeconds(decision.RetryAfter)
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit exceeded","retry_after_seconds":` + strconv.Itoa(retryAfter) + `}`))
			logger.WithFields("ip", ip, "path", r.URL.Path, "retry_after_s", retryAfter).
				Warn("auth: rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Interceptor limits guarded Connect procedures. It runs after Connect has
// decoded the request, which is why it can read the email for the
// per-account budget regardless of protocol (Connect, gRPC, gRPC-Web) or
// encoding, and why a block surfaces as a proper ResourceExhausted rather
// than the raw HTTP 429 a Connect client would read as Unavailable.
func (l *Limiter) Interceptor() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if req.Spec().IsClient {
				return next(ctx, req)
			}
			if err := l.checkProcedure(
				ctx,
				req.Spec().Procedure,
				req.Header().Get("X-Forwarded-For"),
				req.Peer().Addr,
				req.Any(),
			); err != nil {
				return nil, err
			}
			return next(ctx, req)
		}
	})
}

type emailBearer interface{ GetEmail() string }

func (l *Limiter) checkProcedure(ctx context.Context, procedure, xff, peerAddr string, msg any) error {
	name := procedure
	if i := strings.LastIndexByte(procedure, '/'); i >= 0 {
		name = procedure[i+1:]
	}
	if !l.procedure(name) {
		return nil
	}
	ip := clientIPFromParts(xff, peerAddr, trustedProxies)
	decision, err := l.store.Consume(ctx, ipKey(ip), l.perIP)
	if err != nil {
		return unavailableError(err, procedure)
	}
	if !decision.Allowed {
		logger.WithFields("ip", ip, "procedure", procedure).Warn("auth: rate limit exceeded")
		return resourceExhausted(decision.RetryAfter)
	}

	rule, ok := l.perAccount[name]
	if !ok {
		return nil
	}
	bearer, ok := msg.(emailBearer)
	if !ok {
		return nil
	}
	email := normalizeEmail(bearer.GetEmail())
	if email == "" {
		// No account named, nothing to charge; the per-IP limit still applied.
		return nil
	}
	decision, err = l.store.Consume(ctx, accountKey(email, name), rule)
	if err != nil {
		return unavailableError(err, procedure)
	}
	if !decision.Allowed {
		// The account is deliberately not logged: not the email, not its hash.
		logger.WithFields("ip", ip, "procedure", procedure).Warn("auth: per-account rate limit exceeded")
		return resourceExhausted(decision.RetryAfter)
	}
	return nil
}

func ipKey(ip string) string { return "ip:" + ip }

// accountKey hashes the address so the shared store never holds an email.
func accountKey(email, procedure string) string {
	sum := sha256.Sum256([]byte(email))
	return "account:" + hex.EncodeToString(sum[:]) + "|" + procedure
}

// normalizeEmail matches how accounts are looked up, so changing case or
// adding spaces does not mint a fresh budget.
func normalizeEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 320 {
		return ""
	}
	return email
}

func retryAfterSeconds(d time.Duration) int {
	seconds := int(math.Ceil(d.Seconds()))
	if seconds < 1 {
		return 1
	}
	return seconds
}

func resourceExhausted(retryAfter time.Duration) error {
	err := connect.NewError(connect.CodeResourceExhausted, errors.New("too many attempts, try again later"))
	err.Meta().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
	return err
}

func unavailableError(cause error, procedure string) error {
	logger.WithFields("procedure", procedure, "error", cause.Error()).Error("auth: rate-limit store unavailable")
	err := connect.NewError(connect.CodeUnavailable, errors.New("sign-in is temporarily unavailable, try again shortly"))
	err.Meta().Set("Retry-After", strconv.Itoa(retryAfterSeconds(unavailableRetryAfter)))
	return err
}

func writeUnavailable(w http.ResponseWriter, cause error, path string) {
	logger.WithFields("path", path, "error", cause.Error()).Error("auth: rate-limit store unavailable")
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(unavailableRetryAfter)))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"error":"rate limiting unavailable"}`))
}
