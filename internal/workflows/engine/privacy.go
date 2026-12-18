package engine

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/secretlog"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
)

// RunPrivacy keeps credentials available to the running graph without
// retaining them as reusable request metadata, event previews or ledger
// fields. Build once per invocation. All methods are safe for concurrent use.
type RunPrivacy struct {
	headers map[string]bool
	exact   map[string]bool
	replace *strings.Replacer
}

func NewRunPrivacy(graph *Graph, metadata map[string]string) *RunPrivacy {
	p := &RunPrivacy{headers: map[string]bool{}, exact: map[string]bool{}}
	credentialTypes := map[string]string{}
	if graph != nil {
		for _, n := range graph.Nodes {
			cfg := n.Config
			if n.Type == "agentTool" && n.GetConfigString("kind") == "httpRequest" {
				cfg, _ = n.Config["settings"].(map[string]any)
			}
			if auth, ok := cfg["authentication"].(map[string]any); ok {
				if key, ok := auth["metadataKey"].(string); ok && key != "" {
					p.headers[strings.ToLower(key)] = true
					if kind, _ := auth["type"].(string); kind == "basic" {
						credentialTypes[key] = kind
					}
					if header, _ := auth["header"].(string); header != "" {
						p.headers[strings.ToLower(header)] = true
					}
				}
			}
			if n.Type == "auth" {
				if name := n.GetConfigString("headerName"); name != "" {
					p.headers[strings.ToLower(name)] = true
				}
			}
		}
	}
	for k, v := range metadata {
		if v == "" || (!p.private(k) && secretlog.ScrubCredentials(v) == v) {
			continue
		}
		for _, form := range contract.CredentialForms(credentialTypes[k], v) {
			p.exact[form] = true
		}
	}
	var keys []string
	for k := range p.exact {
		if len(k) >= 6 {
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		p.replace = contract.Redactor(keys)
	}
	return p
}

var headerChars = strings.NewReplacer("-", "", "_", "", ".", "", " ", "")

func (p *RunPrivacy) private(key string) bool {
	name := strings.ToLower(strings.TrimSpace(key))
	if p.headers[name] {
		return true
	}
	name = headerChars.Replace(name)
	switch name {
	case "auth", "pwd", "bearer", "credential", "credentials", "claims", "jwt", "sessioncookie", "xauth", "xkey":
		return true
	}
	for _, suffix := range []string{"authorization", "cookie", "apikey", "accesskey", "privatekey", "licensekey", "secret", "secretkey", "password", "passwd", "token", "signature"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// Metadata drops credential-bearing entries rather than substituting text
// that could be mistaken for a valid token on replay.
func (p *RunPrivacy) Metadata(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	filtered := make(map[string]string, len(source))
	for k, v := range source {
		if !p.private(k) && p.Text(v) == v {
			filtered[k] = v
		}
	}
	return filtered
}

func (p *RunPrivacy) Text(s string) string {
	if s == "" {
		return ""
	}
	if p.exact[s] {
		return "[redacted]"
	}
	if p.replace != nil {
		s = p.replace.Replace(s)
	}
	return secretlog.ScrubCredentials(s)
}

func (p *RunPrivacy) clean(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if p.private(key) {
				v[key] = "[redacted]"
			} else {
				v[key] = p.clean(item)
			}
		}
	case []any:
		for i, item := range v {
			v[i] = p.clean(item)
		}
	case string:
		return p.Text(v)
	}
	return value
}

// JSON operates on a detached copy, preserving numeric identifiers and the
// in-memory outputs used for expressions and downstream actions.
func (p *RunPrivacy) JSON(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var data any
	if err := dec.Decode(&data); err != nil {
		return []byte("null")
	}
	safe, err := json.Marshal(p.clean(data))
	if err != nil {
		return []byte("null")
	}
	return safe
}

// Previews, audio and raw tool results are intended for the caller. Keep
// large or sensitive payloads out of operational node logs.
func (p *RunPrivacy) LogData(data map[string]string) map[string]string {
	out := make(map[string]string, len(data))
	for k, v := range data {
		switch k {
		case "output_preview", "input_preview", "audio", "output_json", "tool_args", "tool_result", "tool_calls_json":
			continue
		}
		if !p.private(k) && len(v) <= 512 {
			out[k] = p.Text(v)
		}
	}
	return out
}
