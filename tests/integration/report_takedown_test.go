package integration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sreday/cfp.ninja/pkg/api"
	"github.com/sreday/cfp.ninja/pkg/conf42"
	"github.com/sreday/cfp.ninja/pkg/models"
	"github.com/sreday/cfp.ninja/pkg/server"
	"github.com/sreday/cfp.ninja/pkg/tasks"
)

// "Report this page" and the site team's takedown switch.
//
// Every reporter in these tests is made up (example.com addresses, addresses
// from the documentation ranges).

const (
	reportContact = "reporter@example.com"
	reportSender1 = "203.0.113.10"
	reportSender2 = "203.0.113.20"
)

// reportCleanup removes what these tests made and forgets the counted senders.
func reportCleanup() {
	db := testConfig.DB
	api.ResetReportLimits()
	db.Exec("DELETE FROM event_reports")
	var ids []uint
	db.Unscoped().Model(&models.Event{}).Where("slug LIKE ?", "report-test-%").Pluck("id", &ids)
	if len(ids) == 0 {
		return
	}
	db.Unscoped().Where("event_id IN ?", ids).Delete(&models.Proposal{})
	db.Where("event_id IN ?", ids).Delete(&models.EventSlugAlias{})
	db.Exec("DELETE FROM event_organizers WHERE event_id IN ?", ids)
	db.Unscoped().Where("id IN ?", ids).Delete(&models.Event{})
}

// asSiteTeam makes userAdmin a member of the site's team for one test (the
// user ids in AUTO_ORGANISERS_IDS).
func asSiteTeam(t *testing.T) {
	t.Helper()
	before := testConfig.AutoOrganiserIDs
	testConfig.AutoOrganiserIDs = []uint{userAdmin.ID}
	t.Cleanup(func() { testConfig.AutoOrganiserIDs = before })
}

// reportEvent creates an open public event owned by the given user.
func reportEvent(token, slug, name string) *EventResponse {
	now := time.Now()
	e := createTestEvent(token, EventInput{
		Name:       name,
		Slug:       slug,
		Location:   "Reportville",
		Country:    "ZW",
		StartDate:  now.AddDate(0, 2, 0).Format(time.RFC3339),
		EndDate:    now.AddDate(0, 2, 1).Format(time.RFC3339),
		Tags:       "report-test-tag",
		CFPOpenAt:  now.AddDate(0, 0, -1).Format(time.RFC3339),
		CFPCloseAt: now.AddDate(0, 1, 0).Format(time.RFC3339),
	})
	updateCFPStatus(token, e.ID, "open")
	return e
}

// sendReport posts a report as the given sender (the last X-Forwarded-For
// entry, as a platform router adds it).
func sendReport(slug string, body map[string]string, sender string) *http.Response {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, testServer.URL+"/api/v0/e/"+slug+"/report", bytes.NewReader(raw))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if sender != "" {
		req.Header.Set("X-Forwarded-For", "198.51.100.1, "+sender)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	return resp
}

func reportRows(eventID uint) []models.EventReport {
	var rows []models.EventReport
	testConfig.DB.Where("event_id = ?", eventID).Order("id").Find(&rows)
	return rows
}

func takeDown(t *testing.T, eventID uint, down bool, token string) *http.Response {
	t.Helper()
	return doPut("/api/v0/events/"+uintToStr(eventID)+"/takedown", map[string]bool{"down": down}, token)
}

// The startup steps add the table and the column when they are missing and
// leave everything else as it was (production never runs the full
// auto-migrate).
func TestEnsureEventReports_AddsTableAndColumnKeepsTheRest(t *testing.T) {
	db := testConfig.DB
	defer api.SetReportsReady(true)

	type snapshot struct {
		Users, Events, Proposals int64
		EventsSum                string
	}
	take := func() snapshot {
		var s snapshot
		db.Model(&models.User{}).Count(&s.Users)
		db.Unscoped().Model(&models.Event{}).Count(&s.Events)
		db.Unscoped().Model(&models.Proposal{}).Count(&s.Proposals)
		// every event row, every column but the new one
		db.Raw(`SELECT COALESCE(md5(string_agg(md5((to_jsonb(e) - 'taken_down_at')::text), '' ORDER BY e.id)), '') FROM events e`).Scan(&s.EventsSum)
		return s
	}
	before := take()

	if err := db.Migrator().DropTable(&models.EventReport{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if err := db.Exec("ALTER TABLE events DROP COLUMN IF EXISTS taken_down_at").Error; err != nil {
		t.Fatalf("drop column: %v", err)
	}
	if server.ReportsReady(db, testConfig.Logger) {
		t.Fatal("reports count as ready without the table and the column")
	}

	server.EnsureEventReportsTable(db, testConfig.Logger)
	server.EnsureEventTakenDownColumn(db, testConfig.Logger)
	if !db.Migrator().HasTable(&models.EventReport{}) {
		t.Fatal("event_reports not created")
	}
	if !db.Migrator().HasColumn(&models.Event{}, "taken_down_at") {
		t.Fatal("events.taken_down_at not added")
	}
	if !server.ReportsReady(db, testConfig.Logger) {
		t.Fatal("reports are not ready after the startup steps")
	}

	// every existing event is live, and nothing else moved
	var down int64
	db.Unscoped().Model(&models.Event{}).Where("taken_down_at IS NOT NULL").Count(&down)
	if down != 0 {
		t.Errorf("%d events are taken down right after the column was added", down)
	}
	if after := take(); after != before {
		t.Errorf("existing data changed: %+v -> %+v", before, after)
	}

	// a report can be stored, and a second run keeps it
	row := models.EventReport{EventID: eventGopherCon.ID, Reason: "made-up report"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("insert a report: %v", err)
	}
	server.EnsureEventReportsTable(db, testConfig.Logger)
	server.EnsureEventTakenDownColumn(db, testConfig.Logger)
	var kept int64
	db.Model(&models.EventReport{}).Where("id = ?", row.ID).Count(&kept)
	if kept != 1 {
		t.Errorf("report rows after the second run: %d, want 1", kept)
	}
	db.Delete(&row)
	if after := take(); after != before {
		t.Errorf("existing data changed by the second run: %+v -> %+v", before, after)
	}
}

func TestReportPage_StoresAReport(t *testing.T) {
	reportCleanup()
	defer reportCleanup()
	event := reportEvent(otherToken, "report-test-store", "Report Test Store 2099")
	testConfig.DB.Create(&models.EventSlugAlias{Slug: "report-test-old-name", EventID: event.ID})

	// no login, no contact
	resp := sendReport(event.Slug, map[string]string{"reason": "  This is not a real conference.  "}, reportSender1)
	assertStatus(t, resp, http.StatusCreated)
	var said map[string]string
	if err := parseJSON(resp, &said); err != nil || said["message"] == "" {
		t.Fatalf("answer = %v (%v)", said, err)
	}

	// with a contact, through the event's old address
	resp = sendReport("report-test-old-name", map[string]string{"reason": "Copied from our site.", "contact": reportContact}, reportSender2)
	assertStatus(t, resp, http.StatusCreated)
	resp.Body.Close()

	rows := reportRows(event.ID)
	if len(rows) != 2 {
		t.Fatalf("stored %d reports, want 2", len(rows))
	}
	if rows[0].Reason != "This is not a real conference." || rows[0].Contact != "" {
		t.Errorf("first report stored as %q / %q", rows[0].Reason, rows[0].Contact)
	}
	if rows[1].Reason != "Copied from our site." || rows[1].Contact != reportContact {
		t.Errorf("second report stored as %q / %q", rows[1].Reason, rows[1].Contact)
	}

	// control characters (the database refuses a NUL) are dropped, line breaks stay
	api.ResetReportLimits()
	resp = sendReport(event.Slug, map[string]string{"reason": "First line\r\nsecond\x00 line"}, reportSender1)
	assertStatus(t, resp, http.StatusCreated)
	resp.Body.Close()
	if rows = reportRows(event.ID); len(rows) != 3 || rows[2].Reason != "First line\nsecond line" {
		t.Errorf("report with control characters: %d rows, last stored as %q", len(rows), rows[len(rows)-1].Reason)
	}
}

func TestReportPage_RefusesWhatItShould(t *testing.T) {
	reportCleanup()
	defer reportCleanup()
	event := reportEvent(otherToken, "report-test-refuse", "Report Test Refuse 2099")

	// the field people never see: the same friendly answer, nothing kept
	resp := sendReport(event.Slug, map[string]string{"reason": "Buy cheap watches", "subject": "hello"}, reportSender1)
	assertStatus(t, resp, http.StatusCreated)
	resp.Body.Close()
	if n := len(reportRows(event.ID)); n != 0 {
		t.Errorf("a form bot's report was stored (%d rows)", n)
	}

	for name, tc := range map[string]struct {
		slug   string
		body   map[string]string
		status int
	}{
		"no reason":       {event.Slug, map[string]string{"reason": "   "}, http.StatusBadRequest},
		"too short":       {event.Slug, map[string]string{"reason": "no"}, http.StatusBadRequest},
		"too long":        {event.Slug, map[string]string{"reason": strings.Repeat("a", 2001)}, http.StatusBadRequest},
		"bad contact":     {event.Slug, map[string]string{"reason": "Something is wrong", "contact": "not-an-address"}, http.StatusBadRequest},
		"named contact":   {event.Slug, map[string]string{"reason": "Something is wrong", "contact": "Someone <" + reportContact + ">"}, http.StatusBadRequest},
		"unknown event":   {"report-test-missing", map[string]string{"reason": "Something is wrong"}, http.StatusNotFound},
		"draft event":     {eventDraftEvent.Slug, map[string]string{"reason": "Something is wrong"}, http.StatusNotFound},
		"longest allowed": {event.Slug, map[string]string{"reason": strings.Repeat("a", 2000)}, http.StatusCreated},
	} {
		resp := sendReport(tc.slug, tc.body, reportSender2)
		body := readBody(resp)
		if resp.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, resp.StatusCode, tc.status, body)
		}
		if strings.Contains(body, "not-an-address") || strings.Contains(body, reportContact) {
			t.Errorf("%s: the answer repeats the contact: %s", name, body)
		}
	}
	if n := len(reportRows(event.ID)); n != 1 {
		t.Errorf("stored %d reports, want only the longest allowed one", n)
	}

	// not JSON
	req, _ := http.NewRequest(http.MethodPost, testServer.URL+"/api/v0/e/"+event.Slug+"/report", strings.NewReader("reason=hello"))
	plain, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, plain, http.StatusBadRequest)
	plain.Body.Close()
}

func TestReportPage_Limits(t *testing.T) {
	reportCleanup()
	defer reportCleanup()
	first := reportEvent(otherToken, "report-test-limit-a", "Report Test Limit A 2099")
	second := reportEvent(otherToken, "report-test-limit-b", "Report Test Limit B 2099")
	third := reportEvent(otherToken, "report-test-limit-c", "Report Test Limit C 2099")
	ok := map[string]string{"reason": "Something is wrong"}
	post := func(slug, sender string) int {
		resp := sendReport(slug, ok, sender)
		resp.Body.Close()
		return resp.StatusCode
	}

	// one sender, one page: two a day
	for i := 1; i <= 2; i++ {
		if got := post(first.Slug, reportSender1); got != http.StatusCreated {
			t.Fatalf("report %d about one page: status %d", i, got)
		}
	}
	if got := post(first.Slug, reportSender1); got != http.StatusTooManyRequests {
		t.Errorf("third report about one page from one sender: status %d, want 429", got)
	}
	// somebody else is not held back by that
	if got := post(first.Slug, reportSender2); got != http.StatusCreated {
		t.Errorf("another sender: status %d, want 201", got)
	}
	// one sender, all pages together: five an hour
	for i, slug := range []string{second.Slug, second.Slug, third.Slug} {
		if got := post(slug, reportSender1); got != http.StatusCreated {
			t.Fatalf("report %d of the hour: status %d", i+3, got)
		}
	}
	if got := post(third.Slug, reportSender1); got != http.StatusTooManyRequests {
		t.Errorf("sixth report of the hour from one sender: status %d, want 429", got)
	}
	if n := len(reportRows(first.ID)) + len(reportRows(second.ID)) + len(reportRows(third.ID)); n != 6 {
		t.Errorf("stored %d reports, want 6", n)
	}

	// a page with twenty reports takes no more, whoever asks
	api.ResetReportLimits()
	testConfig.DB.Exec("DELETE FROM event_reports")
	for i := 0; i < 20; i++ {
		testConfig.DB.Create(&models.EventReport{EventID: first.ID, Reason: "made-up report"})
	}
	if got := post(first.Slug, reportSender2); got != http.StatusTooManyRequests {
		t.Errorf("21st report about one page: status %d, want 429", got)
	}
	if got := post(second.Slug, reportSender2); got != http.StatusCreated {
		t.Errorf("a report about another page: status %d, want 201", got)
	}

	// two hundred reports in a day, all pages together, and the form rests
	api.ResetReportLimits()
	testConfig.DB.Exec("DELETE FROM event_reports")
	filler := make([]models.EventReport, 200)
	for i := range filler {
		filler[i] = models.EventReport{EventID: 4000000 + uint(i), Reason: "made-up report"}
	}
	if err := testConfig.DB.Create(&filler).Error; err != nil {
		t.Fatalf("filler reports: %v", err)
	}
	if got := post(third.Slug, reportSender2); got != http.StatusTooManyRequests {
		t.Errorf("report 201 of the day: status %d, want 429", got)
	}
	// yesterday's reports do not count
	testConfig.DB.Exec("UPDATE event_reports SET created_at = ?", time.Now().Add(-25*time.Hour))
	if got := post(third.Slug, reportSender2); got != http.StatusCreated {
		t.Errorf("a report after a quiet day: status %d, want 201", got)
	}
}

func TestReports_OnlyForTheSiteTeam(t *testing.T) {
	reportCleanup()
	defer reportCleanup()
	asSiteTeam(t)
	event := reportEvent(otherToken, "report-test-team", "Report Test Team 2099")
	resp := sendReport(event.Slug, map[string]string{"reason": "Looks like a scam.", "contact": reportContact}, reportSender1)
	assertStatus(t, resp, http.StatusCreated)
	resp.Body.Close()
	report := reportRows(event.ID)[0]

	// nobody but the team: not signed in, a speaker, the event's own organiser
	for name, token := range map[string]string{"speaker": speakerToken, "organiser": otherToken} {
		for what, resp := range map[string]*http.Response{
			"list":      doAuthGet("/api/v0/reports", token),
			"remove":    doDelete("/api/v0/reports/"+uintToStr(report.ID), token),
			"take down": takeDown(t, event.ID, true, token),
		} {
			body := readBody(resp)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s, %s: status %d, want 403", name, what, resp.StatusCode)
			}
			if strings.Contains(body, reportContact) || strings.Contains(body, "scam") {
				t.Errorf("%s, %s: the answer shows the report: %s", name, what, body)
			}
		}
	}
	for what, resp := range map[string]*http.Response{
		"list":      doGet("/api/v0/reports"),
		"remove":    doDelete("/api/v0/reports/"+uintToStr(report.ID), ""),
		"take down": takeDown(t, event.ID, true, ""),
	} {
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("not signed in, %s: status %d, want 401", what, resp.StatusCode)
		}
		resp.Body.Close()
	}
	if len(reportRows(event.ID)) != 1 {
		t.Fatal("the report is gone though nobody on the team removed it")
	}
	resp = doGet("/api/v0/e/" + event.Slug)
	assertStatus(t, resp, http.StatusOK) // and the page is still up
	resp.Body.Close()

	// who is on the team: /auth/me says so, to them only
	var me map[string]interface{}
	resp = doAuthGet("/api/v0/auth/me", adminToken)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &me)
	if me["is_admin"] != true || me["reports_waiting"] != float64(1) {
		t.Errorf("team member's /auth/me: is_admin=%v reports_waiting=%v", me["is_admin"], me["reports_waiting"])
	}
	me = nil
	resp = doAuthGet("/api/v0/auth/me", otherToken)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &me)
	if _, ok := me["is_admin"]; ok {
		t.Errorf("an ordinary user's /auth/me carries is_admin")
	}
	if _, ok := me["reports_waiting"]; ok {
		t.Errorf("an ordinary user's /auth/me carries reports_waiting")
	}

	// the team's list
	type listed struct {
		Reports []struct {
			ID      uint   `json:"id"`
			Reason  string `json:"reason"`
			Contact string `json:"contact"`
			Page    *struct {
				ID          uint    `json:"id"`
				Name        string  `json:"name"`
				Slug        string  `json:"slug"`
				TakenDownAt *string `json:"taken_down_at"`
			} `json:"page"`
		} `json:"reports"`
		TakenDown []struct {
			ID   uint   `json:"id"`
			Slug string `json:"slug"`
		} `json:"taken_down"`
	}
	list := func() listed {
		t.Helper()
		resp := doAuthGet("/api/v0/reports", adminToken)
		assertStatus(t, resp, http.StatusOK)
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("the list may be cached: Cache-Control = %q", cc)
		}
		var l listed
		if err := parseJSON(resp, &l); err != nil {
			t.Fatalf("list: %v", err)
		}
		return l
	}
	l := list()
	if len(l.Reports) != 1 || l.Reports[0].Reason != "Looks like a scam." || l.Reports[0].Contact != reportContact {
		t.Fatalf("list = %+v", l.Reports)
	}
	if p := l.Reports[0].Page; p == nil || p.ID != event.ID || p.Slug != event.Slug || p.Name != event.Name || p.TakenDownAt != nil {
		t.Errorf("the report's page = %+v", l.Reports[0].Page)
	}
	if len(l.TakenDown) != 0 {
		t.Errorf("pages taken down before any takedown: %+v", l.TakenDown)
	}

	// take the page down: it shows in the list both ways
	resp = takeDown(t, event.ID, true, adminToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	l = list()
	if l.Reports[0].Page == nil || l.Reports[0].Page.TakenDownAt == nil {
		t.Errorf("the report's page is not marked as taken down")
	}
	if len(l.TakenDown) != 1 || l.TakenDown[0].ID != event.ID {
		t.Errorf("pages taken down = %+v", l.TakenDown)
	}

	// remove the report: gone for good, and the page stays down until brought back
	resp = doDelete("/api/v0/reports/"+uintToStr(report.ID), adminToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	var left int64
	testConfig.DB.Raw("SELECT COUNT(*) FROM event_reports WHERE id = ?", report.ID).Scan(&left)
	if left != 0 {
		t.Errorf("the removed report is still in the table")
	}
	resp = doDelete("/api/v0/reports/"+uintToStr(report.ID), adminToken)
	assertStatus(t, resp, http.StatusNotFound)
	resp.Body.Close()
	l = list()
	if len(l.Reports) != 0 || len(l.TakenDown) != 1 {
		t.Errorf("after removing the report: %d reports, %d pages down; want 0 and 1", len(l.Reports), len(l.TakenDown))
	}

	// bad requests
	resp = doPut("/api/v0/events/"+uintToStr(event.ID)+"/takedown", map[string]string{"up": "yes"}, adminToken)
	assertStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
	resp = takeDown(t, 4000000, true, adminToken)
	assertStatus(t, resp, http.StatusNotFound)
	resp.Body.Close()
}

// A page that is down is hidden everywhere the public can look, its
// organisers keep it, nothing is deleted, and bringing it back undoes it all.
func TestTakedown_HidesThePageEverywhere(t *testing.T) {
	reportCleanup()
	siteCleanup()
	defer reportCleanup()
	defer siteCleanup()
	asSiteTeam(t)
	db := testConfig.DB

	event := reportEvent(otherToken, "report-test-down", "Report Test Down 2099")
	db.Create(&models.EventSlugAlias{Slug: "report-test-down-old", EventID: event.ID})
	proposal := createTestProposal(speakerToken, event.ID, ProposalInput{
		Title: "A talk that stays", Abstract: "Kept through the takedown.", Format: "talk", Duration: 30, Level: "beginner",
		Speakers: []Speaker{{Name: "Speaker User", Email: "speaker@test.com", Company: "Acme Inc", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/speaker", Primary: true}},
	})
	id := uintToStr(event.ID)

	listed := func() bool {
		resp := doGet("/api/v0/events?q=Report+Test+Down")
		var list EventListResponse
		parseJSON(resp, &list)
		for _, e := range list.Data {
			if e.ID == event.ID {
				return true
			}
		}
		return false
	}
	inText := func(path, needle string) bool {
		resp := doGet(path)
		return strings.Contains(readBody(resp), needle)
	}
	statsNow := func() StatsResponse {
		var s StatsResponse
		parseJSON(doGet("/api/v0/stats"), &s)
		return s
	}
	hasTag := func(s StatsResponse) bool {
		for _, tag := range s.UniqueTags {
			if tag == "report-test-tag" {
				return true
			}
		}
		return false
	}
	gone := func(what string, resp *http.Response) {
		t.Helper()
		body := readBody(resp)
		if resp.StatusCode != http.StatusGone || !strings.Contains(body, api.PageUnavailable) {
			t.Errorf("%s: status %d, want 410 with %q (%s)", what, resp.StatusCode, api.PageUnavailable, body)
		}
		if strings.Contains(body, "Report Test Down") {
			t.Errorf("%s: the answer still names the event", what)
		}
	}

	// before: public everywhere
	before := statsNow()
	if !listed() || !hasTag(before) || !inText("/api/v0/countries", `"ZW"`) || !inText("/sitemap.xml", "/e/report-test-down</loc>") || !inText("/llms.txt", "/e/report-test-down") {
		t.Fatal("the event is not public before the takedown")
	}
	if rec := sitePage("/e/report-test-down"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Report Test Down 2099") {
		t.Fatalf("event page before the takedown: status %d", rec.Code)
	}
	if rec := sitePage("/e/report-test-down/report"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "noindex") || !strings.Contains(rec.Body.String(), "<title>Report this page: Report Test Down 2099 | cfp.ninja</title>") {
		t.Errorf("report page: status %d, head %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(sitePage("/").Body.String(), `href="/e/report-test-down"`) {
		t.Fatal("the home page summary lacks the open call before the takedown")
	}

	// take it down
	resp := takeDown(t, event.ID, true, adminToken)
	assertStatus(t, resp, http.StatusOK)
	var page struct {
		TakenDownAt *time.Time `json:"taken_down_at"`
	}
	parseJSON(resp, &page)
	if page.TakenDownAt == nil {
		t.Fatal("the takedown answer has no taken_down_at")
	}

	// the public API
	gone("by slug", doGet("/api/v0/e/report-test-down"))
	gone("by old slug", doGet("/api/v0/e/report-test-down-old"))
	gone("by id", doGet("/api/v0/events/"+id))
	if listed() {
		t.Errorf("the event list still has the page")
	}
	after := statsNow()
	if hasTag(after) {
		t.Errorf("the stats still carry the page's tag")
	}
	if after.TotalEvents != before.TotalEvents-1 || after.CFPOpen != before.CFPOpen-1 || after.UniqueCountries != before.UniqueCountries-1 {
		t.Errorf("stats: %d events, %d open, %d countries; want one fewer of each than %d, %d, %d",
			after.TotalEvents, after.CFPOpen, after.UniqueCountries, before.TotalEvents, before.CFPOpen, before.UniqueCountries)
	}
	if inText("/api/v0/countries", `"ZW"`) {
		t.Errorf("the countries still carry the page's country")
	}

	// feeds for crawlers and assistants
	if inText("/sitemap.xml", "report-test-down") {
		t.Errorf("the sitemap still lists the page")
	}
	if inText("/llms.txt", "report-test-down") || inText("/llms.txt", "Report Test Down") {
		t.Errorf("llms.txt still lists the page")
	}

	// the pages themselves
	for _, path := range []string{"/e/report-test-down", "/e/report-test-down-old", "/e/report-test-down/submit", "/e/report-test-down/submitted", "/e/report-test-down/report"} {
		rec := sitePage(path)
		body := rec.Body.String()
		if rec.Code != http.StatusGone || !strings.Contains(body, "<title>"+api.PageUnavailable+" | cfp.ninja</title>") ||
			!strings.Contains(body, `<h1 class="h3">`+api.PageUnavailable+`</h1>`) || !strings.Contains(body, "noindex") {
			t.Errorf("%s: status %d, want 410, the plain line and noindex: %s", path, rec.Code, body)
		}
		if strings.Contains(body, "Report Test Down") || strings.Contains(body, "Reportville") || strings.Contains(body, "canonical") {
			t.Errorf("%s: the page still tells about the event: %s", path, body)
		}
	}
	if body := sitePage("/").Body.String(); strings.Contains(body, "report-test-down") || strings.Contains(body, "Report Test Down") {
		t.Errorf("the home page summary still lists the page")
	}

	// no new proposals, no new reports
	resp = doPost("/api/v0/events/"+id+"/proposals", ProposalInput{
		Title: "Too late", Abstract: "The page is down.", Format: "talk", Duration: 30, Level: "beginner",
		Speakers: []Speaker{{Name: "Speaker User", Email: "speaker@test.com", Company: "Acme Inc", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/speaker", Primary: true}},
	}, speakerToken)
	gone("new proposal", resp)
	gone("new report", sendReport("report-test-down", map[string]string{"reason": "Something is wrong"}, reportSender1))

	// its organiser still has it, with the mark, and can still work on it
	var mine struct {
		Managing []struct {
			ID        uint `json:"id"`
			TakenDown bool `json:"taken_down"`
		} `json:"managing"`
	}
	resp = doAuthGet("/api/v0/me/events", otherToken)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &mine)
	found := false
	for _, e := range mine.Managing {
		if e.ID == event.ID {
			found = true
			if !e.TakenDown {
				t.Errorf("the organiser's list does not say the page was taken down")
			}
		} else if e.TakenDown {
			t.Errorf("event %d is marked as taken down in the organiser's list", e.ID)
		}
	}
	if !found {
		t.Errorf("the organiser no longer sees the event")
	}
	var own map[string]interface{}
	resp = doAuthGet("/api/v0/me/events/"+id, otherToken)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &own)
	if own["taken_down_at"] == nil || own["name"] != "Report Test Down 2099" {
		t.Errorf("the organiser's own view: taken_down_at=%v name=%v", own["taken_down_at"], own["name"])
	}
	resp = doAuthGet("/api/v0/events/"+id+"/proposals", otherToken)
	assertStatus(t, resp, http.StatusOK)
	if !strings.Contains(readBody(resp), "A talk that stays") {
		t.Errorf("the organiser no longer sees the proposals")
	}
	// ...but cannot bring it back, by the switch or by an edit
	resp = takeDown(t, event.ID, false, otherToken)
	assertStatus(t, resp, http.StatusForbidden)
	resp.Body.Close()
	resp = doPut("/api/v0/events/"+id, map[string]interface{}{"description": "Edited while down", "taken_down_at": nil}, otherToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	resp = doPut("/api/v0/events/"+id+"/cfp-status", CFPStatusInput{Status: "open"}, otherToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	gone("by slug after the organiser's edits", doGet("/api/v0/e/report-test-down"))

	// nothing was deleted
	var row models.Event
	if err := db.First(&row, event.ID).Error; err != nil || row.TakenDownAt == nil || row.Description != "Edited while down" {
		t.Errorf("the event row: err=%v taken_down_at=%v description=%q", err, row.TakenDownAt, row.Description)
	}
	var kept models.Proposal
	if err := db.First(&kept, proposal.ID).Error; err != nil {
		t.Errorf("the proposal is gone: %v", err)
	}
	var aliases int64
	db.Model(&models.EventSlugAlias{}).Where("event_id = ?", event.ID).Count(&aliases)
	if aliases != 1 {
		t.Errorf("old addresses kept: %d, want 1", aliases)
	}

	// taking it down twice keeps the first time
	resp = takeDown(t, event.ID, true, adminToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	var again models.Event
	db.First(&again, event.ID)
	if again.TakenDownAt == nil || !again.TakenDownAt.Equal(*row.TakenDownAt) {
		t.Errorf("a second takedown moved the time: %v -> %v", row.TakenDownAt, again.TakenDownAt)
	}

	// bring it back: public everywhere again
	resp = takeDown(t, event.ID, false, adminToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	resp = doGet("/api/v0/e/report-test-down")
	assertStatus(t, resp, http.StatusOK)
	body := readBody(resp)
	if strings.Contains(body, "taken_down_at") {
		t.Errorf("the public event carries taken_down_at: %s", body)
	}
	resp = doGet("/api/v0/events/" + id)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	back := statsNow()
	if !listed() || !hasTag(back) || back.TotalEvents != before.TotalEvents || !inText("/api/v0/countries", `"ZW"`) ||
		!inText("/sitemap.xml", "/e/report-test-down</loc>") || !inText("/llms.txt", "/e/report-test-down") {
		t.Errorf("the page is not public everywhere after it was brought back")
	}
	if rec := sitePage("/e/report-test-down"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Report Test Down 2099") {
		t.Errorf("event page after it was brought back: status %d", rec.Code)
	}
	if !strings.Contains(sitePage("/").Body.String(), `href="/e/report-test-down"`) {
		t.Errorf("the home page summary lacks the call after it was brought back")
	}
	resp = doAuthGet("/api/v0/me/events/"+id, otherToken)
	own = nil
	parseJSON(resp, &own)
	if _, ok := own["taken_down_at"]; ok {
		t.Errorf("the organiser's view still carries taken_down_at after the page came back")
	}
}

// Nobody can set or clear the mark by creating or editing an event.
func TestTakedown_OnlyTheSwitchSetsIt(t *testing.T) {
	reportCleanup()
	defer reportCleanup()
	now := time.Now()
	resp := doPost("/api/v0/events", map[string]interface{}{
		"name": "Report Test Own 2099", "slug": "report-test-own", "location": "Reportville", "country": "ZW",
		"start_date": now.AddDate(0, 2, 0).Format(time.RFC3339), "end_date": now.AddDate(0, 2, 1).Format(time.RFC3339),
		"cfp_open_at": now.AddDate(0, 0, -1).Format(time.RFC3339), "cfp_close_at": now.AddDate(0, 1, 0).Format(time.RFC3339),
		"taken_down_at": now.Format(time.RFC3339),
	}, otherToken)
	assertStatus(t, resp, http.StatusCreated)
	raw := readBody(resp)
	if strings.Contains(raw, "taken_down_at") {
		t.Errorf("a new event comes back marked as taken down: %s", raw)
	}
	var created EventResponse
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.ID == 0 {
		t.Fatalf("created event: %v (%s)", err, raw)
	}
	id := created.ID
	updateCFPStatus(otherToken, id, "open")

	resp = doPut("/api/v0/events/"+uintToStr(id), map[string]interface{}{"taken_down_at": now.Format(time.RFC3339), "name": "Report Test Own 2099 edited"}, otherToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()

	var row models.Event
	testConfig.DB.First(&row, id)
	if row.TakenDownAt != nil || row.Name != "Report Test Own 2099 edited" {
		t.Errorf("after create and edit: taken_down_at=%v name=%q", row.TakenDownAt, row.Name)
	}
	resp = doGet("/api/v0/e/report-test-own")
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
}

// The hourly sync from our sites never brings a page back: it keeps the mark
// and never makes a second event.
func TestTakedown_TheSyncLeavesItDown(t *testing.T) {
	conf42Cleanup()
	defer conf42Cleanup()
	asSiteTeam(t)
	db := testConfig.DB
	now := time.Date(2098, 6, 1, 12, 0, 0, 0, time.UTC)

	meta := &conf42.Metadata{Events: []conf42.EventEntry{conf42Entry("Takedown Drill", "2099-03-18", "takedown2099", "conf42-takedown-2099")}}
	if created, _, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, meta, nil, now); created != 1 {
		t.Fatalf("created %d events, want 1", created)
	}
	event := conf42Event(t, "conf42-takedown-2099")
	resp := takeDown(t, event.ID, true, adminToken)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()

	// the next syncs: one with nothing new, one with a changed entry
	tasks.SyncConf42Metadata(db, testConfig.Logger, meta, nil, now)
	changed := &conf42.Metadata{Events: []conf42.EventEntry{conf42Entry("Takedown Drill", "2099-04-22", "takedown2099", "conf42-takedown-2099")}}
	if created, _, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, changed, nil, now); created != 0 {
		t.Errorf("the sync created %d new events next to the one that is down", created)
	}

	if n := conf42Count("conf42-takedown-%"); n != 1 {
		t.Errorf("%d events after the syncs, want 1", n)
	}
	after := conf42Event(t, "conf42-takedown-2099")
	if after.ID != event.ID || after.TakenDownAt == nil {
		t.Errorf("after the syncs: id %d (was %d), taken_down_at=%v", after.ID, event.ID, after.TakenDownAt)
	}
	resp = doGet("/api/v0/e/conf42-takedown-2099")
	assertStatus(t, resp, http.StatusGone)
	resp.Body.Close()
}
