package serve

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	stdnet "net"

	"github.com/gorilla/mux"
	"github.com/spf13/viper"
	yaml "gopkg.in/yaml.v3"

	"github.com/everstacklabs/everstack/internal/api"
	"github.com/everstacklabs/everstack/internal/api/http/middleware"
	apilic "github.com/everstacklabs/everstack/internal/api/policy"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"golang.org/x/net/http2"
)

// proxySpec is a minimal shape for a reverse proxy wiring.
type proxySpec struct {
	name     string
	prefix   string
	upstream string
}

// wireReverseProxies reads defaults.server proxy config from viper and registers
// reverse proxies on the provided API/router. It attaches startup context, API key
// validation, and license enforcement to the proxied handlers.
func wireReverseProxies(ctx context.Context, apis *api.API, router *mux.Router) bool {
	_ = router // currently unused; kept for signature compatibility

	specs := loadProxySpecs()
	if len(specs) == 0 {
		return false
	}

	for _, s := range specs {
		rp := newH2CReverseProxy(s.name, s.upstream)
		h := protectedProxyHandler(ctx, s.name, s.upstream, rp, apilic.FromGlobal())
		registerProxy(apis, s.prefix, h)
	}

	apis.EnableServerReflection()
	return true
}

// expandEnvVar expands environment variables in the format ${VAR_NAME} or $VAR_NAME
// If the variable is not set, it returns the original string or a fallback if provided
func expandEnvVar(value string) string {
	// Support ${VAR_NAME:default} syntax for fallback values
	if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
		inner := value[2 : len(value)-1]
		parts := strings.SplitN(inner, ":", 2)
		envKey := strings.TrimSpace(parts[0])
		fallback := ""
		if len(parts) > 1 {
			fallback = parts[1]
		}
		if envVal := os.Getenv(envKey); envVal != "" {
			return envVal
		}
		return fallback
	}
	// Support $VAR_NAME syntax
	if strings.HasPrefix(value, "$") {
		envKey := strings.TrimPrefix(value, "$")
		if envVal := os.Getenv(envKey); envVal != "" {
			return envVal
		}
	}
	return value
}

// loadProxySpecs parses defaults.server YAML from viper and extracts enabled proxy specs.
func loadProxySpecs() []proxySpec {
	data := strings.TrimSpace(viper.GetString("defaults.server"))
	if data == "" {
		return nil
	}
	var defaults map[string]any
	if err := yaml.Unmarshal([]byte(data), &defaults); err != nil {
		return nil
	}
	gw, ok := defaults["gateway"].(map[string]any)
	if !ok {
		return nil
	}
	proxyMap, ok := gw["proxy"].(map[string]any)
	if !ok {
		return nil
	}
	out := make([]proxySpec, 0, len(proxyMap))
	for name, raw := range proxyMap {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		enabled, _ := p["enabled"].(bool)
		prefix, _ := p["mount_prefix"].(string)
		upstream, _ := p["upstream"].(string)

		// Expand environment variables in upstream URL
		upstream = expandEnvVar(upstream)

		if !enabled || strings.TrimSpace(prefix) == "" || strings.TrimSpace(upstream) == "" {
			continue
		}
		logger.WithFields("proxy", name, "prefix", prefix, "upstream", upstream).Info("registering reverse proxy")
		out = append(out, proxySpec{name: name, prefix: prefix, upstream: upstream})
	}
	return out
}

// newH2CReverseProxy constructs an h2c-capable reverse proxy with error logging.
func newH2CReverseProxy(name, upstream string) *httputil.ReverseProxy {
	u, err := url.Parse(upstream)
	if err != nil {
		return nil
	}
	rp := httputil.NewSingleHostReverseProxy(u)
	rp.ErrorLog = stdLogger()
	rp.Transport = &http2.Transport{
		AllowHTTP: true,
		DialTLS: func(network, addr string, cfg *tls.Config) (stdnet.Conn, error) {
			return stdnet.Dial(network, addr)
		},
	}
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, e error) {
		logger.WithFields("service", name, "path", r.URL.Path, "upstream", upstream, "error", e.Error()).Error("proxy error")
		w.WriteHeader(http.StatusBadGateway)
	}
	return rp
}

// protectedProxyHandler wraps reverse proxy with startup context, API key validation, and license enforcement.
func protectedProxyHandler(ctx context.Context, name, upstream string, rp *httputil.ReverseProxy, policy *apilic.Policy) http.Handler {
	if lic == nil {
		if sys, err := cqrs.GetSystemFromContext(ctx); err == nil {
			lic.Start(ctx.Done())
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// attach startup ctx so middleware can access CQRS
		r = r.WithContext(ctx)
		validated := middleware.WithAPIKeyValidation(lic.WithLicenseEnforcement(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := &statusRecorder{ResponseWriter: w, status: 200}
			start := time.Now()
			rp.ServeHTTP(rec, r)
			logger.WithFields(
				"service", name,
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"bytes", rec.bytes,
				"upstream", upstream,
				"elapsed_ms", time.Since(start).Milliseconds(),
			).Info("proxy")
		})), false)
		validated.ServeHTTP(w, r)
	})
}

// registerProxy mounts the handler and adds to reflection if the prefix looks like a Connect service base path.
func registerProxy(apis *api.API, prefix string, handler http.Handler) {
	apis.RegisterHandlerPrefixes(handler, prefix)
	if strings.HasPrefix(prefix, "/") && strings.Count(prefix, "/") >= 2 && strings.Contains(prefix, ".") {
		apis.AddExternalServicePrefixes(prefix)
	}
}
