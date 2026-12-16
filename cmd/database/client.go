package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	servicesPath   = "/v1/sandbox/app-services"
	requestTimeout = 20 * time.Second
	maxCatalog     = 1 << 20
)

var (
	errLogin      = errors.New("database commands require a user login. Omit --api-key, unset EVS_API_KEY and run `evs login`")
	errInstance   = errors.New("use the HTTPS instance saved by `evs login` or switch with `evs instances use <slug>`")
	errPermission = errors.New("you don't have permission to connect to databases in this instance")
	errCatalog    = errors.New("the instance returned an invalid database catalog")
	errTunnel     = errors.New("could not establish a secure database connection")
	validName     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,46}[a-z0-9]$`)
	validStatus   = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)
)

// Only these fields may reach command output. Ignore linked apps and any
// additional metadata the server might include in future catalog versions.
type service struct {
	ID     string `json:"id" yaml:"id"`
	Name   string `json:"name" yaml:"name"`
	Kind   string `json:"kind" yaml:"kind"`
	Status string `json:"status" yaml:"status"`
}

type catalog struct {
	Services   []service `json:"services" yaml:"services"`
	CanConnect bool      `json:"can_connect" yaml:"can_connect"`
}

func (c catalog) selectService(selector string) (service, error) {
	if !c.CanConnect {
		return service{}, errPermission
	}
	var found service
	for _, s := range c.Services {
		if s.ID != selector && s.Name != selector {
			continue
		}
		if found.ID != "" {
			return service{}, errors.New("database name or ID is ambiguous. Run `evs database list` and use a unique ID")
		}
		found = s
	}
	if found.ID == "" {
		return service{}, errors.New("database not found in the active instance. Run `evs database list`")
	}
	if found.Status != "ready" {
		return service{}, errors.New("database is not ready. Check its status with `evs database list`")
	}
	return found, nil
}

type client struct {
	host   string
	http   *http.Client
	tokens *credentials.Source
}

func newClient(cmd *cobra.Command, transport http.RoundTripper) (*client, error) {
	session, err := cmdutil.Resolve(cmd, cliruntime.Overrides{})
	if err != nil {
		if errors.Is(err, cliruntime.ErrNotLoggedIn) {
			return nil, errLogin
		}
		// The underlying scope error may include an untrusted --api-url.
		return nil, errInstance
	}
	if session.AccessToken == "" || session.APIKey != "" {
		return nil, errLogin
	}
	if session.TenantID != "" {
		return nil, errors.New("database commands use the active instance. Omit --tenant-id and unset EVS_TENANT_ID")
	}
	u, err := url.Parse(session.APIURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(session.APIURL, "#") {
		return nil, errInstance
	}
	origin := "https://" + u.Host
	scope := instanceTransport{transport, session.ContextName, origin}
	if !scope.active() {
		return nil, errInstance
	}
	hc := &http.Client{
		Transport:     scope,
		Timeout:       requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &client{host: u.Host, http: hc, tokens: credentials.NewSource(session.ContextName, origin, hc)}, nil
}

// The CLI credential source re-reads the login on each connection. Recheck
// the saved instance at send time, including OAuth discovery and refresh, so
// a running proxy cannot send a replacement login to the previous instance.
type instanceTransport struct {
	base        http.RoundTripper
	contextName string
	origin      string
}

func (t instanceTransport) active() bool {
	cfg, err := clicfg.Load()
	return err == nil && cfg.ActiveContext == t.contextName &&
		strings.EqualFold(strings.TrimRight(cfg.ActiveCtx().APIURL, "/"), t.origin)
}

func (t instanceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || "https://"+req.URL.Host != t.origin || req.URL.User != nil || !t.active() {
		return nil, errInstance
	}
	return t.base.RoundTrip(req)
}

func (c *client) auth(ctx context.Context) (http.Header, error) {
	token, err := c.tokens.AccessToken(ctx)
	if err != nil || token == "" {
		return nil, errLogin
	}
	return http.Header{"Authorization": {"Bearer " + token}}, nil
}

// Never surface response bodies, handshake errors, or URLs supplied by a peer.
func statusError(code int) error {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return errors.New("the database API returned a redirect. Check the selected instance")
	case http.StatusUnauthorized:
		return errLogin
	case http.StatusForbidden:
		return errors.New("the active login is not permitted to access this database resource")
	case http.StatusNotFound:
		return errors.New("the database or database access feature is unavailable on this instance")
	case http.StatusConflict:
		return errors.New("database is not ready to accept connections")
	case http.StatusTooManyRequests:
		return errors.New("database connection limit reached. Close another connection and try again")
	default:
		return fmt.Errorf("database request failed (HTTP %d)", code)
	}
}

func (c *client) request(ctx context.Context, method, suffix string, result *catalog) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	// The plain catalog predates the database CLI and stays available to
	// existing clients even when this instance has no connection tools.
	if result != nil {
		suffix += "?connections=1"
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+c.host+servicesPath+suffix, nil)
	if err != nil {
		return errInstance
	}
	if req.Header, err = c.auth(ctx); err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, errInstance) {
			return errInstance
		}
		return errors.New("could not reach the database API over HTTPS")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp.StatusCode)
	}
	if result == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalog+1))
	var response struct {
		Services   []service `json:"services"`
		CanConnect *bool     `json:"can_connect"`
	}
	if err != nil || len(data) > maxCatalog || json.Unmarshal(data, &response) != nil || response.Services == nil {
		return errCatalog
	}
	if response.CanConnect == nil {
		// Old gateways ignore the new query parameter.
		return errPermission
	}
	*result = catalog{Services: response.Services, CanConnect: *response.CanConnect}
	for _, s := range result.Services {
		id, err := uuid.Parse(s.ID)
		if err != nil || s.ID != id.String() || !validName.MatchString(s.Name) ||
			(s.Kind != "postgres" && s.Kind != "redis") || !validStatus.MatchString(s.Status) {
			return errCatalog
		}
	}
	return nil
}

func (c *client) dial(ctx context.Context, s service) (*websocket.Conn, []byte, error) {
	headers, err := c.auth(ctx)
	if err != nil {
		return nil, nil, err
	}
	protocol := "evs.database.v1." + s.Kind
	ws, resp, err := websocket.Dial(ctx, "wss://"+c.host+servicesPath+"/"+s.ID+"/connect", &websocket.DialOptions{
		HTTPClient: c.http, HTTPHeader: headers, Subprotocols: []string{protocol},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, nil, statusError(resp.StatusCode)
		}
		return nil, nil, errTunnel
	}
	if ws.Subprotocol() != protocol || len(resp.Header.Values("Sec-WebSocket-Protocol")) != 1 {
		ws.CloseNow()
		return nil, nil, errTunnel
	}
	ws.SetReadLimit(dbwire.MaxWelcomeSize)
	typ, welcome, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || len(welcome) == 0 || len(welcome) > dbwire.MaxWelcomeSize {
		ws.CloseNow()
		return nil, nil, errTunnel
	}
	return ws, welcome, nil
}
