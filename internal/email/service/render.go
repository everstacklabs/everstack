package service

import (
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/email/config"
	"github.com/everstacklabs/everstack/internal/email/templates"
	"github.com/everstacklabs/everstack/internal/email/types"
)

// Preview is one example of an email variant, built through the same data
// builder its Send method uses, so a preview shows exactly what a customer
// gets. Used by the render tests and services/email/cmd/preview.
type Preview struct {
	Name string // file-safe, e.g. "plan-changed"
	Type types.EmailType
	Data map[string]interface{}
	// From overrides the sender (an invitation is sent as the inviter).
	From string
	// Note marks a template kept as is (dead, or owned by another change).
	Note string
}

// RenderedPreview is a Preview rendered as SendEmail renders it.
type RenderedPreview struct {
	Preview
	Subject, HTML, From, ReplyTo string
}

// RenderPreview fills the same defaults SendEmail does, renders the template
// and resolves the sender.
func RenderPreview(cfg *config.Config, p Preview) (RenderedPreview, error) {
	tpl, err := templates.GetTemplate(p.Type)
	if err != nil {
		return RenderedPreview{}, err
	}
	data := make(map[string]interface{}, len(p.Data)+6)
	for k, v := range p.Data {
		data[k] = v
	}
	fillDefaults(cfg, data)
	subject, html, err := tpl.Render(data)
	if err != nil {
		return RenderedPreview{}, fmt.Errorf("%s: %w", p.Name, err)
	}
	sender := cfg.SenderFor(p.Type)
	from := sender.FromAddress()
	if p.From != "" {
		from = p.From
	}
	return RenderedPreview{Preview: p, Subject: subject, HTML: html, From: from, ReplyTo: sender.ReplyTo}, nil
}

// FormatNoticeTime renders an instant for billing copy, always in UTC:
// "Oct 4, 2026 at 6:32 PM UTC".
func FormatNoticeTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("Jan 2, 2006 at 3:04 PM UTC")
}
