package api

// Pages for search engines and AI crawlers. The site is a single-page app, so
// before the app loads every address used to be the same empty shell. The
// server now writes each page's title, description, canonical address and a
// short plain-text summary into that shell (index.html's page-head and
// page-body markers); the app mounts over the summary once it starts, so
// people without JavaScript and crawlers read the same text everyone sees
// first. It also serves a real robots.txt, sitemap.xml and llms.txt.
//
// Only public facts go here: what the site is, the events and their dates and
// deadlines, how to submit. Nothing about how proposals are reviewed.

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/models"
	"gorm.io/gorm"
)

// SiteSentence is the one line that says what cfp.ninja is.
const SiteSentence = "cfp.ninja is the one place to submit a talk to Conf42, SREday, LLMday and PLATFORMday."

const (
	pageHeadStart = "<!--page-head-->"
	pageHeadEnd   = "<!--/page-head-->"
	pageBodyStart = "<!--page-body-->"
	pageBodyEnd   = "<!--/page-body-->"

	maxListedCalls  = 200
	maxSitemapCalls = 5000
)

//go:embed site/llms.txt
var llmsTemplate string

// siteBase returns the site's address without a trailing slash.
func siteBase(cfg *config.Config) string {
	b := strings.TrimRight(cfg.BaseURL, "/")
	if b == "" {
		b = "https://cfp.ninja"
	}
	return b
}

// pageMeta is what a page's <head> says about it.
type pageMeta struct {
	Title       string
	Description string
	Canonical   string // full address; empty = none
	NoIndex     bool
	OGType      string
}

var headTmpl = template.Must(template.New("head").Parse(`<title>{{.Title}}</title>
    <meta name="description" content="{{.Description}}">
{{- if .NoIndex}}
    <meta name="robots" content="noindex">
{{- end}}
{{- if .Canonical}}
    <link rel="canonical" href="{{.Canonical}}">
{{- end}}
    <meta property="og:type" content="{{.OGType}}">
    <meta property="og:title" content="{{.Title}}">
    <meta property="og:description" content="{{.Description}}">
{{- if .Canonical}}
    <meta property="og:url" content="{{.Canonical}}">
{{- end}}
    <meta property="og:site_name" content="cfp.ninja">
    <meta name="twitter:card" content="summary">
    <meta name="twitter:title" content="{{.Title}}">
    <meta name="twitter:description" content="{{.Description}}">
    `))

func renderHead(m pageMeta) string {
	if m.OGType == "" {
		m.OGType = "website"
	}
	var b bytes.Buffer
	_ = headTmpl.Execute(&b, m)
	return b.String()
}

// injectPage puts head and body between the markers of index.html. A missing
// marker pair leaves that part as it is; an empty body keeps the original.
func injectPage(index []byte, head, body string) []byte {
	out := replaceBetween(index, pageHeadStart, pageHeadEnd, head)
	if body != "" {
		out = replaceBetween(out, pageBodyStart, pageBodyEnd, body)
	}
	return out
}

func replaceBetween(doc []byte, start, end, with string) []byte {
	i := bytes.Index(doc, []byte(start))
	j := bytes.Index(doc, []byte(end))
	if i < 0 || j < i {
		return doc
	}
	var b bytes.Buffer
	b.Grow(len(doc) + len(with))
	b.Write(doc[:i+len(start)])
	b.WriteString("\n    ")
	b.WriteString(with)
	b.WriteString("\n    ")
	b.Write(doc[j:])
	return b.Bytes()
}

// ---- event wording ----

// countrySuffixes are country words that end a location ("Warsaw Poland").
var countrySuffixes = map[string]bool{
	"usa": true, "us": true, "uk": true, "gb": true, "poland": true, "germany": true,
	"france": true, "spain": true, "italy": true, "netherlands": true, "portugal": true,
	"ireland": true, "canada": true, "india": true, "singapore": true, "australia": true,
	"switzerland": true, "austria": true, "belgium": true, "sweden": true, "denmark": true,
	"norway": true, "finland": true, "czechia": true, "romania": true, "hungary": true,
}

// cityAliases are short forms event names use for a city.
var cityAliases = map[string][]string{
	"new york":      {"nyc", "new york"},
	"san francisco": {"sf", "san francisco"},
	"los angeles":   {"la", "los angeles"},
}

// eventCity guesses the city from an event's location ("Booksy, Warsaw Poland"
// gives "Warsaw"). Online events have none.
func eventCity(e *models.Event) string {
	if e.IsOnline {
		return ""
	}
	loc := strings.TrimSpace(e.Location)
	if k := strings.LastIndex(loc, ","); k >= 0 {
		loc = strings.TrimSpace(loc[k+1:])
	}
	words := strings.Fields(loc)
	for len(words) > 1 {
		last := strings.ToLower(words[len(words)-1])
		if countrySuffixes[last] || (e.Country != "" && strings.EqualFold(last, e.Country)) {
			words = words[:len(words)-1]
			continue
		}
		break
	}
	if strings.EqualFold(loc, "online") {
		return ""
	}
	return strings.Join(words, " ")
}

func nameMentions(name, city string) bool {
	n := strings.ToLower(name)
	c := strings.ToLower(city)
	forms := cityAliases[c]
	if forms == nil {
		forms = []string{c}
	}
	for _, f := range forms {
		for _, w := range strings.Fields(strings.NewReplacer("-", " ", ",", " ", "(", " ", ")", " ").Replace(n)) {
			if w == f {
				return true
			}
		}
		if strings.Contains(f, " ") && strings.Contains(n, f) {
			return true
		}
	}
	return false
}

// eventHeadline is the event's name with its city and year added when the
// name does not already carry them ("SREday London 2027 Q1" stays as it is).
func eventHeadline(e *models.Event) string {
	h := strings.TrimSpace(e.Name)
	if city := eventCity(e); city != "" && !nameMentions(h, city) {
		h += " " + city
	}
	if !e.StartDate.IsZero() {
		if y := e.StartDate.Format("2006"); !strings.Contains(h, y) {
			h += " " + y
		}
	}
	return h
}

// eventLocation is where the event happens, for people.
func eventLocation(e *models.Event) string {
	if e.IsOnline {
		return "Online"
	}
	if e.Location != "" {
		return e.Location
	}
	return "Place to be announced"
}

// eventZone is the zone deadlines are shown in: UTC, as the organisers set
// them (a call that closes at 23:59 UTC would read "00:59" the next day in
// Warsaw), and as the CLI shows them.
func eventZone(e *models.Event) *time.Location { return time.UTC }

func longDate(t time.Time) string { return t.Format("2 January 2006") }

// eventDates is the event's date or date range.
func eventDates(e *models.Event) string {
	if e.StartDate.IsZero() {
		return "dates to be announced"
	}
	s, en := e.StartDate, e.EndDate
	if en.IsZero() || !en.After(s) || s.Format("2006-01-02") == en.Format("2006-01-02") {
		return longDate(s)
	}
	if s.Year() == en.Year() && s.Month() == en.Month() {
		return fmt.Sprintf("%d–%s", s.Day(), longDate(en))
	}
	return longDate(s) + " – " + longDate(en)
}

// deadlineText is the closing moment of the call, in UTC.
func deadlineText(e *models.Event) string {
	t := e.CFPCloseAt.In(eventZone(e))
	return t.Format("2 January 2006, 15:04 MST")
}

type callState int

const (
	callOpen callState = iota
	callNotYetOpen
	callClosed
)

func eventCallState(e *models.Event, now time.Time) callState {
	if e.CFPStatus == models.CFPStatusOpen {
		if now.Before(e.CFPOpenAt) {
			return callNotYetOpen
		}
		if now.Before(e.CFPCloseAt) {
			return callOpen
		}
	}
	return callClosed
}

// eventTitle is the page title of an event's call.
func eventTitle(e *models.Event, now time.Time) string {
	h := eventHeadline(e)
	closeDay := longDate(e.CFPCloseAt.In(eventZone(e)))
	switch eventCallState(e, now) {
	case callOpen:
		return fmt.Sprintf("Speak at %s: call for papers, closes %s", h, closeDay)
	case callNotYetOpen:
		return fmt.Sprintf("Speak at %s: call for papers opens %s", h, longDate(e.CFPOpenAt.In(eventZone(e))))
	default:
		return fmt.Sprintf("%s: call for papers closed", h)
	}
}

func eventDescription(e *models.Event, now time.Time) string {
	h := eventHeadline(e)
	where := "online"
	if !e.IsOnline && e.Location != "" {
		where = "in " + e.Location
	}
	switch eventCallState(e, now) {
	case callOpen:
		return fmt.Sprintf("Call for papers for %s, held %s on %s. Submit a talk on cfp.ninja by %s.", h, where, eventDates(e), deadlineText(e))
	case callNotYetOpen:
		return fmt.Sprintf("Call for papers for %s, held %s on %s. Submissions open on %s.", h, where, eventDates(e), longDate(e.CFPOpenAt.In(eventZone(e))))
	default:
		return fmt.Sprintf("%s, held %s on %s. Its call for papers is closed; see the other open calls on cfp.ninja.", h, where, eventDates(e))
	}
}

// ---- page bodies ----

type callItem struct {
	Name, Path, Dates, Where, Deadline string
}

func callItemFor(e *models.Event) callItem {
	return callItem{
		Name:     eventHeadline(e),
		Path:     "/e/" + e.Slug,
		Dates:    eventDates(e),
		Where:    eventLocation(e),
		Deadline: deadlineText(e),
	}
}

var homeBodyTmpl = template.Must(template.New("home").Parse(`<div class="page-summary py-3">
                <h1 class="h3">Submit a talk: open calls for papers</h1>
                <p class="lead">{{.Sentence}}</p>
                <p>One login, every open call in one list. Pick an event, read its call and submit your talk, on this site or from the terminal with the <a href="/cli">cfp command-line tool</a>.</p>
                <h2 class="h5 mt-4">Open calls for papers</h2>
{{- if .Calls}}
                <ul>
{{- range .Calls}}
                    <li><a href="{{.Path}}">{{.Name}}</a>: {{.Dates}}, {{.Where}}. Call for papers closes {{.Deadline}}.</li>
{{- end}}
                </ul>
{{- else}}
                <p>No call for papers is open right now. New calls open through the year.</p>
{{- end}}
                <h2 class="h5 mt-4">How it works</h2>
                <ul>
                    <li>Log in with GitHub or Google. The site learns your name, email and picture, nothing else: no code, no repositories.</li>
                    <li>Every proposal needs a real photo of each speaker. If the talk is accepted, it becomes the speaker headshot on the event's website (<a href="/terms">terms, section 20</a>).</li>
                    <li>Keep your talks in Saved talks and reuse them for the next event.</li>
                    <li>Each event's page shows its deadline. You hear by email when your proposal's status changes; if your talk is accepted, you confirm on your dashboard and the organisers take it from there.</li>
                </ul>
                <p class="text-muted small">cfp.ninja is open source: <a href="https://github.com/sreday/cfp.ninja">github.com/sreday/cfp.ninja</a>. For AI assistants: <a href="/llms.txt">llms.txt</a>.</p>
            </div>`))

var eventBodyTmpl = template.Must(template.New("event").Parse(`<div class="page-summary py-3">
                <h1 class="h3">{{.Title}}</h1>
                <p><strong>When:</strong> {{.Dates}}<br>
                <strong>Where:</strong> {{.Where}}<br>
{{- if eq .State 0}}
                <strong>Call for papers closes:</strong> {{.Deadline}}</p>
                <p><a class="btn btn-primary" href="{{.SubmitPath}}">Submit a talk</a></p>
{{- else if eq .State 1}}
                <strong>Call for papers opens:</strong> {{.Opens}}<br>
                <strong>Call for papers closes:</strong> {{.Deadline}}</p>
{{- else}}
                <strong>Call for papers:</strong> closed</p>
                <p><a href="/">See the open calls for papers</a></p>
{{- end}}
{{- if .Website}}
                <p>Event website: <a href="{{.Website}}">{{.Website}}</a></p>
{{- end}}
                <p class="text-muted small">{{.Sentence}}</p>
                <p class="text-muted small"><a href="{{.ReportPath}}">Report this page</a></p>
            </div>`))

// unavailableBody is all that a page taken down by the site's team says to
// crawlers and to browsers without JavaScript.
const unavailableBody = `<div class="page-summary py-3">
                <h1 class="h3">` + PageUnavailable + `</h1>
                <p><a href="/">See the open calls for papers</a></p>
            </div>`

type simplePage struct {
	Meta pageMeta
	Body string // static HTML; empty keeps the loading spinner
}

// staticPages are the public pages that do not depend on the database.
func staticPages(base string) map[string]simplePage {
	return map[string]simplePage{
		"/cli": {
			Meta: pageMeta{
				Title:       "cfp command-line tool: submit talks from YAML files | cfp.ninja",
				Description: "Install the cfp CLI to browse open calls for papers and submit talks to Conf42, SREday, LLMday and PLATFORMday from YAML files, with a dry run that checks the file first.",
				Canonical:   base + "/cli",
			},
			Body: `<div class="page-summary py-3">
                <h1 class="h3">cfp: submit talks from the terminal</h1>
                <p>Install with Go: <code>go install github.com/sreday/cfp.ninja/cmd/cfp@latest</code>, or download a binary from <a href="https://github.com/sreday/cfp.ninja/releases">GitHub releases</a>.</p>
                <ul>
                    <li><code>cfp login</code>: log in once through the browser.</li>
                    <li><code>cfp events</code>: the open calls for papers.</li>
                    <li><code>cfp submit &lt;event-slug&gt;</code>: write your proposal in a YAML template in your editor; <code>--file talk.yaml</code> sends a file you already have, <code>--dry-run</code> checks it without sending.</li>
                    <li><code>cfp talks show &lt;id&gt; -o yaml</code>: a saved talk as a YAML file, ready for the next event.</li>
                    <li><code>cfp proposals</code>: your proposals and their status.</li>
                </ul>
            </div>`,
		},
		"/terms": {
			Meta: pageMeta{
				Title:       "Terms and conditions | cfp.ninja",
				Description: "The terms of cfp.ninja: what logging in with GitHub or Google gives the site, what organisers see when you submit, and how speaker photos become event headshots.",
				Canonical:   base + "/terms",
			},
			Body: `<div class="page-summary py-3">
                <h1 class="h3">Terms and conditions</h1>
                <p>In short: logging in with GitHub or Google tells the site your name, email and picture, and nothing else; it cannot see your code or repositories. When you submit to an event, its organisers see your name, email, bio, photo and proposal. Every proposal needs a real photo of each speaker, used to make the speaker headshot if the talk is accepted. The full terms load here.</p>
            </div>`,
		},
		"/pricing": {
			Meta: pageMeta{
				Title:       "Pricing | cfp.ninja",
				Description: "What it costs to list an event or submit a talk on cfp.ninja.",
				Canonical:   base + "/pricing",
			},
		},
		"/game": {
			Meta: pageMeta{
				Title:       "Frog Ninja | cfp.ninja",
				Description: "Frog Ninja, the cfp.ninja game. Play in your browser, no account needed.",
				Canonical:   base + "/game",
			},
		},
	}
}

// privatePath reports whether the address is a logged-in page that search
// engines should not index.
func privatePath(p string) bool {
	switch {
	case p == "/login", p == "/dashboard", strings.HasPrefix(p, "/dashboard/"),
		strings.HasPrefix(p, "/proposals/"):
		return true
	case strings.HasPrefix(p, "/e/") && (strings.HasSuffix(p, "/submit") || strings.HasSuffix(p, "/submitted")):
		return true
	}
	return false
}

var defaultMeta = pageMeta{
	Title:       "cfp.ninja: submit a talk to Conf42, SREday, LLMday and PLATFORMday",
	Description: SiteSentence + " Every open call for papers in one list, one login, and a command-line tool.",
}

// ---- data ----

func openCalls(db *gorm.DB, now time.Time) ([]models.Event, error) {
	var events []models.Event
	err := livePages(db).Where("cfp_status = ? AND cfp_open_at <= ? AND cfp_close_at >= ?", models.CFPStatusOpen, now, now).
		Order("cfp_close_at ASC, start_date ASC").Limit(maxListedCalls).Find(&events).Error
	return events, err
}

// findPublicEvent finds a non-draft event by slug or by an old slug of a
// renamed event. A page that is taken down is found too (TakenDownAt set):
// the caller answers "not available" for it instead of "not found".
func findPublicEvent(db *gorm.DB, slug string) (*models.Event, error) {
	var event models.Event
	err := db.Where("slug = ? AND cfp_status != ?", slug, models.CFPStatusDraft).First(&event).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var alias models.EventSlugAlias
		if db.Where("slug = ?", slug).First(&alias).Error == nil {
			event = models.Event{}
			err = db.Where("id = ? AND cfp_status != ?", alias.EventID, models.CFPStatusDraft).First(&event).Error
		}
	}
	if err != nil {
		return nil, err
	}
	return &event, nil
}

// ---- handlers ----

// PageHandler serves the app's index.html for page addresses with that page's
// head and summary filled in, and hands every existing static file to next.
func PageHandler(cfg *config.Config, staticFS fs.FS, next http.Handler) http.Handler {
	index, err := fs.ReadFile(staticFS, "index.html")
	if err != nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if p != "" && p != "index.html" {
			if _, err := fs.Stat(staticFS, p); err == nil {
				next.ServeHTTP(w, r)
				return
			}
		}
		status, page := renderPage(cfg, index, r.URL.Path, time.Now())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.WriteHeader(status)
		_, _ = w.Write(page)
	})
}

// renderPage builds the page for an address and its status code.
func renderPage(cfg *config.Config, index []byte, urlPath string, now time.Time) (int, []byte) {
	base := siteBase(cfg)
	if urlPath == "/index.html" {
		urlPath = "/"
	}

	switch {
	case urlPath == "/":
		var calls []callItem
		if cfg.DB != nil {
			events, err := openCalls(cfg.DB, now)
			if err != nil {
				cfg.Logger.Error("page: failed to list open calls", "error", err)
			}
			for i := range events {
				calls = append(calls, callItemFor(&events[i]))
			}
		}
		meta := defaultMeta
		meta.Canonical = base + "/"
		var body bytes.Buffer
		_ = homeBodyTmpl.Execute(&body, map[string]interface{}{"Sentence": SiteSentence, "Calls": calls})
		return http.StatusOK, injectPage(index, renderHead(meta), body.String())

	case strings.HasPrefix(urlPath, "/e/"):
		rest := strings.TrimPrefix(urlPath, "/e/")
		slug, sub, _ := strings.Cut(rest, "/")
		if slug == "" || cfg.DB == nil || (sub != "" && sub != "submit" && sub != "submitted" && sub != "report") {
			break
		}
		event, err := findPublicEvent(cfg.DB, slug)
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				cfg.Logger.Error("page: failed to load event", "error", err, "slug", slug)
				break
			}
			meta := pageMeta{Title: "Event not found | cfp.ninja", Description: defaultMeta.Description, NoIndex: true}
			return http.StatusNotFound, injectPage(index, renderHead(meta), "")
		}
		if event.TakenDownAt != nil {
			// taken down by the site's team: nothing about the event is said
			meta := pageMeta{Title: PageUnavailable + " | cfp.ninja", Description: PageUnavailable + ".", NoIndex: true}
			return http.StatusGone, injectPage(index, renderHead(meta), unavailableBody)
		}
		meta := pageMeta{
			Title:       eventTitle(event, now),
			Description: eventDescription(event, now),
			Canonical:   base + "/e/" + event.Slug,
			NoIndex:     sub != "",
		}
		if sub == "report" {
			// the "Report this page" form: head only, the app shows the form
			meta.Title = "Report this page: " + event.Name + " | cfp.ninja"
			meta.Description = "Tell the cfp.ninja team what is wrong with this event page."
			return http.StatusOK, injectPage(index, renderHead(meta), "")
		}
		if sub != "" {
			// the submit pages need a login: head only, the app shows the form
			return http.StatusOK, injectPage(index, renderHead(meta), "")
		}
		var body bytes.Buffer
		_ = eventBodyTmpl.Execute(&body, map[string]interface{}{
			"Title":      meta.Title,
			"Dates":      eventDates(event),
			"Where":      eventLocation(event),
			"Deadline":   deadlineText(event),
			"Opens":      longDate(event.CFPOpenAt.In(eventZone(event))),
			"State":      int(eventCallState(event, now)),
			"SubmitPath": "/e/" + event.Slug + "/submit",
			"ReportPath": "/e/" + event.Slug + "/report",
			"Website":    safeWebsite(event.Website),
			"Sentence":   SiteSentence,
		})
		return http.StatusOK, injectPage(index, renderHead(meta), body.String())
	}

	if sp, ok := staticPages(base)[urlPath]; ok {
		return http.StatusOK, injectPage(index, renderHead(sp.Meta), sp.Body)
	}
	meta := defaultMeta
	meta.NoIndex = true
	return http.StatusOK, injectPage(index, renderHead(meta), "")
}

// safeWebsite keeps only http(s) addresses (html/template would also refuse
// others, but a refused link reads as "#ZgotmplZ").
func safeWebsite(u string) string {
	l := strings.ToLower(strings.TrimSpace(u))
	if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
		return strings.TrimSpace(u)
	}
	return ""
}

// RobotsHandler serves robots.txt: every crawler welcome, private and API
// addresses left out, and the sitemap named.
func RobotsHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fmt.Fprintf(w, `# cfp.ninja: %s
User-agent: *
Allow: /
Disallow: /api/
Disallow: /dashboard
Disallow: /proposals/
Disallow: /login
Disallow: /e/*/submit
Disallow: /e/*/report

Sitemap: %s/sitemap.xml
`, SiteSentence, siteBase(cfg))
	}
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

// SitemapHandler serves sitemap.xml: the public pages and every public event
// call, open and past.
func SitemapHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base := siteBase(cfg)
		set := sitemapURLSet{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		for _, p := range []string{"/", "/cli", "/terms", "/llms.txt"} {
			set.URLs = append(set.URLs, sitemapURL{Loc: base + p})
		}
		var events []models.Event
		if err := livePages(cfg.DB).Select("slug", "updated_at", "start_date").
			Where("cfp_status != ?", models.CFPStatusDraft).
			Order("start_date DESC").Limit(maxSitemapCalls).Find(&events).Error; err != nil {
			cfg.Logger.Error("sitemap: failed to list events", "error", err)
			http.Error(w, "sitemap unavailable", http.StatusInternalServerError)
			return
		}
		for _, e := range events {
			u := sitemapURL{Loc: base + "/e/" + e.Slug}
			if !e.UpdatedAt.IsZero() {
				u.LastMod = e.UpdatedAt.UTC().Format("2006-01-02")
			}
			set.URLs = append(set.URLs, u)
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write([]byte(xml.Header))
		enc := xml.NewEncoder(w)
		enc.Indent("", "  ")
		_ = enc.Encode(set)
	}
}

// renderOpenCallsText lists the open calls for llms.txt.
func renderOpenCallsText(base string, events []models.Event) string {
	if len(events) == 0 {
		return "No call for papers is open right now. New calls open through the year; the list is always at " + base + "/"
	}
	var b strings.Builder
	b.WriteString("Live list, earliest deadline first:\n\n")
	for i := range events {
		it := callItemFor(&events[i])
		fmt.Fprintf(&b, "- %s: %s, %s. Closes %s. %s%s\n", it.Name, it.Dates, it.Where, it.Deadline, base, it.Path)
	}
	return strings.TrimRight(b.String(), "\n")
}

// LlmsHandler serves llms.txt: what the site is, the open calls, how to use
// it and the CLI, the terms in plain words, and the login explanation.
func LlmsHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base := siteBase(cfg)
		var events []models.Event
		if cfg.DB != nil {
			var err error
			if events, err = openCalls(cfg.DB, time.Now()); err != nil {
				cfg.Logger.Error("llms.txt: failed to list open calls", "error", err)
			}
		}
		text := strings.Replace(llmsTemplate, "{{OPEN_CALLS}}", renderOpenCallsText(base, events), 1)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=600")
		_, _ = w.Write([]byte(text))
	}
}
