package executors

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type pagination struct {
	mode, parameter, itemsPath, cursorPath string
	start, max, count                      int
	seen                                   map[string]bool
	items                                  []any
	limited                                bool
}

func newPagination(n *engine.GraphNode, plan *requestPlan) (*pagination, error) {
	if n.Config["pagination"] == nil {
		return nil, nil
	}
	cfg, ok := n.Config["pagination"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid pagination settings")
	}
	node := engine.GraphNode{Config: cfg}
	mode := node.GetConfigString("mode")
	if mode == "" || mode == "none" {
		return nil, nil
	}
	if plan.method != "GET" || plan.webhook {
		return nil, fmt.Errorf("pagination requires a GET request")
	}
	p := &pagination{mode: mode, parameter: strings.TrimSpace(node.GetConfigString("parameter")), itemsPath: strings.TrimSpace(node.GetConfigString("itemsPath")), cursorPath: strings.TrimSpace(node.GetConfigString("cursorPath")), start: node.GetConfigInt("startPage"), max: node.GetConfigInt("maxPages"), items: []any{}, seen: map[string]bool{}}
	if cfg["startPage"] == nil {
		p.start = 1
	}
	if cfg["maxPages"] == nil {
		p.max = 5
	}
	if p.parameter == "" || p.max < 1 || p.max > 20 || p.start < 0 || p.start > 1000000 {
		return nil, fmt.Errorf("pagination requires a query parameter, start page 0 to 1000000 and a limit of 1 to 20 pages")
	}
	switch mode {
	case "page":
		p.set(plan.endpoint, strconv.Itoa(p.start))
	case "cursor":
		if p.cursorPath == "" {
			return nil, fmt.Errorf("choose a response path for the next cursor")
		}
		if cursor := plan.endpoint.Query().Get(p.parameter); cursor != "" {
			p.seen[cursor] = true
		}
	default:
		return nil, fmt.Errorf("unknown pagination mode")
	}
	return p, nil
}

// Treat response cursors as opaque query values. A server cannot supply a
// different origin or a new path for the next authenticated request.
func (p *pagination) set(endpoint *url.URL, value string) {
	query := endpoint.Query()
	query.Set(p.parameter, value)
	endpoint.RawQuery = query.Encode()
}

func (p *pagination) collect(body []byte, endpoint *url.URL) (bool, error) {
	p.count++
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return false, fmt.Errorf("page %d did not return JSON", p.count)
	}
	value, _ := contract.LookupPath(doc, p.itemsPath)
	rows, ok := value.([]any)
	if !ok {
		return false, fmt.Errorf("expected an array at %q on page %d", p.itemsPath, p.count)
	}
	if len(p.items)+len(rows) > maxItems {
		return false, fmt.Errorf("pagination exceeds %d items", maxItems)
	}
	p.items = append(p.items, rows...)
	next := strconv.Itoa(p.start + p.count)
	if p.mode == "cursor" {
		cursor, found := contract.LookupPath(doc, p.cursorPath)
		if !found || cursor == nil || cursor == "" {
			return false, nil
		}
		switch cursor.(type) {
		case string, float64:
			next = engine.Text(cursor)
		default:
			return false, fmt.Errorf("expected a string or number cursor on page %d", p.count)
		}
		if len(next) > 8192 || p.seen[next] {
			return false, fmt.Errorf("invalid or repeated cursor on page %d", p.count)
		}
		p.seen[next] = true
	} else if len(rows) == 0 {
		return false, nil
	}
	if p.count >= p.max {
		p.limited = true
		return false, nil
	}
	p.set(endpoint, next)
	return true, nil
}
