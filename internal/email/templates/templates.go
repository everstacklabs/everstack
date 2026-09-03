package templates

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"

	"github.com/everstacklabs/everstack/internal/email/types"
)

// init prepends darkModeStyleBlock to every template's <head> so callers
// don't have to think about it. Templates that have no <head> are left alone.
func init() {
	for _, tmpl := range emailTemplates {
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
