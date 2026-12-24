package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
)

// The addresses below are from the documentation ranges (made up).

func reportRequest(remoteAddr, forwardedFor string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v0/e/some-event/report", strings.NewReader(`{"reason":"Something is wrong"}`))
	r.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		r.Header.Set("X-Forwarded-For", forwardedFor)
	}
	return r
}

func TestReportSender(t *testing.T) {
	behindRouter := reportSender(reportRequest("10.1.2.3:4567", "203.0.113.7"))

	same := map[string]*http.Request{
		"another router, same visitor":        reportRequest("10.9.9.9:1111", "203.0.113.7"),
		"a header the visitor added in front": reportRequest("10.1.2.3:4567", "198.51.100.99, 203.0.113.7"),
		"spaces":                              reportRequest("10.1.2.3:4567", " 198.51.100.99 ,  203.0.113.7 "),
		"local peer":                          reportRequest("127.0.0.1:4567", "203.0.113.7"),
		"direct, no router":                   reportRequest("203.0.113.7:9999", ""),
	}
	for name, r := range same {
		if got := reportSender(r); got != behindRouter {
			t.Errorf("%s: sender %q, want the same as behind the router (%q)", name, got, behindRouter)
		}
	}

	different := map[string]*http.Request{
		"another visitor":                    reportRequest("10.1.2.3:4567", "203.0.113.8"),
		"a public peer that names somebody":  reportRequest("198.51.100.5:4567", "203.0.113.7"),
		"a private peer without the header":  reportRequest("10.1.2.3:4567", ""),
		"a private peer with an empty entry": reportRequest("10.1.2.3:4567", "203.0.113.7, "),
	}
	for name, r := range different {
		if got := reportSender(r); got == behindRouter {
			t.Errorf("%s: counted as the same sender", name)
		}
	}

	// the address itself never leaves the function
	if strings.Contains(behindRouter, "203") || len(behindRouter) != 16 {
		t.Errorf("sender = %q, want a short hash", behindRouter)
	}
}

func TestReportLimits(t *testing.T) {
	l := &reportLimits{seen: map[string][]time.Time{}}
	start := time.Date(2099, 1, 1, 12, 0, 0, 0, time.UTC)
	hourly := reportLimit{key: "sender:a", max: 2, window: time.Hour}
	daily := reportLimit{key: "sender:a:page:1", max: 1, window: 24 * time.Hour}

	if !l.room(start, hourly, daily) {
		t.Fatal("no room for the first report")
	}
	l.count(start, hourly, daily)
	if l.room(start.Add(time.Minute), hourly, daily) {
		t.Error("room for a second report about the same page within a day")
	}
	// another page, same sender: the hourly limit still has room for one
	other := reportLimit{key: "sender:a:page:2", max: 1, window: 24 * time.Hour}
	if !l.room(start.Add(time.Minute), hourly, other) {
		t.Fatal("no room for a report about another page")
	}
	l.count(start.Add(time.Minute), hourly, other)
	third := reportLimit{key: "sender:a:page:3", max: 1, window: 24 * time.Hour}
	if l.room(start.Add(2*time.Minute), hourly, third) {
		t.Error("room for a third report within the hour")
	}
	// somebody else is not held back
	if !l.room(start.Add(2*time.Minute), reportLimit{key: "sender:b", max: 2, window: time.Hour}) {
		t.Error("another sender is held back")
	}
	// an hour later the hourly limit has room again, the daily one has not
	later := start.Add(time.Hour + 2*time.Minute)
	if !l.room(later, hourly, third) {
		t.Error("no room after the hour has passed")
	}
	if l.room(later, hourly, daily) {
		t.Error("room about the same page before the day has passed")
	}
	// a day later everything is forgotten
	if !l.room(start.Add(25*time.Hour), hourly, daily) {
		t.Error("no room after the day has passed")
	}
	if _, kept := l.seen[hourly.key]; kept {
		t.Error("an emptied key is still remembered")
	}
}

func TestCleanReportText(t *testing.T) {
	for in, want := range map[string]string{
		"  hello  ":             "hello",
		"line one\r\nline two":  "line one\nline two",
		"a\x00b\x1bc":           "abc",
		"tab\there":             "tab\there",
		"\n\n  \t ":             "",
		"zażółć gęślą jaźń 日本語": "zażółć gęślą jaźń 日本語",
	} {
		if got := cleanReportText(in); got != want {
			t.Errorf("cleanReportText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsSiteAdmin(t *testing.T) {
	cfg := &config.Config{AutoOrganiserIDs: []uint{3, 7}}
	if !IsSiteAdmin(cfg, 7) || IsSiteAdmin(cfg, 4) || IsSiteAdmin(cfg, 0) {
		t.Error("IsSiteAdmin does not follow AUTO_ORGANISERS_IDS")
	}
	if IsSiteAdmin(&config.Config{}, 1) {
		t.Error("somebody is on the team though nobody is listed")
	}
}

// Until the startup steps have made the table and the column, the form says
// so and touches nothing (the config has no database here: a query would
// panic).
func TestReportForm_OffUntilTheTableIsThere(t *testing.T) {
	SetReportsReady(false)
	rec := httptest.NewRecorder()
	CreateEventReportHandler(&config.Config{})(rec, reportRequest("10.1.2.3:4567", "203.0.113.7"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}

	// and nobody gets at the team's routes without signing in
	for name, h := range map[string]http.HandlerFunc{
		"list":      ListEventReportsHandler(&config.Config{}),
		"remove":    DeleteEventReportHandler(&config.Config{}),
		"take down": SetEventTakedownHandler(&config.Config{}),
	} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/api/v0/reports", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a login: status %d, want 401", name, rec.Code)
		}
	}
}
