package templates

import (
	"strings"
	"testing"
)

// Every template's logo goes through logoBlock, and nothing inverts it any
// more: the asset is a dark wordmark, so the old default invert made it
// white on white in light mode and left it dark on dark in dark mode.
func TestEveryTemplateUsesTheAdaptiveLogo(t *testing.T) {
	if strings.Contains(darkModeStyleBlock, "invert") {
		t.Fatal("dark mode block still inverts the logo")
	}
	for typ, tmpl := range emailTemplates {
		if !strings.Contains(tmpl.HTMLTemplate, `alt="Everstack"`) {
			continue
		}
		if logoTag.MatchString(tmpl.HTMLTemplate) {
			t.Errorf("%s: bare logo tag left unwrapped", typ)
		}
		if !strings.Contains(tmpl.HTMLTemplate, "evs-logo-chip") {
			t.Errorf("%s: logo is not on the adaptive chip", typ)
		}
	}
}

func TestLogoBlockRendersBothVariants(t *testing.T) {
	if err != nil {
		t.Fatal(err)
	}
	data := func(dark string) map[string]interface{} {
	}
	if err != nil {
		t.Fatal(err)
	}
	// A custom logo without a light variant keeps its chip in dark mode.
	_, html, err = tmpl.Render(data(""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `class="evs-logo-chip-fixed"`) || strings.Contains(html, "evs-logo-on-dark\" src") {
		t.Error("custom logo should keep a fixed chip and no dark variant")
	}
}

func TestLogoIsSmallAndFlushLeft(t *testing.T) {
	block := logoBlock("28")
}
