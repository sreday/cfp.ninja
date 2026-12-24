package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/models"
	"gorm.io/gorm"
)

// Reports and takedowns.
//
// Anyone can report a public event page ("Report this page"). The site's team
// reads the reports in the dashboard and can take a page down and bring it
// back. A page that is down is hidden from everyone but its organisers, who
// still see it in their own account. Nothing is deleted.

// PageUnavailable is what a page that is taken down says, to people and to
// programs.
const PageUnavailable = "This page is not available"

const reportsUnavailable = "Reports are not available right now"

const (
	maxReportBody         = 16 << 10 // bytes
	maxReportReason       = 2000     // characters
	maxReportContact      = 200
	minReportReason       = 3
	reportsPerSender      = 5   // from one address in an hour, all pages together
	reportsPerSenderPage  = 2   // from one address about one page in a day
	reportsPerPage        = 20  // kept about one page; more would add nothing
	reportsPerDay         = 200 // kept in 24 hours, all pages together
	maxListedReports      = 200
	reportThanks          = "Thank you. The cfp.ninja team will look at it."
	reportLimitMessage    = "Too many reports from your network. Please try again later."
	reportPageFullMessage = "This page has already been reported. The team will look at it."
	reportBusyMessage     = "Too many reports right now. Please try again later."
)

// reportsReady says whether the event_reports table and the
// events.taken_down_at column exist. Both are added at startup (production
// never runs the full auto-migrate). Until they are there every page behaves
// as before and the report and takedown routes answer "not available": a
// failed startup step can never break the public pages.
var reportsReady atomic.Bool

// SetReportsReady records the result of server.ReportsReady.
func SetReportsReady(ok bool) { reportsReady.Store(ok) }

// livePages narrows a query on events to pages that are not taken down.
func livePages(db *gorm.DB) *gorm.DB {
	if !reportsReady.Load() {
		return db
	}
	return db.Where("taken_down_at IS NULL")
}

// pageUnavailable answers a request for a page that is taken down.
func pageUnavailable(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	encodeError(w, PageUnavailable, http.StatusGone)
}

// IsSiteAdmin says whether the user belongs to the site's team: the people who
// are added as organisers to every synced event (AUTO_ORGANISERS_IDS).
func IsSiteAdmin(cfg *config.Config, userID uint) bool {
	for _, id := range cfg.AutoOrganiserIDs {
		if id == userID {
			return true
		}
	}
	return false
}

// siteAdmin returns the signed-in member of the site's team. Anyone else gets
// their answer here (401, 403, or 503 while the reports table is missing) and
// the caller gets nil.
func siteAdmin(cfg *config.Config, w http.ResponseWriter, r *http.Request) *models.User {
	user := GetUserFromContext(r.Context())
	if user == nil {
		encodeError(w, "Unauthorized", http.StatusUnauthorized)
		return nil
	}
	if !IsSiteAdmin(cfg, user.ID) {
		encodeError(w, "Forbidden", http.StatusForbidden)
		return nil
	}
	if !reportsReady.Load() {
		encodeError(w, reportsUnavailable, http.StatusServiceUnavailable)
		return nil
	}
	return user
}

// waitingReports counts the reports the team has not removed yet (for the
// team's own menu).
func waitingReports(cfg *config.Config) int64 {
	if !reportsReady.Load() {
		return 0
	}
	var n int64
	if err := cfg.DB.Model(&models.EventReport{}).Count(&n).Error; err != nil {
		cfg.Logger.Error("failed to count reports", "error", err)
		return 0
	}
	return n
}

// ---- limits on the public report form ----

// reportLimits counts recent reports per sender, in memory only: nothing
// about a sender is written anywhere, and a restart forgets it all.
type reportLimits struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

type reportLimit struct {
	key    string
	max    int
	window time.Duration
}

var reportCounts = &reportLimits{seen: map[string][]time.Time{}}

// ResetReportLimits forgets every counted report (tests).
func ResetReportLimits() {
	reportCounts.mu.Lock()
	reportCounts.seen = map[string][]time.Time{}
	reportCounts.mu.Unlock()
}

// room says whether every limit still has room for one more report.
func (l *reportLimits) room(now time.Time, limits ...reportLimit) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, lim := range limits {
		kept := l.seen[lim.key][:0]
		for _, t := range l.seen[lim.key] {
			if now.Sub(t) < lim.window {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.seen, lim.key)
		} else {
			l.seen[lim.key] = kept
		}
		if len(kept) >= lim.max {
			return false
		}
	}
	return true
}

// count records one stored report against every limit. Only stored reports
// are counted, so the daily cap also bounds how much is remembered here.
func (l *reportLimits) count(now time.Time, limits ...reportLimit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, lim := range limits {
		l.seen[lim.key] = append(l.seen[lim.key], now)
	}
}

// reportSender names where a report came from, for the limits only: a short
// hash, never the address itself, never stored or logged. Behind a platform
// router the direct peer is a private address and the router adds the real
// one as the last X-Forwarded-For entry (Heroku does). A peer on a public
// address is taken as it is, so the header cannot be used to dodge the limits.
func reportSender(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			host = last
		}
	}
	sum := sha256.Sum256([]byte(host))
	return hex.EncodeToString(sum[:8])
}

// cleanReportText trims a report's text and drops control characters (the
// database refuses a NUL); line breaks and tabs stay.
func cleanReportText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// ---- handlers ----

// CreateEventReportHandler stores a "Report this page" message about a public
// event page: POST /api/v0/e/{slug}/report with {"reason": "...", "contact":
// ""}. No login. It is kept in check without a CAPTCHA: a field that people
// never see and only form bots fill, limits per sender and per page, and a
// daily cap. The reason and the contact are never logged.
func CreateEventReportHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !reportsReady.Load() {
			encodeError(w, reportsUnavailable, http.StatusServiceUnavailable)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxReportBody)
		defer r.Body.Close()
		var body struct {
			Reason  string `json:"reason"`
			Contact string `json:"contact"`
			Subject string `json:"subject"` // the field people never see
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		thanks := func() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			encodeResponse(w, r, map[string]string{"message": reportThanks})
		}
		if strings.TrimSpace(body.Subject) != "" {
			thanks() // a form bot: the same answer, nothing kept
			return
		}

		reason := cleanReportText(body.Reason)
		contact := strings.TrimSpace(body.Contact)
		if utf8.RuneCountInString(reason) < minReportReason {
			encodeError(w, "Please say what is wrong with this page", http.StatusBadRequest)
			return
		}
		if utf8.RuneCountInString(reason) > maxReportReason {
			encodeError(w, "The report must be at most 2000 characters", http.StatusBadRequest)
			return
		}
		if contact != "" {
			addr, err := mail.ParseAddress(contact)
			if err != nil || addr.Address != contact || len(contact) > maxReportContact {
				encodeError(w, "The email address does not look right. It is optional: leave it empty or correct it", http.StatusBadRequest)
				return
			}
		}

		event, err := findPublicEvent(cfg.DB, r.PathValue("slug"))
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				encodeError(w, "Event not found", http.StatusNotFound)
			} else {
				cfg.Logger.Error("failed to load the reported event", "error", err)
				encodeError(w, "Failed to send the report", http.StatusInternalServerError)
			}
			return
		}
		if event.TakenDownAt != nil {
			pageUnavailable(w)
			return
		}

		now := time.Now()
		sender := reportSender(r)
		limits := []reportLimit{
			{key: "sender:" + sender, max: reportsPerSender, window: time.Hour},
			{key: "sender:" + sender + ":page:" + strconv.FormatUint(uint64(event.ID), 10), max: reportsPerSenderPage, window: 24 * time.Hour},
		}
		if !reportCounts.room(now, limits...) {
			encodeError(w, reportLimitMessage, http.StatusTooManyRequests)
			return
		}

		var aboutPage, today int64
		if err := cfg.DB.Model(&models.EventReport{}).Where("event_id = ?", event.ID).Count(&aboutPage).Error; err != nil {
			cfg.Logger.Error("failed to count reports", "error", err)
			encodeError(w, "Failed to send the report", http.StatusInternalServerError)
			return
		}
		if aboutPage >= reportsPerPage {
			encodeError(w, reportPageFullMessage, http.StatusTooManyRequests)
			return
		}
		if err := cfg.DB.Model(&models.EventReport{}).Where("created_at > ?", now.Add(-24*time.Hour)).Count(&today).Error; err != nil {
			cfg.Logger.Error("failed to count reports", "error", err)
			encodeError(w, "Failed to send the report", http.StatusInternalServerError)
			return
		}
		if today >= reportsPerDay {
			encodeError(w, reportBusyMessage, http.StatusTooManyRequests)
			return
		}

		report := models.EventReport{EventID: event.ID, Reason: reason, Contact: contact}
		if err := cfg.DB.Create(&report).Error; err != nil {
			cfg.Logger.Error("failed to store report", "error", err)
			encodeError(w, "Failed to send the report", http.StatusInternalServerError)
			return
		}
		reportCounts.count(now, limits...)
		cfg.Logger.Info("page reported", "event_id", event.ID, "report_id", report.ID)
		thanks()
	}
}

type reportedPage struct {
	ID          uint       `json:"id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	TakenDownAt *time.Time `json:"taken_down_at"`
	Deleted     bool       `json:"deleted,omitempty"`
}

type reportItem struct {
	ID        uint          `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	Reason    string        `json:"reason"`
	Contact   string        `json:"contact"`
	Page      *reportedPage `json:"page"`
}

// ListEventReportsHandler gives the site's team the reports, newest first,
// and every page that is taken down: GET /api/v0/reports.
func ListEventReportsHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if siteAdmin(cfg, w, r) == nil {
			return
		}

		var reports []models.EventReport
		if err := cfg.DB.Order("created_at DESC, id DESC").Limit(maxListedReports).Find(&reports).Error; err != nil {
			cfg.Logger.Error("failed to list reports", "error", err)
			encodeError(w, "Failed to load reports", http.StatusInternalServerError)
			return
		}

		// The pages the reports are about (a deleted one still has its name)
		// and every page that is down.
		ids := make([]uint, 0, len(reports))
		for _, rep := range reports {
			ids = append(ids, rep.EventID)
		}
		query := cfg.DB.Unscoped().Select("id", "name", "slug", "taken_down_at", "deleted_at")
		if len(ids) > 0 {
			query = query.Where("id IN ? OR (taken_down_at IS NOT NULL AND deleted_at IS NULL)", ids)
		} else {
			query = query.Where("taken_down_at IS NOT NULL AND deleted_at IS NULL")
		}
		var events []models.Event
		if err := query.Order("taken_down_at DESC NULLS LAST, id DESC").Find(&events).Error; err != nil {
			cfg.Logger.Error("failed to load reported pages", "error", err)
			encodeError(w, "Failed to load reports", http.StatusInternalServerError)
			return
		}

		pages := make(map[uint]*reportedPage, len(events))
		down := make([]*reportedPage, 0)
		for i := range events {
			e := &events[i]
			page := &reportedPage{ID: e.ID, Name: e.Name, Slug: e.Slug, TakenDownAt: e.TakenDownAt, Deleted: e.DeletedAt.Valid}
			pages[e.ID] = page
			if e.TakenDownAt != nil && !e.DeletedAt.Valid {
				down = append(down, page)
			}
		}

		items := make([]reportItem, 0, len(reports))
		for _, rep := range reports {
			items = append(items, reportItem{ID: rep.ID, CreatedAt: rep.CreatedAt, Reason: rep.Reason, Contact: rep.Contact, Page: pages[rep.EventID]})
		}

		w.Header().Set("Cache-Control", "no-store")
		encodeResponse(w, r, map[string]interface{}{"reports": items, "taken_down": down})
	}
}

// DeleteEventReportHandler removes one report for good, the reporter's
// contact included: DELETE /api/v0/reports/{id}. Site team only.
func DeleteEventReportHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin := siteAdmin(cfg, w, r)
		if admin == nil {
			return
		}
		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid report ID", http.StatusBadRequest)
			return
		}
		res := cfg.DB.Delete(&models.EventReport{}, id)
		if res.Error != nil {
			cfg.Logger.Error("failed to remove report", "error", res.Error, "report_id", id)
			encodeError(w, "Failed to remove the report", http.StatusInternalServerError)
			return
		}
		if res.RowsAffected == 0 {
			encodeError(w, "Report not found", http.StatusNotFound)
			return
		}
		cfg.Logger.Info("report removed", "report_id", id, "by_user_id", admin.ID)
		encodeResponse(w, r, map[string]string{"message": "Report removed"})
	}
}

// SetEventTakedownHandler takes an event page down or brings it back:
// PUT /api/v0/events/{id}/takedown with {"down": true} or {"down": false}.
// Site team only. One column of one row changes; nothing is deleted, and the
// organisers keep the event in their own account.
func SetEventTakedownHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin := siteAdmin(cfg, w, r)
		if admin == nil {
			return
		}
		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid event ID", http.StatusBadRequest)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxReportBody)
		defer r.Body.Close()
		var body struct {
			Down *bool `json:"down"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Down == nil {
			encodeError(w, `Send {"down": true} or {"down": false}`, http.StatusBadRequest)
			return
		}

		var event models.Event
		if err := cfg.DB.First(&event, id).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		var res *gorm.DB
		if *body.Down {
			// (a page that is already down keeps the time it went down)
			res = cfg.DB.Exec("UPDATE events SET taken_down_at = ? WHERE id = ? AND deleted_at IS NULL AND taken_down_at IS NULL", time.Now().UTC(), event.ID)
		} else {
			res = cfg.DB.Exec("UPDATE events SET taken_down_at = NULL WHERE id = ? AND deleted_at IS NULL", event.ID)
		}
		if res.Error != nil {
			cfg.Logger.Error("failed to change takedown", "error", res.Error, "event_id", event.ID)
			encodeError(w, "Failed to change the page", http.StatusInternalServerError)
			return
		}
		var after models.Event
		if err := cfg.DB.First(&after, event.ID).Error; err != nil {
			cfg.Logger.Error("failed to reload event after takedown", "error", err, "event_id", id)
			encodeError(w, "Failed to change the page", http.StatusInternalServerError)
			return
		}
		if *body.Down {
			cfg.Logger.Info("event page taken down", "event_id", after.ID, "slug", after.Slug, "by_user_id", admin.ID)
		} else {
			cfg.Logger.Info("event page brought back", "event_id", after.ID, "slug", after.Slug, "by_user_id", admin.ID)
		}
		encodeResponse(w, r, reportedPage{ID: after.ID, Name: after.Name, Slug: after.Slug, TakenDownAt: after.TakenDownAt})
	}
}
