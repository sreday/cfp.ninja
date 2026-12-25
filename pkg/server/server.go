package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/sreday/cfp.ninja/pkg/api"
	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/database"
	"github.com/sreday/cfp.ninja/pkg/email"
	"github.com/sreday/cfp.ninja/pkg/models"
	"github.com/stripe/stripe-go/v82"
	"gorm.io/gorm"
)

// Option changes how SetupServer builds the server.
type Option func(*options)

type options struct {
	staticFS fs.FS
}

// WithStaticFS gives the server the app's static files, so it can write each
// page's title, description and summary into index.html before the app loads
// (api.PageHandler). Without it the static handler serves index.html as is.
func WithStaticFS(staticFS fs.FS) Option {
	return func(o *options) { o.staticFS = staticFS }
}

// SetupServer initializes config, database, and routes, returning the config and handler.
// This allows tests to reuse the exact same setup logic.
// The staticHandler parameter is optional - if nil, no static file serving is configured.
func SetupServer(staticHandler http.Handler, opts ...Option) (*config.Config, http.Handler, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	cfg, err := config.InitConfig()
	if err != nil {
		return nil, nil, err
	}

	// Initialize database
	db, err := database.InitDB(cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	cfg.DB = db

	// Auto-migrate if enabled
	if cfg.AutoMigrate {
		cfg.Logger.Info("running database migrations")
		if err := db.AutoMigrate(
			&models.User{},
			&models.Event{},
			&models.Proposal{},
			&models.SavedTalk{},
			&models.GameScore{},
			&models.GameTrace{},
			&models.EventSlugAlias{},
			&models.EventReport{},
		); err != nil {
			return nil, nil, err
		}
		// Create partial unique indexes for fields that can be empty
		if err := models.CreatePartialUniqueIndexes(db); err != nil {
			return nil, nil, err
		}
	}

	EnsureStatusChangedByColumn(db, cfg.Logger)
	EnsureProposalSourceColumn(db, cfg.Logger)
	EnsureGameScoresTable(db, cfg.Logger)
	EnsureGameTracesTable(db, cfg.Logger)
	EnsureGameColumns(db, cfg.Logger)
	EnsureEventSlugAliasesTable(db, cfg.Logger)
	EnsureUserPhotoColumn(db, cfg.Logger)
	EnsureReadOnlyProposalColumns(db, cfg.Logger)
	ApplyGameHumans(db, cfg.Logger)
	EnsureEventReportsTable(db, cfg.Logger)
	EnsureEventTakenDownColumn(db, cfg.Logger)
	api.SetReportsReady(ReportsReady(db, cfg.Logger))

	// Set Stripe API key once at startup (not per-request) to avoid data races
	if cfg.StripeSecretKey != "" {
		stripe.Key = cfg.StripeSecretKey
	}

	// Initialise email sender
	if cfg.ResendAPIKey != "" {
		cfg.EmailSender = email.NewResendSender(cfg.ResendAPIKey)
		cfg.Logger.Info("email notifications enabled (Resend)")
	} else {
		cfg.EmailSender = &email.NoopSender{Logger: cfg.Logger}
	}

	// Create mux and register routes
	mux := http.NewServeMux()
	RegisterRoutes(cfg, mux)

	// Fallback handler for SPA routing (only if staticHandler provided)
	if staticHandler != nil {
		if o.staticFS != nil {
			staticHandler = api.PageHandler(cfg, o.staticFS, staticHandler)
		}
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			// If it's an API route, return 404 (API routes are already registered)
			if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
				http.NotFound(w, r)
				return
			}
			staticHandler.ServeHTTP(w, r)
		})
	}

	// Wrap with security headers, request ID, compression, and request logging.
	// Order (outermost first): RequestID → RequestLogging → SecurityHeaders → Gzip → mux
	var handler http.Handler = mux
	handler = api.GzipHandler(handler)
	handler = api.SecurityHeaders(handler)
	handler = api.RequestLogging(cfg.Logger, handler)
	handler = api.RequestID(handler)

	return cfg, handler, nil
}

// RegisterRoutes registers all API routes on the given mux.
// Uses Go 1.22+ ServeMux path parameters to eliminate string-based routing.
func RegisterRoutes(cfg *config.Config, mux *http.ServeMux) {
	// Rate limiters for different endpoint groups.
	// In test mode (GO_TEST=1), use permissive limits to avoid flaky tests.
	var authLimiter, writeLimiter, readLimiter *api.RateLimiter
	if os.Getenv("GO_TEST") == "1" {
		authLimiter = api.NewRateLimiter(1000, 10000, cfg.TrustedProxies)
		writeLimiter = api.NewRateLimiter(1000, 10000, cfg.TrustedProxies)
		readLimiter = api.NewRateLimiter(1000, 10000, cfg.TrustedProxies)
	} else {
		authLimiter = api.NewRateLimiter(5, 10, cfg.TrustedProxies)   // 5 req/s, burst 10 (OAuth)
		writeLimiter = api.NewRateLimiter(10, 20, cfg.TrustedProxies) // 10 req/s, burst 20 (create/update)
		readLimiter = api.NewRateLimiter(30, 60, cfg.TrustedProxies)  // 30 req/s, burst 60 (public reads)
	}

	// Health check (no auth, no CORS, no rate limiting)
	mux.HandleFunc("/api/v0/health", api.HealthHandler(cfg))

	// For search engines and AI crawlers
	mux.HandleFunc("GET /robots.txt", api.RobotsHandler(cfg))
	mux.HandleFunc("GET /sitemap.xml", readLimiter.Middleware(api.SitemapHandler(cfg)))
	mux.HandleFunc("GET /llms.txt", readLimiter.Middleware(api.LlmsHandler(cfg)))

	// Public endpoints (no auth, with CORS, rate limited)
	mux.HandleFunc("/api/v0/config", api.CorsHandler(cfg, api.ConfigHandler(cfg)))
	mux.HandleFunc("GET /api/v0/stats", api.CorsHandler(cfg, readLimiter.Middleware(api.GetStatsHandler(cfg))))
	mux.HandleFunc("GET /api/v0/stats/proposals", api.AuthCorsHandler(cfg, readLimiter.Middleware(api.GetProposalStatsHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/stats/proposals", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/countries", api.CorsHandler(cfg, readLimiter.Middleware(api.GetCountriesHandler(cfg))))
	mux.HandleFunc("GET /api/v0/events", api.CorsHandler(cfg, readLimiter.Middleware(api.ListEventsHandler(cfg))))
	mux.HandleFunc("POST /api/v0/events", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.CreateEventHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/e/{slug}", api.CorsHandler(cfg, readLimiter.Middleware(api.GetEventBySlugHandler(cfg))))

	// "Report this page" (no login), and the site team's side of it: the list
	// of reports, removing one, taking a page down and bringing it back
	mux.HandleFunc("POST /api/v0/e/{slug}/report", api.CorsHandler(cfg, writeLimiter.Middleware(api.CreateEventReportHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/e/{slug}/report", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/reports", api.AuthCorsHandler(cfg, readLimiter.Middleware(api.ListEventReportsHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/reports", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("DELETE /api/v0/reports/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.DeleteEventReportHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/reports/{id}", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("PUT /api/v0/events/{id}/takedown", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.SetEventTakedownHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/takedown", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))

	// Auth endpoints - Google OAuth (rate limited)
	mux.HandleFunc("/api/v0/auth/google", api.CorsHandler(cfg, authLimiter.Middleware(api.GoogleAuthHandler(cfg))))
	mux.HandleFunc("/api/v0/auth/google/callback", api.CorsHandler(cfg, authLimiter.Middleware(api.GoogleCallbackHandler(cfg))))

	// Auth endpoints - GitHub OAuth (rate limited)
	mux.HandleFunc("/api/v0/auth/github", api.CorsHandler(cfg, authLimiter.Middleware(api.GitHubAuthHandler(cfg))))
	mux.HandleFunc("/api/v0/auth/github/callback", api.CorsHandler(cfg, authLimiter.Middleware(api.GitHubCallbackHandler(cfg))))
	mux.HandleFunc("/api/v0/auth/logout", api.CorsHandler(cfg, authLimiter.Middleware(api.LogoutHandler(cfg))))
	mux.HandleFunc("/api/v0/auth/me", api.AuthCorsHandler(cfg, api.GetMeHandler(cfg)))
	mux.HandleFunc("POST /api/v0/auth/accept-terms", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.AcceptTermsHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/auth/accept-terms", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/me/events", api.AuthCorsHandler(cfg, api.GetMyEventsHandler(cfg)))
	mux.HandleFunc("OPTIONS /api/v0/me/events", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/me/events/{id}", api.AuthCorsHandler(cfg, api.GetEventForOrganizerHandler(cfg)))
	mux.HandleFunc("OPTIONS /api/v0/me/events/{id}", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))

	// User profile (speaker defaults)
	mux.HandleFunc("PUT /api/v0/me/profile", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.UpdateProfileHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/me/profile", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))

	// Saved talks (user-owned reusable templates)
	mux.HandleFunc("GET /api/v0/me/talks", api.AuthCorsHandler(cfg, readLimiter.Middleware(api.ListMyTalksHandler(cfg))))
	mux.HandleFunc("POST /api/v0/me/talks", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.CreateMyTalkHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/me/talks", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("GET /api/v0/me/talks/{id}", api.AuthCorsHandler(cfg, readLimiter.Middleware(api.GetMyTalkHandler(cfg))))
	mux.HandleFunc("PUT /api/v0/me/talks/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.UpdateMyTalkHandler(cfg))))
	mux.HandleFunc("DELETE /api/v0/me/talks/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.DeleteMyTalkHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/me/talks/{id}", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("POST /api/v0/me/talks/from-proposal/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.SaveTalkFromProposalHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/me/talks/from-proposal/{id}", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))

	// Stripe webhook endpoint (no auth, no CORS - server-to-server from Stripe)
	// Frog Ninja scoreboard (cfp.ninja/game): public list, logged-in submit
	mux.HandleFunc("GET /api/v0/game/scores", api.CorsHandler(cfg, readLimiter.Middleware(api.OptionalAuthHandler(cfg, api.ListGameScoresHandler(cfg)))))
	mux.HandleFunc("POST /api/v0/game/scores", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.SubmitGameScoreHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/game/scores", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	// Frog Ninja run traces: anonymous event logs of finished runs, for finding bugs
	mux.HandleFunc("GET /api/v0/game/traces", api.CorsHandler(cfg, readLimiter.Middleware(api.ListGameTracesHandler(cfg))))
	mux.HandleFunc("POST /api/v0/game/traces", api.CorsHandler(cfg, writeLimiter.Middleware(api.OptionalAuthHandler(cfg, api.SubmitGameTraceHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/game/traces", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))
	// Frog Ninja appeals: "that automated verdict was wrong, it was me"
	mux.HandleFunc("POST /api/v0/game/appeal", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.AppealGameScoreHandler(cfg))))
	mux.HandleFunc("GET /api/v0/game/appeals", api.CorsHandler(cfg, readLimiter.Middleware(api.ListGameAppealsHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/game/appeal", api.CorsHandler(cfg, func(w http.ResponseWriter, r *http.Request) {}))

	mux.HandleFunc("POST /api/v0/webhooks/stripe", writeLimiter.Middleware(api.StripeWebhookHandler(cfg)))

	// Snort accepts the ticked talks of a Conf42 event (its own key)
	mux.HandleFunc("POST /api/v0/lineup/accept", writeLimiter.Middleware(api.AcceptLineupHandler(cfg)))

	// cors is a shorthand for the common CORS preflight handler
	cors := func(w http.ResponseWriter, r *http.Request) {}

	// Event endpoints (with path parameters)
	mux.HandleFunc("GET /api/v0/events/{id}", api.CorsHandler(cfg, api.GetEventByIDHandler(cfg)))
	mux.HandleFunc("PUT /api/v0/events/{id}", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.UpdateEventHandler(cfg)))))
	mux.HandleFunc("DELETE /api/v0/events/{id}", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.DeleteEventHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}", api.CorsHandler(cfg, cors))

	mux.HandleFunc("PUT /api/v0/events/{id}/cfp-status", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.UpdateCFPStatusHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/cfp-status", api.CorsHandler(cfg, cors))

	mux.HandleFunc("POST /api/v0/events/{id}/checkout", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.CreateEventCheckoutHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/checkout", api.CorsHandler(cfg, cors))

	mux.HandleFunc("GET /api/v0/events/{id}/proposals", api.CorsHandler(cfg, api.AuthHandler(cfg, api.GetEventProposalsHandler(cfg))))
	mux.HandleFunc("POST /api/v0/events/{id}/proposals", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.CreateProposalHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/proposals", api.CorsHandler(cfg, cors))

	mux.HandleFunc("GET /api/v0/events/{id}/proposals/export", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.ExportProposalsHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/proposals/export", api.CorsHandler(cfg, cors))

	mux.HandleFunc("POST /api/v0/events/{id}/proposals/{proposalId}/checkout", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.CreateProposalCheckoutHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/proposals/{proposalId}/checkout", api.CorsHandler(cfg, cors))

	mux.HandleFunc("GET /api/v0/events/{id}/organizers", api.CorsHandler(cfg, api.AuthHandler(cfg, api.GetEventOrganizersHandler(cfg))))
	mux.HandleFunc("POST /api/v0/events/{id}/organizers", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.AddOrganizerHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/organizers", api.CorsHandler(cfg, cors))
	mux.HandleFunc("DELETE /api/v0/events/{id}/organizers/{userId}", api.CorsHandler(cfg, writeLimiter.Middleware(api.AuthHandler(cfg, api.RemoveOrganizerHandler(cfg)))))
	mux.HandleFunc("OPTIONS /api/v0/events/{id}/organizers/{userId}", api.CorsHandler(cfg, cors))

	// Proposal endpoints (with path parameters)
	mux.HandleFunc("GET /api/v0/proposals/{id}", api.AuthCorsHandler(cfg, api.GetProposalHandler(cfg)))
	mux.HandleFunc("PUT /api/v0/proposals/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.UpdateProposalHandler(cfg))))
	mux.HandleFunc("DELETE /api/v0/proposals/{id}", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.DeleteProposalHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/proposals/{id}", api.CorsHandler(cfg, cors))

	mux.HandleFunc("PUT /api/v0/proposals/{id}/status", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.UpdateProposalStatusHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/proposals/{id}/status", api.CorsHandler(cfg, cors))

	mux.HandleFunc("PUT /api/v0/proposals/{id}/rating", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.UpdateProposalRatingHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/proposals/{id}/rating", api.CorsHandler(cfg, cors))

	mux.HandleFunc("PUT /api/v0/proposals/{id}/emergency-cancel", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.EmergencyCancelHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/proposals/{id}/emergency-cancel", api.CorsHandler(cfg, cors))

	mux.HandleFunc("PUT /api/v0/proposals/{id}/confirm", api.AuthCorsHandler(cfg, writeLimiter.Middleware(api.ConfirmAttendanceHandler(cfg))))
	mux.HandleFunc("OPTIONS /api/v0/proposals/{id}/confirm", api.CorsHandler(cfg, cors))

	// Store cleanup function for graceful shutdown
	cfg.Cleanup = func() {
		authLimiter.Stop()
		writeLimiter.Stop()
		readLimiter.Stop()
	}
}

// EnsureStatusChangedByColumn adds proposals.status_changed_by_id ("Accepted by ...")
// and its index when they are missing. Production never runs the full auto-migrate,
// so this one nullable column is added on its own at startup. Additive only: no
// existing column, row or index is touched. Errors are logged, not fatal.
func EnsureStatusChangedByColumn(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	if !m.HasColumn(&models.Proposal{}, "StatusChangedByID") {
		if err := m.AddColumn(&models.Proposal{}, "StatusChangedByID"); err != nil {
			logger.Error("failed to add proposals.status_changed_by_id", "error", err)
			return
		}
		logger.Info("added proposals.status_changed_by_id")
	}
	if !m.HasIndex(&models.Proposal{}, "StatusChangedByID") {
		if err := m.CreateIndex(&models.Proposal{}, "StatusChangedByID"); err != nil {
			logger.Error("failed to index proposals.status_changed_by_id", "error", err)
		}
	}
}

// EnsureProposalSourceColumn adds proposals.source (how a proposal reached us:
// "", "agent" or "cli") when it is missing. Additive only; errors are logged,
// not fatal.
func EnsureProposalSourceColumn(db *gorm.DB, logger *slog.Logger) {
	if err := db.Exec("ALTER TABLE proposals ADD COLUMN IF NOT EXISTS source varchar(16) NOT NULL DEFAULT ''").Error; err != nil {
		logger.Error("failed to add proposals.source", "error", err)
	}
}

// EnsureUserPhotoColumn adds users.photo (the speaker's default photo, a JPEG
// data URL) when it is missing. Additive only, one nullable column; errors are
// logged, not fatal. The column is not on the GORM model's normal loads (see
// models.User.Photo).
func EnsureUserPhotoColumn(db *gorm.DB, logger *slog.Logger) {
	if err := db.Exec("ALTER TABLE users ADD COLUMN IF NOT EXISTS photo text").Error; err != nil {
		logger.Error("failed to add users.photo", "error", err)
	}
}

// EnsureReadOnlyProposalColumns lets the read-only login that badger uses
// (Snore, Snort) read the columns Snort needs to start a headshot the moment a
// speaker confirms: the talk's title and abstract and the confirmation itself.
// The login already has hand-granted column access to proposals; it is found
// that way (any role other than this app's own with a column grant on
// proposals), so no role name or password lives in code. SELECT only, on
// these columns only. Errors are logged, not fatal.
func EnsureReadOnlyProposalColumns(db *gorm.DB, logger *slog.Logger) {
	var roles []string
	if err := db.Raw(`SELECT DISTINCT grantee FROM information_schema.column_privileges
		WHERE table_schema = current_schema() AND table_name = 'proposals' AND privilege_type = 'SELECT'
		AND grantee NOT IN (current_user, 'PUBLIC')`).Scan(&roles).Error; err != nil {
		logger.Error("failed to find the read-only login", "error", err)
		return
	}
	for _, r := range roles {
		q := `GRANT SELECT (id, event_id, title, abstract, status, speakers, created_at, deleted_at, attendance_confirmed, attendance_confirmed_at) ON proposals TO "` + strings.ReplaceAll(r, `"`, `""`) + `"`
		if err := db.Exec(q).Error; err != nil {
			logger.Error("failed to grant proposal columns to the read-only login", "error", err)
		}
	}
}

// EnsureEventReportsTable creates the event_reports table ("Report this page"
// messages) when it is missing. Production never runs the full auto-migrate,
// so this one new table is created on its own at startup. Additive only: no
// existing table, column, row or index is touched (the table has no foreign
// key, so not even a lock on events). Errors are logged, not fatal: without
// the table only reporting is off (ReportsReady).
func EnsureEventReportsTable(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	if m.HasTable(&models.EventReport{}) {
		return
	}
	if err := m.CreateTable(&models.EventReport{}); err != nil {
		logger.Error("failed to create event_reports", "error", err)
		return
	}
	logger.Info("created event_reports")
}

// EnsureEventTakenDownColumn adds events.taken_down_at (set while the site's
// team has a page taken down; NULL = live) when it is missing. Additive only:
// one nullable column with no default, so no existing row is rewritten. It
// waits at most five seconds for the table, so it can never queue behind a
// long query and hold up the pages; the next start tries again. Errors are
// logged, not fatal: without the column only takedowns are off (ReportsReady).
func EnsureEventTakenDownColumn(db *gorm.DB, logger *slog.Logger) {
	if db.Migrator().HasColumn(&models.Event{}, "taken_down_at") {
		return
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '5s'").Error; err != nil {
			return err
		}
		return tx.Exec("ALTER TABLE events ADD COLUMN IF NOT EXISTS taken_down_at timestamptz").Error
	})
	if err != nil {
		logger.Error("failed to add events.taken_down_at", "error", err)
		return
	}
	logger.Info("added events.taken_down_at")
}

// ReportsReady says whether the table and the column above are both there.
// Until they are, every page behaves as before and the report and takedown
// routes answer "not available" (api.SetReportsReady). It also says in the log
// how many other database logins can read event_reports, which holds the
// reporters' optional email addresses: it should be none.
func ReportsReady(db *gorm.DB, logger *slog.Logger) bool {
	m := db.Migrator()
	if !m.HasTable(&models.EventReport{}) || !m.HasColumn(&models.Event{}, "taken_down_at") {
		logger.Error("reports and takedowns are off: event_reports or events.taken_down_at is missing")
		return false
	}
	var others int64
	if err := db.Raw(`SELECT COUNT(DISTINCT grantee) FROM information_schema.role_table_grants
		WHERE table_schema = current_schema() AND table_name = 'event_reports'
		AND grantee NOT IN (current_user, 'PUBLIC')`).Scan(&others).Error; err != nil {
		logger.Warn("could not check who can read event_reports", "error", err)
	} else {
		logger.Info("reports and takedowns are on", "other_logins_reading_event_reports", others)
	}
	return true
}

// EnsureEventSlugAliasesTable creates the event_slug_aliases table (old /e/
// links of renamed events) when it is missing. Production never runs the full
// auto-migrate, so this one new table is created on its own at startup.
// Additive only: no existing table, column, row or index is touched. Errors
// are logged, not fatal: without the table only old links of renamed events
// fail.
func EnsureEventSlugAliasesTable(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	if m.HasTable(&models.EventSlugAlias{}) {
		return
	}
	if err := m.CreateTable(&models.EventSlugAlias{}); err != nil {
		logger.Error("failed to create event_slug_aliases", "error", err)
		return
	}
	logger.Info("created event_slug_aliases")
}

// EnsureGameScoresTable creates the game_scores table (the Frog Ninja scoreboard,
// cfp.ninja/game) when it is missing. Production never runs the full auto-migrate,
// so this one new table is created on its own at startup. Additive only: no
// existing table, column, row or index is touched. Errors are logged, not fatal:
// without the table only the scoreboard fails, the rest of the site is unaffected.
func EnsureGameScoresTable(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	if m.HasTable(&models.GameScore{}) {
		return
	}
	if err := m.CreateTable(&models.GameScore{}); err != nil {
		logger.Error("failed to create game_scores", "error", err)
		return
	}
	logger.Info("created game_scores")
}

// EnsureGameTracesTable creates the game_traces table (Frog Ninja run logs) when
// it is missing, the same additive way as EnsureGameScoresTable. Errors are
// logged, not fatal: without the table only run recording fails.
func EnsureGameTracesTable(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	if m.HasTable(&models.GameTrace{}) {
		return
	}
	if err := m.CreateTable(&models.GameTrace{}); err != nil {
		logger.Error("failed to create game_traces", "error", err)
		return
	}
	logger.Info("created game_traces")
}

// EnsureGameColumns adds the columns the Frog Ninja tables have gained since
// they were first created (the AI agents board, appeals, runs tied to players).
// Additive only, like the rest of the startup steps; errors are logged, not fatal.
func EnsureGameColumns(db *gorm.DB, logger *slog.Logger) {
	m := db.Migrator()
	add := func(model interface{}, table string, fields ...string) {
		if !m.HasTable(model) {
			return
		}
		for _, f := range fields {
			if m.HasColumn(model, f) {
				continue
			}
			if err := m.AddColumn(model, f); err != nil {
				logger.Error("failed to add game column", "table", table, "field", f, "error", err)
				continue
			}
			logger.Info("added game column", "table", table, "field", f)
		}
	}
	add(&models.GameScore{}, "game_scores", "AgentScore", "Appeal")
	add(&models.GameTrace{}, "game_traces", "UserID", "Agent")
}

// ApplyGameHumans moves the agent score of every player cleared on appeal
// (api.GameHumans) onto the players' board and closes their appeal.
func ApplyGameHumans(db *gorm.DB, logger *slog.Logger) {
	if len(api.GameHumans) == 0 || !db.Migrator().HasColumn(&models.GameScore{}, "AgentScore") {
		return
	}
	ids := make([]uint, 0, len(api.GameHumans))
	for id := range api.GameHumans {
		ids = append(ids, id)
	}
	err := db.Model(&models.GameScore{}).Where("user_id IN ? AND agent_score > 0", ids).Updates(map[string]interface{}{
		"score":       gorm.Expr("GREATEST(score, agent_score)"),
		"agent_score": 0,
		"appeal":      false,
	}).Error
	if err != nil {
		logger.Error("failed to apply game appeals", "error", err)
	}
}
