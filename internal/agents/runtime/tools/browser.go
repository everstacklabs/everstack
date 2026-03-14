package tools

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

// BrowserSessionContext provides shared state for all browser tool handlers
// within a single agent session. It manages the Rod browser lifecycle and
// connects to Chromium running in the browser sidecar container via CDP.
//
// Architecture: Chromium runs in a separate sidecar container that shares
// the pod's network namespace (K8s) or bridge network (Docker). The agent
// connects via localhost:<CDPPort>. The sidecar's entrypoint handles
// launching Chromium and the browser-streamer for headed mode.
type BrowserSessionContext struct {
	SandboxCtx *SandboxSessionContext
	Config     sandbox.BrowserConfig
	Emitter    *agentrt.Emitter

	mu      sync.Mutex
	browser *rod.Browser
	page    *rod.Page
	pages   map[string]*rod.Page // tabID -> page
	started bool
}

// ensureBrowser lazily connects to the Chromium sidecar. The sidecar starts
// Chromium automatically via its entrypoint — we just need to ensure the
// sandbox pod is running, expose the CDP/stream ports, and connect Rod.
func (b *BrowserSessionContext) ensureBrowser(ctx context.Context) (*rod.Browser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.browser != nil {
		return b.browser, nil
	}

	// 1. Ensure the sandbox pod is running (sidecar starts with it)
	inst, err := ensureSandbox(ctx, b.SandboxCtx)
	if err != nil {
		return nil, fmt.Errorf("browser: sandbox not available: %w", err)
	}

	if b.Emitter != nil {
		b.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserStart,
			SessionID: b.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			SandboxID: inst.ID,
		})
	}

	// 2. Wait for Chromium inside the sidecar to start listening before
	//    exposing the port. K8s port-forward (SPDY) dies permanently if
	//    the first connection hits a closed port, so we must confirm
	//    readiness from inside the pod first. The sandbox container shares
	//    the pod's network namespace, so localhost:9222 reaches the sidecar.
	if err := b.waitForSidecarReady(ctx, 30*time.Second); err != nil {
		b.emitError("Chromium sidecar not ready: " + err.Error())
		return nil, fmt.Errorf("browser: sidecar not ready: %w", err)
	}

	mapping, err := b.SandboxCtx.Manager.ExposePort(ctx, b.SandboxCtx.SessionID, b.Config.CDPPort, "tcp")
	if err != nil {
		b.emitError("failed to expose CDP port: " + err.Error())
		return nil, fmt.Errorf("browser: failed to expose CDP port %d: %w", b.Config.CDPPort, err)
	}

	cdpBaseURL := fmt.Sprintf("http://%s", mapping.BackendTarget)
	// Quick sanity check — sidecar is already confirmed listening, so this
	// should succeed almost immediately through the port-forward.
	if err := waitForCDP(ctx, cdpBaseURL, 10*time.Second); err != nil {
		b.emitError("CDP not reachable through port-forward: " + err.Error())
		return nil, fmt.Errorf("browser: CDP not reachable at %s: %w", cdpBaseURL, err)
	}

	// 3. If headed mode, expose the streamer port for the frontend viewer.
	// The browser-streamer sidecar process serves a WebSocket at :6080/ws
	// that streams CDP screencast frames and accepts input events.
	var streamURL string
	if !b.Config.Headless {
		streamMapping, streamErr := b.SandboxCtx.Manager.ExposePort(ctx, b.SandboxCtx.SessionID, b.Config.StreamPort, "tcp")
		if streamErr == nil && streamMapping.BackendTarget != "" {
			streamURL = fmt.Sprintf("ws://%s/ws", streamMapping.BackendTarget)
		}
	}

	// 4. Resolve the CDP websocket URL and connect Rod
	wsURL, err := launcher.ResolveURL(cdpBaseURL)
	if err != nil {
		b.emitError("failed to resolve CDP URL: " + err.Error())
		return nil, fmt.Errorf("browser: failed to resolve CDP URL at %s: %w", cdpBaseURL, err)
	}

	browser := rod.New().ControlURL(wsURL)
	if err := browser.Connect(); err != nil {
		b.emitError("failed to connect to browser: " + err.Error())
		return nil, fmt.Errorf("browser: failed to connect via CDP: %w", err)
	}

	b.browser = browser
	b.pages = make(map[string]*rod.Page)
	b.started = true

	if b.Emitter != nil {
		readyData := map[string]interface{}{
			"cdp_port":    b.Config.CDPPort,
			"headless":    b.Config.Headless,
			"stream_port": b.Config.StreamPort,
		}
		if streamURL != "" {
			readyData["stream_url"] = streamURL
		}
		b.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserReady,
			SessionID: b.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			SandboxID: inst.ID,
			Data:      readyData,
		})
	}

	return b.browser, nil
}

// ensurePage returns the current active page, creating one if needed.
// It prefers reusing the existing first page rather than creating a new tab,
// because the browser-streamer sidecar attaches its CDP screencast to the
// first page target. Creating a new target would leave the sidecar streaming
// a stale/empty page.
func (b *BrowserSessionContext) ensurePage(ctx context.Context) (*rod.Page, error) {
	if _, err := b.ensureBrowser(ctx); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.page != nil {
		return b.page, nil
	}

	// Try to reuse the existing first page (the one the sidecar screencaster is attached to).
	pages, err := b.browser.Pages()
	if err == nil && len(pages) > 0 {
		b.page = pages[0]
		b.pages[string(pages[0].TargetID)] = pages[0]
		return b.page, nil
	}

	// Fallback: create a new page if none exist.
	page, err := b.browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return nil, fmt.Errorf("browser: failed to create page: %w", err)
	}
	b.page = page
	b.pages[string(page.TargetID)] = page
	return page, nil
}

// Close tears down the browser connection and cleans up.
func (b *BrowserSessionContext) Close(_ context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.browser != nil {
		_ = b.browser.Close()
		b.browser = nil
		b.page = nil
		b.pages = nil
		b.started = false

		if b.Emitter != nil {
			b.Emitter.Emit(agentrt.Event{
				Type:      agentrt.EventBrowserClose,
				SessionID: b.SandboxCtx.SessionID,
				Timestamp: time.Now(),
			})
		}
	}
}

func (b *BrowserSessionContext) emitError(msg string) {
	if b.Emitter != nil {
		b.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserError,
			SessionID: b.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			Error:     msg,
		})
	}
}

// BrowserToolNames returns the list of all browser tool names for registration.
func BrowserToolNames() []string { return browserToolNames }

var browserToolNames = []string{
	"browser_navigate",
	"browser_click",
	"browser_type",
	"browser_screenshot",
	"browser_read_page",
	"browser_evaluate",
	"browser_wait",
	"browser_scroll",
	"browser_select",
	"browser_tabs",
}

// NewBrowserHandlers creates all browser synthetic tool handlers.
func NewBrowserHandlers(bctx *BrowserSessionContext) []SyntheticToolHandler {
	return []SyntheticToolHandler{
		&browserNavigateHandler{bctx: bctx},
		&browserClickHandler{bctx: bctx},
		&browserTypeHandler{bctx: bctx},
		&browserScreenshotHandler{bctx: bctx},
		&browserReadPageHandler{bctx: bctx},
		&browserEvaluateHandler{bctx: bctx},
		&browserWaitHandler{bctx: bctx},
		&browserScrollHandler{bctx: bctx},
		&browserSelectHandler{bctx: bctx},
		&browserTabsHandler{bctx: bctx},
	}
}

// WireBrowserEmitter sets the emitter on the browser context via the interceptor.
func WireBrowserEmitter(interceptor *ToolInterceptor, emitter *agentrt.Emitter) {
	for _, handler := range interceptor.Handlers {
		if bw, ok := handler.(browserEmitterWirer); ok {
			bw.wireBrowserEmitter(emitter)
			return // All browser handlers share the same context
		}
	}
}

// browserEmitterWirer is an internal interface for wiring the emitter.
type browserEmitterWirer interface {
	wireBrowserEmitter(emitter *agentrt.Emitter)
}

// waitForSidecarReady polls from inside the sandbox container (which shares
// the pod's network namespace) until Chromium's CDP port is accepting
// connections. This must complete before we create the K8s port-forward,
// because SPDY port-forwards die permanently on the first failed connection.
func (b *BrowserSessionContext) waitForSidecarReady(ctx context.Context, timeout time.Duration) error {
	// Use a shell loop with wget (available in the base image) to probe
	// the CDP /json/version endpoint. The sandbox and browser sidecar
	// share localhost in the same pod.
	probeCmd := fmt.Sprintf(
		"for i in $(seq 1 %d); do wget -q -O /dev/null http://127.0.0.1:%d/json/version 2>/dev/null && exit 0; sleep 0.5; done; exit 1",
		int(timeout.Seconds()*2), // iterations at 0.5s each
		b.Config.CDPPort,
	)
	result, err := b.SandboxCtx.Manager.Exec(ctx, b.SandboxCtx.SessionID, sandbox.ExecRequest{
		Command: []string{"sh", "-c", probeCmd},
		Timeout: timeout + 5*time.Second, // give exec a bit more than the probe loop
	})
	if err != nil {
		return fmt.Errorf("exec probe failed: %w", err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("Chromium not listening on port %d after %s", b.Config.CDPPort, timeout)
	}
	return nil
}

// waitForCDP polls the Chromium CDP endpoint until it responds or the timeout
// expires. The browser sidecar needs a few seconds to launch Chromium and
// bind to the debugging port.
func waitForCDP(ctx context.Context, baseURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	versionURL := baseURL + "/json/version"
	client := &http.Client{Timeout: 2 * time.Second}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		resp, err := client.Get(versionURL)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}

		time.Sleep(500 * time.Millisecond)
	}

	return fmt.Errorf("CDP endpoint %s did not respond within %s", versionURL, timeout)
}
