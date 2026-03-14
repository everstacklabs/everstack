package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

const browserMaxTextLen = 8192

// ─── browser_navigate ───────────────────────────────────────────────

type browserNavigateHandler struct{ bctx *BrowserSessionContext }

func (h *browserNavigateHandler) Name() string { return "browser_navigate" }

func (h *browserNavigateHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserNavigateHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_navigate",
			Description: "Navigate the browser to a URL. Waits for the page to load before returning.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"url": map[string]interface{}{
						"type":        "string",
						"description": "The URL to navigate to.",
					},
					"wait_until": map[string]interface{}{
						"type":        "string",
						"description": "When to consider navigation complete. Options: 'load' (default), 'domcontentloaded', 'networkidle'.",
						"enum":        []string{"load", "domcontentloaded", "networkidle"},
					},
				},
				"required": []string{"url"},
			},
		},
	}
}

func (h *browserNavigateHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	url, _ := args["url"].(string)
	if url == "" {
		return "", fmt.Errorf("url is required")
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	if err := page.Navigate(url); err != nil {
		return fmt.Sprintf("Failed to navigate to %s: %s", url, err.Error()), nil
	}

	waitUntil, _ := args["wait_until"].(string)
	switch waitUntil {
	case "domcontentloaded":
		if err := page.WaitDOMStable(500*time.Millisecond, 0.1); err != nil {
			return fmt.Sprintf("Navigation started but DOM did not stabilize: %s", err.Error()), nil
		}
	case "networkidle":
		wait := page.WaitRequestIdle(2*time.Second, nil, nil, nil)
		wait()
	default: // "load" or empty
		if err := page.WaitLoad(); err != nil {
			return fmt.Sprintf("Navigation started but page did not fully load: %s", err.Error()), nil
		}
	}

	// Auto-dismiss cookie consent banners. Most sites use common CMP frameworks
	// (OneTrust, CookieBot, Didomi, IAB TCF, etc.) with predictable selectors.
	// This runs best-effort after page load — failures are silently ignored.
	dismissCookieBanners(page)

	info, err := page.Info()
	if err != nil {
		return fmt.Sprintf("Navigated to %s (could not read page info)", url), nil
	}

	if h.bctx.Emitter != nil {
		h.bctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserNavigate,
			SessionID: h.bctx.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"url":   info.URL,
				"title": info.Title,
			},
		})
	}

	return fmt.Sprintf("Navigated to %s\nTitle: %s", info.URL, info.Title), nil
}

// ─── browser_click ──────────────────────────────────────────────────

type browserClickHandler struct{ bctx *BrowserSessionContext }

func (h *browserClickHandler) Name() string { return "browser_click" }

func (h *browserClickHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserClickHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_click",
			Description: "Click an element on the page identified by a CSS selector.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for the element to click.",
					},
				},
				"required": []string{"selector"},
			},
		},
	}
}

func (h *browserClickHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	selector, _ := args["selector"].(string)
	if selector == "" {
		return "", fmt.Errorf("selector is required")
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	el, err := page.Element(selector)
	if err != nil {
		return fmt.Sprintf("Element not found for selector '%s': %s", selector, err.Error()), nil
	}

	if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
		return fmt.Sprintf("Failed to click element '%s': %s", selector, err.Error()), nil
	}

	text, _ := el.Text()
	if len(text) > 200 {
		text = text[:200] + "..."
	}

	emitBrowserAction(h.bctx, "click", selector)
	return fmt.Sprintf("Clicked element '%s'. Text: %s", selector, text), nil
}

// ─── browser_type ───────────────────────────────────────────────────

type browserTypeHandler struct{ bctx *BrowserSessionContext }

func (h *browserTypeHandler) Name() string { return "browser_type" }

func (h *browserTypeHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserTypeHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_type",
			Description: "Type text into an input element identified by a CSS selector.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for the input element.",
					},
					"text": map[string]interface{}{
						"type":        "string",
						"description": "The text to type.",
					},
					"clear": map[string]interface{}{
						"type":        "boolean",
						"description": "Whether to clear the input before typing (default: false).",
					},
				},
				"required": []string{"selector", "text"},
			},
		},
	}
}

func (h *browserTypeHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	selector, _ := args["selector"].(string)
	text, _ := args["text"].(string)
	clear, _ := args["clear"].(bool)

	if selector == "" || text == "" {
		return "", fmt.Errorf("selector and text are required")
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	el, err := page.Element(selector)
	if err != nil {
		return fmt.Sprintf("Element not found for selector '%s': %s", selector, err.Error()), nil
	}

	if clear {
		if err := el.SelectAllText(); err == nil {
			_ = el.Input("")
		}
	}

	if err := el.Input(text); err != nil {
		return fmt.Sprintf("Failed to type into element '%s': %s", selector, err.Error()), nil
	}

	emitBrowserAction(h.bctx, "type", selector)
	return fmt.Sprintf("Typed %d characters into '%s'", len(text), selector), nil
}

// ─── browser_screenshot ─────────────────────────────────────────────

type browserScreenshotHandler struct{ bctx *BrowserSessionContext }

func (h *browserScreenshotHandler) Name() string { return "browser_screenshot" }

func (h *browserScreenshotHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserScreenshotHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_screenshot",
			Description: "Take a screenshot of the current page or a specific element. Saves to /tmp/screenshot.jpg. Prefer browser_read_page to extract text content — screenshots are for visual verification only.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"full_page": map[string]interface{}{
						"type":        "boolean",
						"description": "Capture the full scrollable page (default: false, captures viewport only).",
					},
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for a specific element to capture. If omitted, captures the full page/viewport.",
					},
					"return_base64": map[string]interface{}{
						"type":        "boolean",
						"description": "Return the screenshot as base64 (default: false). WARNING: large images will be truncated. Prefer saving to file.",
					},
				},
			},
		},
	}
}

func (h *browserScreenshotHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	fullPage, _ := args["full_page"].(bool)
	selector, _ := args["selector"].(string)
	returnBase64, _ := args["return_base64"].(bool)

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	// Use JPEG format to keep screenshots small (PNG can be 10-50x larger).
	var data []byte
	const jpegQuality = 60

	if selector != "" {
		el, elErr := page.Element(selector)
		if elErr != nil {
			return fmt.Sprintf("Element not found for selector '%s': %s", selector, elErr.Error()), nil
		}
		data, err = el.Screenshot(proto.PageCaptureScreenshotFormatJpeg, jpegQuality)
		if err != nil {
			return fmt.Sprintf("Failed to screenshot element: %s", err.Error()), nil
		}
	} else {
		data, err = page.Screenshot(fullPage, &proto.PageCaptureScreenshot{
			Format:  proto.PageCaptureScreenshotFormatJpeg,
			Quality: intPtr(jpegQuality),
		})
		if err != nil {
			return fmt.Sprintf("Failed to take screenshot: %s", err.Error()), nil
		}
	}

	if h.bctx.Emitter != nil {
		h.bctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserScreenshot,
			SessionID: h.bctx.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"size_bytes": len(data),
				"selector":   selector,
				"full_page":  fullPage,
			},
		})
	}

	// Always save to sandbox filesystem first.
	savePath := "/tmp/screenshot.jpg"
	writeErr := h.bctx.SandboxCtx.Manager.WriteFile(ctx, h.bctx.SandboxCtx.SessionID, savePath, data)

	if returnBase64 {
		// Cap base64 output to prevent token explosion (~100KB JPEG ≈ ~50K tokens).
		// If the screenshot exceeds the cap, return only the file path.
		const maxBase64Bytes = 100_000 // ~75KB raw image
		b64 := base64.StdEncoding.EncodeToString(data)
		if len(b64) > maxBase64Bytes {
			if writeErr == nil {
				return fmt.Sprintf("Screenshot saved to %s (%d bytes). Base64 omitted — image too large (%d bytes). Use browser_read_page to extract text content instead.", savePath, len(data), len(data)), nil
			}
			return fmt.Sprintf("Screenshot taken (%d bytes) but too large to return as base64. Use browser_read_page to extract text content instead.", len(data)), nil
		}
		return fmt.Sprintf("Screenshot taken (%d bytes).\nBase64:\n%s", len(data), b64), nil
	}

	if writeErr != nil {
		return fmt.Sprintf("Screenshot taken (%d bytes) but could not save to file: %s. Use browser_read_page to extract text content instead.", len(data), writeErr.Error()), nil
	}

	return fmt.Sprintf("Screenshot saved to %s (%d bytes)", savePath, len(data)), nil
}

// ─── browser_read_page ──────────────────────────────────────────────

type browserReadPageHandler struct{ bctx *BrowserSessionContext }

func (h *browserReadPageHandler) Name() string { return "browser_read_page" }

func (h *browserReadPageHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserReadPageHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_read_page",
			Description: "Extract text content from the current page or a specific element.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for a specific element to read. If omitted, reads the entire page body.",
					},
					"max_length": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum number of characters to return (default: 8192).",
					},
				},
			},
		},
	}
}

func (h *browserReadPageHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	selector, _ := args["selector"].(string)
	maxLen := browserMaxTextLen
	if ml, ok := args["max_length"].(float64); ok && int(ml) > 0 {
		maxLen = int(ml)
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	var text string
	if selector != "" {
		el, elErr := page.Element(selector)
		if elErr != nil {
			return fmt.Sprintf("Element not found for selector '%s': %s", selector, elErr.Error()), nil
		}
		text, err = el.Text()
		if err != nil {
			return fmt.Sprintf("Failed to read element text: %s", err.Error()), nil
		}
	} else {
		obj, evalErr := page.Eval(`() => document.body.innerText`)
		if evalErr != nil {
			return fmt.Sprintf("Failed to read page text: %s", evalErr.Error()), nil
		}
		text = obj.Value.Str()
	}

	if len(text) > maxLen {
		text = text[:maxLen] + "\n...(truncated)"
	}

	info, _ := page.Info()
	title := ""
	pageURL := ""
	if info != nil {
		title = info.Title
		pageURL = info.URL
	}

	return fmt.Sprintf("URL: %s\nTitle: %s\nContent (%d chars):\n%s", pageURL, title, len(text), text), nil
}

// ─── browser_evaluate ───────────────────────────────────────────────

type browserEvaluateHandler struct{ bctx *BrowserSessionContext }

func (h *browserEvaluateHandler) Name() string { return "browser_evaluate" }

func (h *browserEvaluateHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserEvaluateHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_evaluate",
			Description: "Execute JavaScript in the browser page and return the result.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"expression": map[string]interface{}{
						"type":        "string",
						"description": "JavaScript expression to evaluate. Use an arrow function for complex logic: `() => { ... }`",
					},
				},
				"required": []string{"expression"},
			},
		},
	}
}

func (h *browserEvaluateHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	expression, _ := args["expression"].(string)
	if expression == "" {
		return "", fmt.Errorf("expression is required")
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	result, err := page.Eval(expression)
	if err != nil {
		return fmt.Sprintf("JavaScript evaluation failed: %s", err.Error()), nil
	}

	val := result.Value.String()
	if len(val) > browserMaxTextLen {
		val = val[:browserMaxTextLen] + "...(truncated)"
	}

	emitBrowserAction(h.bctx, "evaluate", "")
	return fmt.Sprintf("Result: %s", val), nil
}

// ─── browser_wait ───────────────────────────────────────────────────

type browserWaitHandler struct{ bctx *BrowserSessionContext }

func (h *browserWaitHandler) Name() string { return "browser_wait" }

func (h *browserWaitHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserWaitHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_wait",
			Description: "Wait for an element to appear or become visible on the page.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for the element to wait for.",
					},
					"state": map[string]interface{}{
						"type":        "string",
						"description": "Wait condition: 'visible' (default), 'hidden', 'attached'.",
						"enum":        []string{"visible", "hidden", "attached"},
					},
					"timeout_ms": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum time to wait in milliseconds (default: 10000).",
					},
				},
				"required": []string{"selector"},
			},
		},
	}
}

func (h *browserWaitHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	selector, _ := args["selector"].(string)
	if selector == "" {
		return "", fmt.Errorf("selector is required")
	}

	state, _ := args["state"].(string)
	if state == "" {
		state = "visible"
	}

	timeoutMs := 10000
	if tm, ok := args["timeout_ms"].(float64); ok && int(tm) > 0 {
		timeoutMs = int(tm)
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	timeout := time.Duration(timeoutMs) * time.Millisecond
	timedPage := page.Timeout(timeout)

	switch state {
	case "hidden":
		el, elErr := timedPage.Element(selector)
		if elErr != nil {
			// Element not found = hidden, which is what we want
			return fmt.Sprintf("Element '%s' is hidden/not found", selector), nil
		}
		if err := el.WaitInvisible(); err != nil {
			return fmt.Sprintf("Timeout waiting for '%s' to become hidden: %s", selector, err.Error()), nil
		}
		return fmt.Sprintf("Element '%s' is now hidden", selector), nil
	case "attached":
		if _, err := timedPage.Element(selector); err != nil {
			return fmt.Sprintf("Timeout waiting for '%s' to be attached: %s", selector, err.Error()), nil
		}
		return fmt.Sprintf("Element '%s' is attached to DOM", selector), nil
	default: // "visible"
		el, elErr := timedPage.Element(selector)
		if elErr != nil {
			return fmt.Sprintf("Timeout waiting for '%s': %s", selector, elErr.Error()), nil
		}
		if err := el.WaitVisible(); err != nil {
			return fmt.Sprintf("Element '%s' found but not visible within timeout: %s", selector, err.Error()), nil
		}
		return fmt.Sprintf("Element '%s' is visible", selector), nil
	}
}

// ─── browser_scroll ─────────────────────────────────────────────────

type browserScrollHandler struct{ bctx *BrowserSessionContext }

func (h *browserScrollHandler) Name() string { return "browser_scroll" }

func (h *browserScrollHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserScrollHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_scroll",
			Description: "Scroll the page or a specific element into view.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"direction": map[string]interface{}{
						"type":        "string",
						"description": "Scroll direction.",
						"enum":        []string{"up", "down", "left", "right"},
					},
					"amount": map[string]interface{}{
						"type":        "integer",
						"description": "Number of pixels to scroll (default: 500).",
					},
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for an element to scroll into view. If provided, direction/amount are ignored.",
					},
				},
				"required": []string{"direction"},
			},
		},
	}
}

func (h *browserScrollHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	direction, _ := args["direction"].(string)
	amount := 500
	if a, ok := args["amount"].(float64); ok && int(a) > 0 {
		amount = int(a)
	}
	selector, _ := args["selector"].(string)

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	if selector != "" {
		el, elErr := page.Element(selector)
		if elErr != nil {
			return fmt.Sprintf("Element not found for selector '%s': %s", selector, elErr.Error()), nil
		}
		if err := el.ScrollIntoView(); err != nil {
			return fmt.Sprintf("Failed to scroll element into view: %s", err.Error()), nil
		}
		emitBrowserAction(h.bctx, "scroll_into_view", selector)
		return fmt.Sprintf("Scrolled element '%s' into view", selector), nil
	}

	var scrollX, scrollY int
	switch direction {
	case "up":
		scrollY = -amount
	case "down":
		scrollY = amount
	case "left":
		scrollX = -amount
	case "right":
		scrollX = amount
	}

	_, err = page.Eval(fmt.Sprintf(`() => window.scrollBy(%d, %d)`, scrollX, scrollY))
	if err != nil {
		return fmt.Sprintf("Failed to scroll: %s", err.Error()), nil
	}

	// Get new scroll position
	pos, err := page.Eval(`() => JSON.stringify({ x: window.scrollX, y: window.scrollY, maxX: document.body.scrollWidth - window.innerWidth, maxY: document.body.scrollHeight - window.innerHeight })`)
	if err != nil {
		return fmt.Sprintf("Scrolled %s by %dpx", direction, amount), nil
	}

	emitBrowserAction(h.bctx, "scroll", direction)
	return fmt.Sprintf("Scrolled %s by %dpx. Position: %s", direction, amount, pos.Value.Str()), nil
}

// ─── browser_select ─────────────────────────────────────────────────

type browserSelectHandler struct{ bctx *BrowserSessionContext }

func (h *browserSelectHandler) Name() string { return "browser_select" }

func (h *browserSelectHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserSelectHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_select",
			Description: "Select option(s) in a <select> element.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"selector": map[string]interface{}{
						"type":        "string",
						"description": "CSS selector for the <select> element.",
					},
					"values": map[string]interface{}{
						"type":        "array",
						"description": "Values to select.",
						"items":       map[string]interface{}{"type": "string"},
					},
				},
				"required": []string{"selector", "values"},
			},
		},
	}
}

func (h *browserSelectHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	selector, _ := args["selector"].(string)
	if selector == "" {
		return "", fmt.Errorf("selector is required")
	}

	valuesRaw, _ := args["values"].([]interface{})
	if len(valuesRaw) == 0 {
		return "", fmt.Errorf("values array is required")
	}

	var values []string
	for _, v := range valuesRaw {
		if s, ok := v.(string); ok {
			values = append(values, s)
		}
	}

	page, err := h.bctx.ensurePage(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	el, err := page.Element(selector)
	if err != nil {
		return fmt.Sprintf("Element not found for selector '%s': %s", selector, err.Error()), nil
	}

	if err := el.Select(values, true, rod.SelectorTypeCSSSector); err != nil {
		return fmt.Sprintf("Failed to select values in '%s': %s", selector, err.Error()), nil
	}

	emitBrowserAction(h.bctx, "select", selector)
	return fmt.Sprintf("Selected %v in '%s'", values, selector), nil
}

// ─── browser_tabs ───────────────────────────────────────────────────

type browserTabsHandler struct{ bctx *BrowserSessionContext }

func (h *browserTabsHandler) Name() string { return "browser_tabs" }

func (h *browserTabsHandler) wireBrowserEmitter(emitter *agentrt.Emitter) {
	h.bctx.Emitter = emitter
}

func (h *browserTabsHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "browser_tabs",
			Description: "Manage browser tabs: list open tabs, open a new tab, switch to a tab, or close a tab.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{
						"type":        "string",
						"description": "The tab action to perform.",
						"enum":        []string{"list", "new", "switch", "close"},
					},
					"tab_id": map[string]interface{}{
						"type":        "string",
						"description": "Target ID of the tab (for 'switch' and 'close' actions).",
					},
					"url": map[string]interface{}{
						"type":        "string",
						"description": "URL for the new tab (for 'new' action). Defaults to about:blank.",
					},
				},
				"required": []string{"action"},
			},
		},
	}
}

func (h *browserTabsHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	action, _ := args["action"].(string)

	browser, err := h.bctx.ensureBrowser(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to initialize browser: %s", err.Error()), nil
	}

	switch action {
	case "list":
		pages, err := browser.Pages()
		if err != nil {
			return fmt.Sprintf("Failed to list tabs: %s", err.Error()), nil
		}
		var lines []string
		for _, p := range pages {
			info, _ := p.Info()
			title := ""
			url := ""
			if info != nil {
				title = info.Title
				url = info.URL
			}
			active := ""
			if h.bctx.page != nil && p.TargetID == h.bctx.page.TargetID {
				active = " (active)"
			}
			lines = append(lines, fmt.Sprintf("- %s: %s — %s%s", p.TargetID, title, url, active))
		}
		return fmt.Sprintf("Open tabs (%d):\n%s", len(pages), strings.Join(lines, "\n")), nil

	case "new":
		url, _ := args["url"].(string)
		if url == "" {
			url = "about:blank"
		}
		page, err := browser.Page(proto.TargetCreateTarget{URL: url})
		if err != nil {
			return fmt.Sprintf("Failed to open new tab: %s", err.Error()), nil
		}
		h.bctx.mu.Lock()
		h.bctx.page = page
		h.bctx.pages[string(page.TargetID)] = page
		h.bctx.mu.Unlock()
		return fmt.Sprintf("Opened new tab %s at %s", page.TargetID, url), nil

	case "switch":
		tabID, _ := args["tab_id"].(string)
		if tabID == "" {
			return "", fmt.Errorf("tab_id is required for switch action")
		}
		h.bctx.mu.Lock()
		targetPage, ok := h.bctx.pages[tabID]
		h.bctx.mu.Unlock()
		if !ok {
			// Try to find by iterating pages
			pages, pErr := browser.Pages()
			if pErr != nil {
				return fmt.Sprintf("Failed to list tabs: %s", pErr.Error()), nil
			}
			for _, p := range pages {
				if string(p.TargetID) == tabID {
					targetPage = p
					h.bctx.mu.Lock()
					h.bctx.pages[tabID] = p
					h.bctx.mu.Unlock()
					break
				}
			}
			if targetPage == nil {
				return fmt.Sprintf("Tab '%s' not found", tabID), nil
			}
		}
		if _, err := targetPage.Activate(); err != nil {
			return fmt.Sprintf("Failed to switch to tab '%s': %s", tabID, err.Error()), nil
		}
		h.bctx.mu.Lock()
		h.bctx.page = targetPage
		h.bctx.mu.Unlock()
		return fmt.Sprintf("Switched to tab %s", tabID), nil

	case "close":
		tabID, _ := args["tab_id"].(string)
		if tabID == "" {
			return "", fmt.Errorf("tab_id is required for close action")
		}
		h.bctx.mu.Lock()
		targetPage, ok := h.bctx.pages[tabID]
		if ok {
			delete(h.bctx.pages, tabID)
			if h.bctx.page != nil && string(h.bctx.page.TargetID) == tabID {
				h.bctx.page = nil
			}
		}
		h.bctx.mu.Unlock()
		if targetPage != nil {
			_ = targetPage.Close()
		}
		return fmt.Sprintf("Closed tab %s", tabID), nil

	default:
		return "", fmt.Errorf("unknown action: %s (expected: list, new, switch, close)", action)
	}
}

// ─── Cookie consent auto-dismiss ────────────────────────────────────

// dismissCookieBanners attempts to click common cookie consent "Accept" buttons.
// This covers the major CMP frameworks: OneTrust, CookieBot, Didomi, IAB TCF,
// Quantcast, TrustArc, and generic patterns. Runs best-effort — errors ignored.
func dismissCookieBanners(page *rod.Page) {
	// Give consent banners a moment to appear (they often load async)
	time.Sleep(1500 * time.Millisecond)

	// Try clicking common accept/consent buttons via JavaScript.
	// We use JS instead of Rod selectors because we want to try many selectors
	// quickly without Rod's auto-wait overhead on each miss.
	_, _ = page.Eval(`() => {
		const selectors = [
			// OneTrust
			'#onetrust-accept-btn-handler',
			'.onetrust-close-btn-handler',
			// CookieBot
			'#CybotCookiebotDialogBodyLevelButtonLevelOptinAllowAll',
			'#CybotCookiebotDialogBodyButtonAccept',
			// Didomi
			'#didomi-notice-agree-button',
			'.didomi-popup-notice-buttons button:first-child',
			// Quantcast / IAB TCF
			'.qc-cmp2-summary-buttons button[mode="primary"]',
			'button.fc-cta-consent',
			'button.fc-primary-button',
			// TrustArc / Evidon
			'.trustarc-agree-btn',
			'#truste-consent-button',
			// Fandom / Wikia (matches the screenshot)
			'[data-tracking-opt-in-accept]',
			'div[class*="consent"] button[class*="accept"]',
			// Generic patterns (text-based)
			'button[id*="accept"]',
			'button[id*="consent"]',
			'button[class*="accept"]',
			'button[class*="consent"]',
			'a[id*="accept"]',
			'a[class*="accept-cookies"]',
		];
		for (const sel of selectors) {
			try {
				const el = document.querySelector(sel);
				if (el && el.offsetParent !== null) {
					el.click();
					return 'clicked: ' + sel;
				}
			} catch (e) {}
		}
		// Fallback: find buttons by visible text content
		const texts = ['I Accept', 'Accept All', 'Accept Cookies', 'Accept all cookies',
			'Allow All', 'Allow all', 'Agree', 'OK', 'Got it', 'I agree',
			'Accept & Continue', 'Consent', 'Allow Cookies'];
		const buttons = document.querySelectorAll('button, a[role="button"], [class*="btn"]');
		for (const btn of buttons) {
			const t = btn.textContent.trim();
			if (texts.some(txt => t === txt || t.toLowerCase() === txt.toLowerCase())) {
				if (btn.offsetParent !== null) {
					btn.click();
					return 'clicked by text: ' + t;
				}
			}
		}
		return 'no banner found';
	}`)

	// Brief wait for the banner dismissal animation to complete
	time.Sleep(500 * time.Millisecond)
}

// ─── Helpers ────────────────────────────────────────────────────────

func intPtr(v int) *int { return &v }

func emitBrowserAction(bctx *BrowserSessionContext, action, selector string) {
	if bctx.Emitter != nil {
		bctx.Emitter.Emit(agentrt.Event{
			Type:      agentrt.EventBrowserAction,
			SessionID: bctx.SandboxCtx.SessionID,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"action":   action,
				"selector": selector,
			},
		})
	}
}
