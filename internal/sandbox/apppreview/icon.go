package apppreview

import (
	"encoding/base64"
	"mime"
	"net/url"
	"strings"

	"github.com/go-rod/rod/lib/proto"
)

// Inspect the DOM via CDP. No script or bindings run in the customer's page.
func (p *pipe) declaredIcon() string {
	depth := 0
	doc, err := (proto.DOMGetDocument{Depth: &depth}).Call(p)
	if err != nil || doc.Root == nil {
		return ""
	}
	link, err := (proto.DOMQuerySelector{NodeID: doc.Root.NodeID, Selector: `link[rel~="icon" i][href]`}).Call(p)
	if err != nil || link.NodeID == 0 {
		return ""
	}
	attrs, err := (proto.DOMGetAttributes{NodeID: link.NodeID}).Call(p)
	if err != nil {
		return ""
	}
	for i := 0; i+1 < len(attrs.Attributes); i += 2 {
		if attrs.Attributes[i] != "href" {
			continue
		}
		href := strings.TrimSpace(attrs.Attributes[i+1])
		if strings.HasPrefix(href, "data:image/") && len(href) <= maxIconFile {
			return href
		}
		base, err := url.Parse(doc.Root.BaseURL)
		if err != nil || !p.reader.allowed(base) || href == "" || len(href) > maxURL {
			return ""
		}
		u, err := base.Parse(href)
		if err == nil && p.reader.allowed(u) {
			return u.String()
		}
	}
	return ""
}

func (p *pipe) icon(page proto.BrowserBrowserContextID) ([]byte, error) {
	declared := p.declaredIcon()
	// Tear down customer code before handling the image. Decode even ICO
	// and SVG as an inert <img> in a new, script-free blank document.
	p.session = ""
	if err := (proto.TargetDisposeBrowserContext{BrowserContextID: page}).Call(p); err != nil {
		return nil, err
	}
	if _, err := p.open(iconSize, iconSize); err != nil {
		return nil, err
	}
	alpha := 0.0
	if err := (proto.EmulationSetDefaultBackgroundColorOverride{Color: &proto.DOMRGBA{A: &alpha}}).Call(p); err != nil {
		return nil, err
	}
	fallback := p.reader.origin.String() + "/favicon.ico"
	if declared != "" && declared != fallback {
		if img, err := p.renderIcon(declared); err == nil {
			return img, nil
		}
	}
	return p.renderIcon(fallback)
}

func (p *pipe) iconData(address string) (string, error) {
	var r resource
	if strings.HasPrefix(address, "data:") {
		header, body, ok := strings.Cut(address[5:], ",")
		if !ok || len(address) > maxIconFile {
			return "", errLimit
		}
		var err error
		if strings.HasSuffix(header, ";base64") {
			header = strings.TrimSuffix(header, ";base64")
			r.body, err = base64.StdEncoding.DecodeString(body)
		} else {
			var raw string
			raw, err = url.PathUnescape(body)
			r.body = []byte(raw)
		}
		if err != nil {
			return "", errBlocked
		}
		r.mime = header
	} else {
		for {
			var err error
			r, err = p.reader.get(p.ctx, address, maxIconFile)
			if err != nil {
				return "", err
			}
			if r.location == "" {
				break
			}
			address = r.location
		}
	}
	kind, _, err := mime.ParseMediaType(r.mime)
	if err != nil || len(r.body) == 0 {
		return "", errBlocked
	}
	// Static servers sometimes have no registered MIME type for .ico.
	if kind == "application/octet-stream" && len(r.body) >= 6 && string(r.body[:4]) == "\x00\x00\x01\x00" {
		kind = "image/x-icon"
	}
	switch kind {
	case "image/png", "image/x-icon", "image/ico", "image/vnd.microsoft.icon", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/svg+xml":
	default:
		return "", errBlocked
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(r.body), nil
}

func (p *pipe) renderIcon(address string) ([]byte, error) {
	data, err := p.iconData(address)
	if err != nil {
		return nil, err
	}
	// Only an allowlisted, constant MIME type and base64 can enter this HTML.
	html := `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'"><style>body{margin:0}img{width:100%;height:100vh;object-fit:contain}</style><img src="` + data + `">`
	if err := (proto.PageSetDocumentContent{FrameID: p.mainFrame, HTML: html}).Call(p); err != nil {
		return nil, err
	}
	result, err := (proto.RuntimeEvaluate{
		Expression:   `document.images[0].decode().then(() => document.images[0].naturalWidth > 0)`,
		AwaitPromise: true, ReturnByValue: true, Silent: true,
	}).Call(p)
	if err != nil || result.ExceptionDetails != nil || result.Result == nil || !result.Result.Value.Bool() {
		return nil, errCapture
	}
	return p.pixels(true)
}
