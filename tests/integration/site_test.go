package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreday/cfp.ninja/pkg/api"
	"github.com/sreday/cfp.ninja/pkg/models"
)

const siteTestIndex = `<!DOCTYPE html><html><head>
    <!--page-head-->
    <title>Old</title>
    <!--/page-head-->
</head><body><main id="main-content">
            <!--page-body-->
            <span>Loading...</span>
            <!--/page-body-->
</main></body></html>`

func siteCleanup() {
	db := testConfig.DB
	var ids []uint
	db.Unscoped().Model(&models.Event{}).Where("slug LIKE ?", "seo-test-%").Pluck("id", &ids)
	if len(ids) == 0 {
		return
	}
	db.Where("event_id IN ?", ids).Delete(&models.EventSlugAlias{})
	db.Unscoped().Where("id IN ?", ids).Delete(&models.Event{})
}

func siteEvents(t *testing.T) (open, closed, draft *models.Event) {
	t.Helper()
	now := time.Now().UTC()
	open = &models.Event{
		Name: "SEO Test Conf London 2099", Slug: "seo-test-open", Location: "Venue, London UK",
		StartDate: time.Date(2099, 3, 18, 9, 0, 0, 0, time.UTC), EndDate: time.Date(2099, 3, 18, 18, 0, 0, 0, time.UTC),
		Website: "https://example.com/seo-test", CFPStatus: models.CFPStatusOpen,
		CFPOpenAt: now.Add(-24 * time.Hour), CFPCloseAt: time.Date(2099, 2, 18, 23, 59, 0, 0, time.UTC),
	}
	closed = &models.Event{
		Name: "SEO Test Past 2020", Slug: "seo-test-past", IsOnline: true, Location: "Online",
		StartDate: time.Date(2020, 5, 1, 9, 0, 0, 0, time.UTC), EndDate: time.Date(2020, 5, 1, 18, 0, 0, 0, time.UTC),
		CFPStatus: models.CFPStatusClosed, CFPOpenAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), CFPCloseAt: time.Date(2020, 4, 1, 0, 0, 0, 0, time.UTC),
	}
	draft = &models.Event{
		Name: "SEO Test Draft 2099", Slug: "seo-test-draft", StartDate: time.Date(2099, 6, 1, 0, 0, 0, 0, time.UTC),
		EndDate: time.Date(2099, 6, 1, 0, 0, 0, 0, time.UTC), CFPStatus: models.CFPStatusDraft,
		CFPOpenAt: now.Add(-24 * time.Hour), CFPCloseAt: time.Date(2099, 5, 1, 0, 0, 0, 0, time.UTC),
	}
	for _, e := range []*models.Event{open, closed, draft} {
		if err := testConfig.DB.Create(e).Error; err != nil {
			t.Fatalf("create event %s: %v", e.Slug, err)
		}
	}
	return open, closed, draft
}

func sitePage(path string) *httptest.ResponseRecorder {
	staticFS := fstest.MapFS{"index.html": {Data: []byte(siteTestIndex)}}
	h := api.PageHandler(testConfig, staticFS, http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestSitePages_EventAndHome(t *testing.T) {
	siteCleanup()
	defer siteCleanup()
	open, _, _ := siteEvents(t)
	testConfig.DB.Create(&models.EventSlugAlias{Slug: "seo-test-old-name", EventID: open.ID})

	// the event's call page
	rec := sitePage("/e/seo-test-open")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("event page status = %d", rec.Code)
	}
	for _, want := range []string{
		"<title>Speak at SEO Test Conf London 2099: call for papers, closes 18 February 2099</title>",
		`<link rel="canonical" href="` + strings.TrimRight(testConfig.BaseURL, "/") + `/e/seo-test-open">`,
		"18 March 2099", "Venue, London UK", "18 February 2099, 23:59 UTC",
		`href="/e/seo-test-open/submit"`, "https://example.com/seo-test",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("event page lacks %q", want)
		}
	}
	if strings.Contains(body, "Loading...") {
		t.Errorf("event page still shows only the spinner")
	}

	// an old slug points the canonical at the current one
	rec = sitePage("/e/seo-test-old-name")
	if !strings.Contains(rec.Body.String(), `/e/seo-test-open">`) {
		t.Errorf("old slug should carry the current canonical")
	}

	// submit page: event title, not indexed
	rec = sitePage("/e/seo-test-open/submit")
	if !strings.Contains(rec.Body.String(), "noindex") || !strings.Contains(rec.Body.String(), "Speak at SEO Test Conf") {
		t.Errorf("submit page should carry the event title and noindex")
	}

	// draft and unknown events: not found
	for _, p := range []string{"/e/seo-test-draft", "/e/seo-test-missing"} {
		rec = sitePage(p)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "noindex") {
			t.Errorf("%s: status %d, want 404 with noindex", p, rec.Code)
		}
	}

	// home page lists the open call, not the past one or the draft
	rec = sitePage("/")
	body = rec.Body.String()
	if !strings.Contains(body, api.SiteSentence) || !strings.Contains(body, `<a href="/e/seo-test-open">SEO Test Conf London 2099</a>`) {
		t.Errorf("home page lacks the sentence or the open call")
	}
	if strings.Contains(body, "seo-test-past") || strings.Contains(body, "seo-test-draft") {
		t.Errorf("home page lists a closed or draft event")
	}

	// a closed call
	rec = sitePage("/e/seo-test-past")
	if !strings.Contains(rec.Body.String(), "<title>SEO Test Past 2020: call for papers closed</title>") {
		t.Errorf("closed event title wrong: %s", rec.Body.String())
	}
}

func TestSitemapRobotsLlms(t *testing.T) {
	siteCleanup()
	defer siteCleanup()
	siteEvents(t)

	resp := doGet("/sitemap.xml")
	assertStatus(t, resp, http.StatusOK)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/xml") {
		t.Errorf("sitemap content type = %q", ct)
	}
	body := readBody(resp)
	for _, want := range []string{"<urlset", "/e/seo-test-open</loc>", "/e/seo-test-past</loc>"} {
		if !strings.Contains(body, want) {
			t.Errorf("sitemap lacks %q", want)
		}
	}
	if strings.Contains(body, "seo-test-draft") {
		t.Errorf("sitemap lists a draft event")
	}

	resp = doGet("/robots.txt")
	assertStatus(t, resp, http.StatusOK)
	if body := readBody(resp); !strings.Contains(body, "Sitemap: ") || !strings.Contains(body, "Disallow: /api/") {
		t.Errorf("robots.txt = %q", body)
	}

	resp = doGet("/llms.txt")
	assertStatus(t, resp, http.StatusOK)
	body = readBody(resp)
	if !strings.Contains(body, "SEO Test Conf London 2099") || !strings.Contains(body, "/e/seo-test-open") {
		t.Errorf("llms.txt lacks the open call")
	}
	if strings.Contains(body, "seo-test-past") || strings.Contains(body, "seo-test-draft") {
		t.Errorf("llms.txt lists a closed or draft event")
	}
}
