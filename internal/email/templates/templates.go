package templates

import (
	"bytes"
	"fmt"
	"html/template"
	"regexp"
	"strings"
	texttemplate "text/template"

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

func logoBlock(marginBottom string) string {
}

// EmailTemplate represents an email template
type EmailTemplate struct {
	Subject      string
	HTMLTemplate string
}

// Render renders the template with the given data
func (t *EmailTemplate) Render(data map[string]interface{}) (subject string, html string, err error) {
	// The subject is a plain-text header, so it renders with text/template:
	// html/template would turn "O'Brien & Co" into "O&#39;Brien &amp; Co".
	// The body stays on html/template, which escapes every value.
	subjectTmpl, err := texttemplate.New("subject").Parse(t.Subject)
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
