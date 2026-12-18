package api

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Content-Security-Policy blocks inline scripts, so one in index.html
// silently does nothing. That is how the crawler summary once flashed on
// screen before the app loaded.
func TestIndexHTMLHasNoInlineScripts(t *testing.T) {
	page, err := os.ReadFile("../../static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range regexp.MustCompile(`(?i)<script\b[^>]*>`).FindAllString(string(page), -1) {
		if !strings.Contains(tag, "src=") {
			t.Errorf("inline script %q is blocked by the Content-Security-Policy", tag)
		}
	}
}

func TestPageSummaryIsHiddenByCSS(t *testing.T) {
	css, err := os.ReadFile("../../static/css/style.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\.page-summary \{ display: none; \}`).Match(css) {
		t.Error("style.css must hide .page-summary without relying on a script")
	}
}
