package templates

import (
	"bytes"
	"fmt"
	"html/template"
	"regexp"
	"strings"

	"github.com/everstacklabs/everstack/internal/email/types"
)

// init prepends darkModeStyleBlock to every template's <head> so callers
// don't have to think about it. Templates that have no <head> are left alone.
func init() {
	for typ, tmpl := range accountTemplates {
		emailTemplates[typ] = tmpl
	}
	for _, tmpl := range emailTemplates {
		tmpl.HTMLTemplate = logoTag.ReplaceAllStringFunc(tmpl.HTMLTemplate, func(tag string) string {
			return logoBlock(logoTag.FindStringSubmatch(tag)[1])
		})
		if !strings.Contains(tmpl.HTMLTemplate, "<head>") {
			continue
		}
		tmpl.HTMLTemplate = strings.Replace(
			tmpl.HTMLTemplate,
			"<head>",
			"<head>"+darkModeStyleBlock,
			1,
		)
	}
}

// logoTag matches the logo every template writes. init replaces each with
// logoBlock, keeping its bottom margin.
var logoTag = regexp.MustCompile(`<img src="\{\{\.logo_url\}\}" alt="Everstack" style="height: 40px; margin-bottom: (\d+)px;">`)

// logoBlock renders the logo so it reads on light and dark backgrounds.
//
// logo_url is the dark wordmark on a transparent background. It sits on a
// small white chip whose colour is pinned with a background-image gradient:
// clients that recolour emails for dark mode without honouring
// prefers-color-scheme (the Gmail apps, Outlook.com) recolour background
// colours but leave background images alone, so the dark wordmark keeps a
// light backdrop there.
//
// When logo_dark_url (a light wordmark) is set, clients that do honour
// prefers-color-scheme (Apple Mail, iOS Mail, Outlook for Mac) drop the chip
// and swap to it via darkModeStyleBlock. A custom logo_url without a dark
// variant keeps its chip in dark mode instead.
func logoBlock(marginBottom string) string {
}

// EmailTemplate represents an email template
type EmailTemplate struct {
	Subject      string
	HTMLTemplate string
}

// Render renders the template with the given data
func (t *EmailTemplate) Render(data map[string]interface{}) (subject string, html string, err error) {
	if err != nil {
		return "", "", fmt.Errorf("failed to parse subject template: %w", err)
	}
	var subjectBuf bytes.Buffer
	if err := subjectTmpl.Execute(&subjectBuf, data); err != nil {
		return "", "", fmt.Errorf("failed to execute subject template: %w", err)
	}

	// Render HTML
	htmlTmpl, err := template.New("html").Parse(t.HTMLTemplate)
	if err != nil {
		return "", "", fmt.Errorf("failed to parse HTML template: %w", err)
	}
	var htmlBuf bytes.Buffer
	if err := htmlTmpl.Execute(&htmlBuf, data); err != nil {
		return "", "", fmt.Errorf("failed to execute HTML template: %w", err)
	}

}

// GetTemplate returns the template for a given email type
func GetTemplate(emailType types.EmailType) (*EmailTemplate, error) {
	template, ok := emailTemplates[emailType]
	if !ok {
		return nil, fmt.Errorf("unknown email type: %s", emailType)
	}
	return template, nil
}

var emailTemplates = map[types.EmailType]*EmailTemplate{}
