package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/models"
)

const testIndex = `<!DOCTYPE html><html><head>
    <!--page-head-->
    <title>Old title</title>
    <!--/page-head-->
</head><body><main id="main-content">
            <!--page-body-->
            <span>Loading...</span>
            <!--/page-body-->
</main></body></html>`

func testSiteConfig() *config.Config {
	return &config.Config{BaseURL: "https://cfp.ninja", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestEventHeadline(t *testing.T) {
	start := time.Date(2027, 2, 24, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		ev   models.Event
		want string
	}{
		{"name carries city and year", models.Event{Name: "SREday Warsaw 2027 Q1", Location: "Booksy, Warsaw Poland", StartDate: start}, "SREday Warsaw 2027 Q1"},
		{"city alias", models.Event{Name: "PLATFORMday NYC 2027 Q1", Location: "Harness HQ, New York USA", StartDate: start}, "PLATFORMday NYC 2027 Q1"},
		{"online, no city", models.Event{Name: "Conf42 DevOps 2027", Location: "Online", IsOnline: true, StartDate: start}, "Conf42 DevOps 2027"},
		{"city and year added", models.Event{Name: "GopherFest", Location: "Venue, Berlin Germany", StartDate: start}, "GopherFest Berlin 2027"},
		{"year added", models.Event{Name: "SREday London", Location: "London", StartDate: start}, "SREday London 2027"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := eventHeadline(&tc.ev); got != tc.want {
				t.Errorf("eventHeadline = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEventTitleAndDates(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	ev := models.Event{
		Name: "SREday London 2027 Q1", Location: "Everyman Canary Wharf, London UK",
		StartDate:  time.Date(2027, 3, 18, 9, 0, 0, 0, time.UTC),
		EndDate:    time.Date(2027, 3, 19, 18, 0, 0, 0, time.UTC),
		CFPStatus:  models.CFPStatusOpen,
		CFPOpenAt:  time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		CFPCloseAt: time.Date(2027, 2, 18, 23, 59, 0, 0, time.UTC),
	}
	if got, want := eventTitle(&ev, now), "Speak at SREday London 2027 Q1: call for papers, closes 18 February 2027"; got != want {
		t.Errorf("open title = %q, want %q", got, want)
	}
	if got, want := eventDates(&ev), "18–19 March 2027"; got != want {
		t.Errorf("dates = %q, want %q", got, want)
	}
	if got, want := deadlineText(&ev), "18 February 2027, 23:59 UTC"; got != want {
		t.Errorf("deadline = %q, want %q", got, want)
	}
	closed := ev
	closed.CFPStatus = models.CFPStatusClosed
	if got := eventTitle(&closed, now); got != "SREday London 2027 Q1: call for papers closed" {
		t.Errorf("closed title = %q", got)
	}
	later := ev
	later.CFPOpenAt = time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	if got := eventTitle(&later, now); !strings.Contains(got, "opens 5 January 2027") {
		t.Errorf("not-yet-open title = %q", got)
	}
}

func TestInjectPageKeepsBodyWhenEmpty(t *testing.T) {
	out := string(injectPage([]byte(testIndex), "<title>New</title>", ""))
	if !strings.Contains(out, "<title>New</title>") || strings.Contains(out, "Old title") {
		t.Errorf("head not replaced: %s", out)
	}
	if !strings.Contains(out, "Loading...") {
		t.Errorf("body should be kept when no summary is given")
	}
	// no markers: unchanged
	if got := string(injectPage([]byte("<html></html>"), "x", "y")); got != "<html></html>" {
		t.Errorf("document without markers changed: %s", got)
	}
}

func TestRenderPageHomeWithoutDB(t *testing.T) {
	status, page := renderPage(testSiteConfig(), []byte(testIndex), "/", time.Now())
	s := string(page)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{
		SiteSentence,
		`<link rel="canonical" href="https://cfp.ninja/">`,
		"<title>cfp.ninja: submit a talk to Conf42, SREday, LLMday and PLATFORMday</title>",
		`<meta name="description"`,
		`<meta property="og:title"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("home page lacks %q", want)
		}
	}
	if strings.Contains(s, "Loading...") || strings.Contains(s, "display:none") {
		t.Errorf("home page summary should replace the spinner and be visible")
	}
}

func TestRenderPagePrivateAndStatic(t *testing.T) {
	cfg := testSiteConfig()
	_, page := renderPage(cfg, []byte(testIndex), "/dashboard/proposals", time.Now())
	if !strings.Contains(string(page), `<meta name="robots" content="noindex">`) {
		t.Errorf("dashboard should be noindex")
	}
	_, page = renderPage(cfg, []byte(testIndex), "/cli", time.Now())
	s := string(page)
	if !strings.Contains(s, "go install github.com/sreday/cfp.ninja/cmd/cfp@latest") || !strings.Contains(s, `href="https://cfp.ninja/cli"`) {
		t.Errorf("cli page lacks its summary or canonical")
	}
	if strings.Contains(s, "noindex") {
		t.Errorf("cli page should be indexable")
	}
}

func TestPageHandlerPassesStaticFiles(t *testing.T) {
	staticFS := fstest.MapFS{
		"index.html":    {Data: []byte(testIndex)},
		"css/style.css": {Data: []byte("body{}")},
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("static")) })
	h := PageHandler(testSiteConfig(), staticFS, next)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/css/style.css", nil))
	if rec.Body.String() != "static" {
		t.Errorf("existing file should go to the static handler, got %q", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/terms", nil))
	if !strings.Contains(rec.Body.String(), "<title>Terms and conditions | cfp.ninja</title>") {
		t.Errorf("terms page not rendered: %s", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
}

func TestRobotsHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	RobotsHandler(testSiteConfig())(rec, httptest.NewRequest("GET", "/robots.txt", nil))
	s := rec.Body.String()
	for _, want := range []string{"User-agent: *", "Allow: /", "Disallow: /api/", "Disallow: /dashboard", "Sitemap: https://cfp.ninja/sitemap.xml"} {
		if !strings.Contains(s, want) {
			t.Errorf("robots.txt lacks %q", want)
		}
	}
	if strings.Contains(s, "<html") {
		t.Errorf("robots.txt is the app shell")
	}
}

func TestLlmsHandlerWithoutDB(t *testing.T) {
	rec := httptest.NewRecorder()
	LlmsHandler(testSiteConfig())(rec, httptest.NewRequest("GET", "/llms.txt", nil))
	s := rec.Body.String()
	for _, want := range []string{SiteSentence, "go install github.com/sreday/cfp.ninja/cmd/cfp@latest", "--dry-run", "Saved talks", "read:user", "photo"} {
		if !strings.Contains(s, want) {
			t.Errorf("llms.txt lacks %q", want)
		}
	}
	if strings.Contains(s, "{{OPEN_CALLS}}") {
		t.Errorf("open calls placeholder left in llms.txt")
	}
}

// The public texts never talk about how proposals are reviewed.
func TestPublicTextsSayNothingAboutReview(t *testing.T) {
	cfg := testSiteConfig()
	texts := []string{llmsTemplate}
	for _, p := range []string{"/", "/cli", "/terms"} {
		_, page := renderPage(cfg, []byte(testIndex), p, time.Now())
		texts = append(texts, string(page))
	}
	for _, s := range texts {
		l := strings.ToLower(s)
		for _, word := range []string{"rating", "stars", "score", "scored", "scoring", "ranked", "ranking", "criteria"} {
			for _, w := range strings.FieldsFunc(l, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
				if w == word {
					t.Errorf("public text mentions %q", word)
				}
			}
		}
		if strings.Contains(l, "acceptance rate") {
			t.Errorf("public text mentions acceptance rates")
		}
	}
}

func TestRenderOpenCallsText(t *testing.T) {
	if s := renderOpenCallsText("https://cfp.ninja", nil); !strings.Contains(s, "No call for papers is open") {
		t.Errorf("empty list text = %q", s)
	}
	ev := []models.Event{{Name: "Conf42 DevOps 2027", Slug: "conf42-devops-2027", IsOnline: true,
		StartDate: time.Date(2027, 1, 21, 0, 0, 0, 0, time.UTC), CFPCloseAt: time.Date(2026, 12, 24, 23, 59, 0, 0, time.UTC)}}
	s := renderOpenCallsText("https://cfp.ninja", ev)
	if !strings.Contains(s, "- Conf42 DevOps 2027: 21 January 2027, Online. Closes 24 December 2026, 23:59 UTC. https://cfp.ninja/e/conf42-devops-2027") {
		t.Errorf("open calls text = %q", s)
	}
}

// The real index.html carries the markers the server fills in.
func TestRealIndexHasMarkers(t *testing.T) {
	index, err := os.ReadFile("../../static/index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	_, page := renderPage(testSiteConfig(), index, "/", time.Now())
	s := string(page)
	if !strings.Contains(s, SiteSentence) || strings.Count(s, "<title>") != 1 {
		t.Errorf("index.html markers missing or title duplicated")
	}
	if strings.Contains(s, "CFP.ninja - Call for Proposals Platform") {
		t.Errorf("old generic title still in the page")
	}
}
