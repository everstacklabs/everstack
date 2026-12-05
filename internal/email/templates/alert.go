package templates

import "github.com/everstacklabs/everstack/internal/email/types"

var alertTemplates = map[types.EmailType]*EmailTemplate{
	types.EmailTypeAlert: {
		Subject: `{{.subject_line}}`,
		HTMLTemplate: noticeLayout(notice{
			Title:   "Alert notification",
			Heading: `{{.headline}}`,
			Rows: row("Alert", "alert_name") + row("Severity", "severity") +
				`{{range .fields}}<tr>` + lcLabel + `{{.Name}}</td>` + lcValue + `{{.Value}}</td></tr>{{end}}`,
			Body:   optPara("subject") + `{{if .test}}` + para("This email target is configured correctly and receiving alerts.") + `{{end}}`,
			Button: `{{if .console_url}}` + primaryButton("{{.console_url}}", "Open in Everstack") + `{{else}}` + primaryButton("{{.cloud_url}}", "Open in Everstack") + `{{end}}`,
			Footer: footer(`You are receiving this because this address is a notification target for alerts in Everstack. Questions? Reply to this email or write to ` + supportMailto + `.`),
		}),
	},
}
