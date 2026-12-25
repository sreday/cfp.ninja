package tasks

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/sreday/cfp.ninja/pkg/conf42"
	"github.com/sreday/cfp.ninja/pkg/models"
	"github.com/sreday/cfp.ninja/pkg/sreday"
	"gorm.io/gorm"
)

var sources = []string{
	"https://sreday.com",
	"https://llmday.com",
	"https://devopsnotdead.com",
	"https://platformday.com",
}

// StartEventSync runs an immediate sync then repeats at the given interval until ctx is cancelled.
// Intended to be launched as a goroutine from main.
func StartEventSync(ctx context.Context, db *gorm.DB, logger *slog.Logger, interval time.Duration, organiserIDs []uint) {
	logger.Info("event sync starting", "interval", interval)
	syncAllSources(ctx, db, logger, organiserIDs)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("event sync stopped")
			return
		case <-ticker.C:
			syncAllSources(ctx, db, logger, organiserIDs)
		}
	}
}

// logoForSource returns the sticker image path for a known event source URL.
func logoForSource(sourceURL string) string {
	u, err := url.Parse(sourceURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "sreday.com"):
		return "/img/stickers/sreday.png"
	case strings.Contains(host, "llmday.com"):
		return "/img/stickers/llmday.png"
	case strings.Contains(host, "devopsnotdead.com"):
		return "/img/stickers/devopsnotdead.png"
	case strings.Contains(host, "platformday.com"):
		return "/img/stickers/platformday.png"
	case strings.Contains(host, "conf42.com"):
		return "/img/stickers/conf42.png"
	default:
		return ""
	}
}

// changedFields compares an existing event against proposed updates and returns
// a comma-separated list of field names that differ. Returns empty string if nothing changed.
func changedFields(existing models.Event, name, description, logoURL, contactEmail string, startDate, endDate time.Time, isPaid bool) string {
	var changed []string
	if existing.Name != name {
		changed = append(changed, "name")
	}
	if !existing.StartDate.Equal(startDate) {
		changed = append(changed, "start_date")
	}
	if !existing.EndDate.Equal(endDate) {
		changed = append(changed, "end_date")
	}
	if existing.Description != description {
		changed = append(changed, "description")
	}
	if existing.IsPaid != isPaid {
		changed = append(changed, "is_paid")
	}
	if existing.LogoURL != logoURL {
		changed = append(changed, "logo_url")
	}
	if existing.ContactEmail != contactEmail {
		changed = append(changed, "contact_email")
	}
	return strings.Join(changed, ",")
}

// renderDescription renders a Go text/template with event data.
// The template can use lowercase keys: {{ name }}, {{ location }}, {{ country }},
// {{ start_date }}, {{ end_date }}, {{ website }}, {{ slug }}.
// Returns empty string if the template is empty or on error.
func renderDescription(logger *slog.Logger, tmplStr string, event models.Event) string {
	if tmplStr == "" {
		return ""
	}

	funcs := template.FuncMap{
		"name":       func() string { return event.Name },
		"location":   func() string { return event.Location },
		"country":    func() string { return event.Country },
		"start_date": func() string { return event.StartDate.Format("2 January 2006") },
		"end_date":   func() string { return event.EndDate.Format("2 January 2006") },
		"website":    func() string { return event.Website },
		"slug":       func() string { return event.Slug },
	}

	t, err := template.New("desc").Funcs(funcs).Parse(tmplStr)
	if err != nil {
		logger.Error("failed to parse description template", "slug", event.Slug, "error", err)
		return ""
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, nil); err != nil {
		logger.Error("failed to render description template", "slug", event.Slug, "error", err)
		return ""
	}
	return buf.String()
}

func syncAllSources(ctx context.Context, db *gorm.DB, logger *slog.Logger, organiserIDs []uint) {
	totalCreated := 0
	totalUpdated := 0
	totalSkipped := 0

	for _, baseURL := range sources {
		select {
		case <-ctx.Done():
			return
		default:
		}

		created, updated, skipped, err := syncSource(db, logger, baseURL, organiserIDs)
		if err != nil {
			logger.Error("failed to sync source", "url", baseURL, "error", err)
			continue
		}
		totalCreated += created
		totalUpdated += updated
		totalSkipped += skipped
	}

	// Conf42
	select {
	case <-ctx.Done():
		return
	default:
	}

	created, updated, skipped, err := syncConf42(db, logger, organiserIDs)
	if err != nil {
		logger.Error("failed to sync conf42", "error", err)
	} else {
		totalCreated += created
		totalUpdated += updated
		totalSkipped += skipped
	}

	logger.Info("event sync completed", "created", totalCreated, "updated", totalUpdated, "skipped", totalSkipped)
}

func syncSource(db *gorm.DB, logger *slog.Logger, baseURL string, organiserIDs []uint) (created, updated, skipped int, err error) {
	client := sreday.NewClient()
	client.BaseURL = baseURL

	home, err := client.FetchHomeMetadata()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("fetching metadata from %s: %w", baseURL, err)
	}

	sitePrefix := getSitePrefix(baseURL)

	// Extract contact email from mailto field (e.g. "mailto:hello@sreday.com" -> "hello@sreday.com")
	contactEmail := strings.TrimPrefix(home.Mailto, "mailto:")

	// Upcoming events (CFP open)
	for _, ref := range home.Events {
		wasCreated, wasUpdated, syncErr := syncEvent(db, logger, client, ref, sitePrefix, baseURL, false, organiserIDs, home.DescriptionTemplate, contactEmail)
		if syncErr != nil {
			logger.Error("failed to sync event", "url", ref.URL, "error", syncErr)
			continue
		}
		if wasCreated {
			created++
		} else if wasUpdated {
			updated++
		} else {
			skipped++
		}
	}

	// Past events (CFP closed)
	for _, ref := range home.EventsPast {
		wasCreated, wasUpdated, syncErr := syncEvent(db, logger, client, ref, sitePrefix, baseURL, true, organiserIDs, home.DescriptionTemplate, contactEmail)
		if syncErr != nil {
			logger.Error("failed to sync event", "url", ref.URL, "error", syncErr)
			continue
		}
		if wasCreated {
			created++
		} else if wasUpdated {
			updated++
		} else {
			skipped++
		}
	}

	return created, updated, skipped, nil
}

// syncEvent processes a single event reference.
// Returns (true, false, nil) if created, (false, true, nil) if updated, (false, false, nil) if skipped.
func syncEvent(db *gorm.DB, logger *slog.Logger, client *sreday.Client, ref sreday.EventRef, sitePrefix, baseURL string, isPast bool, organiserIDs []uint, descriptionTemplate, contactEmail string) (created bool, updated bool, err error) {
	slug := slugFromCFPLink(ref.CFPLink)
	if slug == "" {
		slug = makeSlug(sitePrefix, ref.URL)
	}

	// Try to get actual start time from event metadata
	startDate := parseDateFromName(ref.Name)
	days := 1
	meta, fetchErr := client.FetchEventMetadata(ref.URL)
	if fetchErr == nil && meta != nil {
		if !meta.StartTime.IsZero() {
			startDate = meta.StartTime
		}
		if meta.Days > 0 {
			days = meta.Days
		}
	}

	endDate := startDate.AddDate(0, 0, days-1)

	// Build a temporary event for template rendering
	eventForTemplate := models.Event{
		Name:      ref.Name,
		Slug:      slug,
		Location:  extractLocationWithoutCountry(ref.Location),
		Country:   extractCountry(ref.Location),
		StartDate: startDate,
		EndDate:   endDate,
		Website:   resolveURL(baseURL, ref.URL),
	}
	description := renderDescription(logger, descriptionTemplate, eventForTemplate)

	logoURL := logoForSource(baseURL)

	// Check if already exists
	var existing models.Event
	if db.Where("slug = ?", slug).First(&existing).Error == nil {
		// One-time backfill: if the existing event has no timezone but we can
		// suggest one from the country, fill it in (never overwrite an
		// organizer-set value).
		tzBackfill := ""
		if existing.Timezone == "" {
			tzBackfill = suggestTimezoneFromCountry(extractCountry(ref.Location))
		}
		// Update existing event — preserve existing is_paid value
		diff := changedFields(existing, ref.Name, description, logoURL, contactEmail, startDate, endDate, existing.IsPaid)
		if diff == "" && tzBackfill == "" {
			return false, false, nil // nothing changed, skip
		}
		updates := map[string]interface{}{
			"name":          ref.Name,
			"start_date":    startDate,
			"end_date":      endDate,
			"description":   description,
			"logo_url":      logoURL,
			"contact_email": contactEmail,
		}
		if tzBackfill != "" {
			updates["timezone"] = tzBackfill
			if diff == "" {
				diff = "timezone"
			} else {
				diff += ",timezone"
			}
		}
		if err := db.Model(&existing).Updates(updates).Error; err != nil {
			return false, false, fmt.Errorf("updating event %s: %w", slug, err)
		}
		logger.Info("updated event", "slug", slug, "name", ref.Name, "changed", diff)
		return false, true, nil
	}

	// Compute CFP dates
	now := time.Now()
	cfpOpenAt := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	cfpCloseAt := time.Date(startDate.Year(), startDate.Month(), startDate.Day()-28, 23, 59, 0, 0, time.UTC)

	// For upcoming events close to start, ensure cfpCloseAt is not in the past
	if !isPast && cfpCloseAt.Before(now) {
		cfpCloseAt = time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 0, 0, time.UTC)
	}

	cfpStatus := models.CFPStatusOpen
	if isPast {
		cfpStatus = models.CFPStatusClosed
	}

	country := extractCountry(ref.Location)
	newEvent := models.Event{
		Name:         ref.Name,
		Slug:         slug,
		Description:  description,
		Location:     extractLocationWithoutCountry(ref.Location),
		Country:      country,
		Timezone:     suggestTimezoneFromCountry(country),
		StartDate:    startDate,
		EndDate:      endDate,
		Website:      resolveURL(baseURL, ref.URL),
		LogoURL:      logoURL,
		TermsURL:     termsURLForSource(baseURL),
		ContactEmail: contactEmail,
		CFPStatus:    cfpStatus,
		CFPOpenAt:    cfpOpenAt,
		CFPCloseAt:   cfpCloseAt,
		IsPaid:       true,
	}

	if len(organiserIDs) > 0 {
		newEvent.CreatedByID = &organiserIDs[0]
	}

	tx := db.Begin()
	if tx.Error != nil {
		return false, false, fmt.Errorf("begin transaction for %s: %w", slug, tx.Error)
	}
	defer tx.Rollback()

	if err := tx.Create(&newEvent).Error; err != nil {
		return false, false, fmt.Errorf("creating event %s: %w", slug, err)
	}

	if len(organiserIDs) > 0 {
		var users []models.User
		if err := tx.Where("id IN ?", organiserIDs).Find(&users).Error; err != nil {
			return false, false, fmt.Errorf("finding organiser users for %s: %w", slug, err)
		}
		if len(users) > 0 {
			if err := tx.Model(&newEvent).Association("Organizers").Append(&users); err != nil {
				return false, false, fmt.Errorf("assigning organisers to %s: %w", slug, err)
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		return false, false, fmt.Errorf("committing event %s: %w", slug, err)
	}

	logger.Info("created event", "slug", slug, "name", ref.Name)
	return true, false, nil
}

func syncConf42(db *gorm.DB, logger *slog.Logger, organiserIDs []uint) (created, updated, skipped int, err error) {
	client := conf42.NewClient()
	meta, err := client.FetchMetadata()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("fetching conf42 metadata: %w", err)
	}
	created, updated, skipped = SyncConf42Metadata(db, logger, meta, organiserIDs, time.Now())
	return created, updated, skipped, nil
}

// SyncConf42Metadata brings the Conf42 events in line with the parsed
// metadata.yml: new events are created, changed ones updated, an event whose
// entry was renamed (old_short_urls) is renamed in place with its proposals,
// and an entry marked cfp: false never has an open CFP.
func SyncConf42Metadata(db *gorm.DB, logger *slog.Logger, meta *conf42.Metadata, organiserIDs []uint, now time.Time) (created, updated, skipped int) {
	const conf42ContactEmail = "hello@conf42.com"

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	// Slugs that belong to an entry of their own. A rename never takes one of
	// these over, whatever an old_short_urls list says.
	currentSlugs := map[string]bool{}
	for _, entry := range meta.Events {
		if s := conf42EventSlug(entry); s != "" {
			currentSlugs[s] = true
		}
	}

	for _, entry := range meta.Events {
		eventDate, parseErr := time.Parse("2006-01-02", entry.Date)
		if parseErr != nil {
			logger.Error("failed to parse conf42 event date", "date", entry.Date, "name", entry.Name, "error", parseErr)
			continue
		}

		// Skip past or today's events
		if !eventDate.After(today) {
			continue
		}

		// The cfp_url slug wins over one derived from short_url, so renaming an
		// event's short_url (ce2026 -> chaos2026) keeps its existing CFP and
		// submissions instead of creating a second, empty event.
		slug := conf42EventSlug(entry)
		if slug == "" {
			logger.Error("failed to generate conf42 slug", "short_url", entry.ShortURL, "name", entry.Name)
			continue
		}

		// No CFP for this event (Remix): nothing is created, and a CFP that
		// an earlier sync opened is taken down. With no proposals it is
		// hidden; with proposals it is closed so they stay visible to the
		// organisers.
		if !entry.HasCFP() {
			var open models.Event
			if db.Where("slug = ? AND cfp_status IN ?", slug, []models.CFPStatus{models.CFPStatusOpen, models.CFPStatusReviewing}).First(&open).Error == nil {
				var proposals int64
				db.Model(&models.Proposal{}).Where("event_id = ?", open.ID).Count(&proposals)
				status := models.CFPStatusDraft
				if proposals > 0 {
					status = models.CFPStatusClosed
				}
				if err := db.Model(&open).Update("cfp_status", status).Error; err != nil {
					logger.Error("failed to take down conf42 CFP", "slug", slug, "error", err)
					continue
				}
				logger.Info("took down CFP of an event without one", "slug", slug, "status", status, "proposals", proposals)
				updated++
				continue
			}
			skipped++
			continue
		}

		year := eventDate.Year()
		eventName := fmt.Sprintf("Conf42 %s %d", entry.Name, year)

		// Render description from template, fall back to entry.Description
		eventForTemplate := models.Event{
			Name:      eventName,
			Slug:      slug,
			Location:  "Online",
			StartDate: eventDate,
			EndDate:   eventDate,
			Website:   fmt.Sprintf("https://www.conf42.com/%s", entry.ShortURL),
		}
		description := renderDescription(logger, meta.DescriptionTemplate, eventForTemplate)
		if description == "" {
			description = entry.Description
		}

		conf42Logo := "/img/stickers/conf42.png"

		// Check if already exists
		var existing models.Event
		found := db.Where("slug = ?", slug).First(&existing).Error == nil
		renamed, renameFailed := false, false
		if !found {
			// The entry was renamed: its event still lives under the slug of
			// an old short_url. Move that event to the new slug, proposals
			// and all, and keep the old slug as an alias.
			for _, oldShort := range entry.OldShortURLs {
				oldSlug := conf42Slug(oldShort)
				if oldSlug == "" || oldSlug == slug || currentSlugs[oldSlug] {
					continue
				}
				var old models.Event
				if db.Where("slug = ?", oldSlug).First(&old).Error != nil {
					continue
				}
				if err := renameConf42Event(db, &old, slug, conf42Tags(entry.Name)); err != nil {
					logger.Error("failed to rename conf42 event", "from", oldSlug, "to", slug, "error", err)
					renameFailed = true
					break
				}
				var proposals int64
				db.Model(&models.Proposal{}).Where("event_id = ?", old.ID).Count(&proposals)
				logger.Info("renamed event", "from", oldSlug, "to", slug, "name", eventName, "proposals", proposals)
				existing, found, renamed = old, true, true
				break
			}
		}
		if renameFailed {
			// Never create a second, empty event next to one that could not
			// be renamed; the next sync tries again.
			continue
		}
		if found {
			// The CFP used to close 28 days before by default. An open one
			// still on that default moves; a date set by hand stays.
			if closeAt := conf42CloseAt(eventDate); existing.CFPCloseAt.Equal(eventDate.AddDate(0, 0, -28).Add(23*time.Hour+59*time.Minute)) &&
				!existing.CFPCloseAt.Equal(closeAt) && closeAt.After(now) {
				if err := db.Model(&existing).Update("cfp_close_at", closeAt).Error; err != nil {
					logger.Error("failed to move the cfp closing date", "slug", slug, "error", err)
				} else {
					logger.Info("cfp now closes a month before the event", "slug", slug, "closes", closeAt.Format("2006-01-02"))
				}
			}
			diff := changedFields(existing, eventName, description, conf42Logo, conf42ContactEmail, eventDate, eventDate, true)
			website := fmt.Sprintf("https://www.conf42.com/%s", entry.ShortURL)
			if existing.Website != website {
				if diff != "" {
					diff += ","
				}
				diff += "website"
			}
			if diff == "" {
				if renamed {
					updated++
				} else {
					skipped++
				}
				continue // nothing changed
			}
			updates := map[string]interface{}{
				"name":          eventName,
				"start_date":    eventDate,
				"end_date":      eventDate,
				"description":   description,
				"logo_url":      conf42Logo,
				"contact_email": conf42ContactEmail,
				"is_paid":       true,
				"website":       website,
			}
			if err := db.Model(&existing).Updates(updates).Error; err != nil {
				logger.Error("failed to update conf42 event", "slug", slug, "error", err)
				continue
			}
			logger.Info("updated event", "slug", slug, "name", eventName, "changed", diff)
			updated++
			continue
		}

		cfpOpenAt := today
		cfpCloseAt := conf42CloseAt(eventDate)
		if cfpCloseAt.Before(now) {
			cfpCloseAt = time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 0, 0, time.UTC)
		}

		newEvent := models.Event{
			Name:         eventName,
			Slug:         slug,
			Description:  description,
			Location:     "Online",
			Country:      "",
			IsOnline:     true,
			StartDate:    eventDate,
			EndDate:      eventDate,
			Website:      fmt.Sprintf("https://www.conf42.com/%s", entry.ShortURL),
			LogoURL:      conf42Logo,
			ContactEmail: conf42ContactEmail,
			Tags:         conf42Tags(entry.Name),
			CFPStatus:    models.CFPStatusOpen,
			CFPOpenAt:    cfpOpenAt,
			CFPCloseAt:   cfpCloseAt,
			TermsURL:     "https://www.conf42.com/terms-and-conditions.pdf",
			IsPaid:       true,
		}

		if len(organiserIDs) > 0 {
			newEvent.CreatedByID = &organiserIDs[0]
		}

		tx := db.Begin()
		if tx.Error != nil {
			logger.Error("failed to begin transaction", "slug", slug, "error", tx.Error)
			continue
		}

		if err := tx.Create(&newEvent).Error; err != nil {
			tx.Rollback()
			logger.Error("failed to create conf42 event", "slug", slug, "error", err)
			continue
		}

		if len(organiserIDs) > 0 {
			var users []models.User
			if err := tx.Where("id IN ?", organiserIDs).Find(&users).Error; err != nil {
				tx.Rollback()
				logger.Error("failed to find organiser users", "slug", slug, "error", err)
				continue
			}
			if len(users) > 0 {
				if err := tx.Model(&newEvent).Association("Organizers").Append(&users); err != nil {
					tx.Rollback()
					logger.Error("failed to assign organisers", "slug", slug, "error", err)
					continue
				}
			}
		}

		if err := tx.Commit().Error; err != nil {
			logger.Error("failed to commit conf42 event", "slug", slug, "error", err)
			continue
		}

		logger.Info("created event", "slug", slug, "name", eventName)
		created++
	}

	return created, updated, skipped
}

// renameConf42Event moves an event to a new slug in one transaction: the slug
// and tags change, the old slug becomes an alias, and an alias that pointed at
// the new slug (the event is taking an old slug back) is dropped. Proposals
// reference the event by id, so they stay with it.
func renameConf42Event(db *gorm.DB, event *models.Event, newSlug, tags string) error {
	oldSlug := event.Slug
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("slug = ?", newSlug).Delete(&models.EventSlugAlias{}).Error; err != nil {
			return err
		}
		if err := tx.Model(event).Updates(map[string]interface{}{"slug": newSlug, "tags": tags}).Error; err != nil {
			return err
		}
		var alias models.EventSlugAlias
		if err := tx.Where("slug = ?", oldSlug).First(&alias).Error; err == nil {
			return tx.Model(&alias).Update("event_id", event.ID).Error
		}
		return tx.Create(&models.EventSlugAlias{Slug: oldSlug, EventID: event.ID}).Error
	})
	if err != nil {
		event.Slug = oldSlug
		return err
	}
	event.Slug, event.Tags = newSlug, tags
	return nil
}

var conf42SlugRegex = regexp.MustCompile(`^([a-zA-Z]+)(\d{4})$`)

var cfpNinjaURLRegex = regexp.MustCompile(`^https?://(?:www\.)?cfp\.ninja/e/([a-z0-9][a-z0-9-]*)/?$`)

// conf42EventSlug returns the cfp.ninja slug for a Conf42 metadata entry: the
// slug in its cfp_url (e.g. "https://cfp.ninja/e/conf42-ce-2026") when it has
// one, otherwise the slug derived from short_url.
func conf42EventSlug(entry conf42.EventEntry) string {
	if m := cfpNinjaURLRegex.FindStringSubmatch(strings.TrimSpace(entry.CFPURL)); m != nil {
		return m[1]
	}
	return conf42Slug(entry.ShortURL)
}

// conf42Slug converts a Conf42 short_url (e.g. "golang2026") to a slug (e.g. "conf42-golang-2026").
func conf42Slug(shortURL string) string {
	matches := conf42SlugRegex.FindStringSubmatch(shortURL)
	if len(matches) != 3 {
		return ""
	}
	topic := strings.ToLower(matches[1])
	year := matches[2]
	return fmt.Sprintf("conf42-%s-%s", topic, year)
}

// conf42Tags maps a Conf42 event name to comma-separated tags.
func conf42Tags(name string) string {
	lower := strings.ToLower(name)

	tagMap := map[string]string{
		"machine learning":        "conf42,ml,ai",
		"sre":                     "conf42,sre,reliability",
		"cloud native":            "conf42,cloud,cloud-native",
		"golang":                  "conf42,go,golang",
		"database & data":         "conf42,database,data",
		"large language models":   "conf42,llm,ai",
		"observability":           "conf42,observability,monitoring",
		"autonomous agents":       "conf42,agents,ai",
		"devsecops":               "conf42,devsecops,security",
		"prompt engineering":      "conf42,prompt-engineering,ai",
		"platform engineering":    "conf42,platform-engineering,devops",
		"mlops":                   "conf42,mlops,ml",
		"chaos engineering":       "conf42,chaos-engineering,sre",
		"devops":                  "conf42,devops",
		"javascript":              "conf42,javascript,js",
		"python":                  "conf42,python",
		"rust":                    "conf42,rust",
		"quantum computing":       "conf42,quantum",
		"kubernetes":              "conf42,kubernetes,cloud",
		"artificial intelligence": "conf42,ai",
		"incident management":     "conf42,incident-management,sre",
		"software factory":               "conf42,software-factory,ai,devops",
		"infrastructure as code":         "conf42,iac,infrastructure,cloud",
		"agent dlc":                      "conf42,agents,ai,sdlc",
		"ai governance":                  "conf42,ai-governance,ai,security",
		"ai evals":                       "conf42,evals,ai,llm",
		"context engineering":            "conf42,context-engineering,ai,llm",
		"software delivery":              "conf42,software-delivery,devops,ci-cd",
		"software supply chain security": "conf42,supply-chain,security,devsecops",
		"ai agents":                      "conf42,agents,ai",
		"finops":                         "conf42,finops,cloud",
		"feature flags":                  "conf42,feature-flags,devops",
		"tokenomics":                     "conf42,tokenomics,ai",
		"database devops":                "conf42,database,devops",
	}

	// Longest key first, so "devsecops" is not answered by "devops" and the
	// result does not depend on map order.
	keys := make([]string, 0, len(tagMap))
	for key := range tagMap {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, key := range keys {
		if strings.Contains(lower, key) {
			return tagMap[key]
		}
	}

	return "conf42"
}

// termsURLForSource returns the terms & conditions URL for a known event source.
func termsURLForSource(sourceURL string) string {
	u, err := url.Parse(sourceURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "sreday.com"):
		return "https://sreday.com/assets/tnc.pdf"
	case strings.Contains(host, "llmday.com"):
		return "https://llmday.com/assets/tnc.pdf"
	case strings.Contains(host, "devopsnotdead.com"):
		return "https://devopsnotdead.com/assets/tnc.pdf"
	case strings.Contains(host, "platformday.com"):
		return "https://platformday.com/assets/tnc.pdf"
	case strings.Contains(host, "conf42.com"):
		return "https://www.conf42.com/terms-and-conditions.pdf"
	default:
		return ""
	}
}

// getSitePrefix extracts the site name from a URL hostname (e.g., "https://sreday.com" -> "sreday").
func getSitePrefix(sourceURL string) string {
	u, err := url.Parse(sourceURL)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	parts := strings.Split(host, ".")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

// slugFromCFPLink extracts a slug from a cfp.ninja link (e.g. "https://cfp.ninja/e/my-slug" -> "my-slug").
// Returns empty string if the link is empty or doesn't match the expected prefix.
func slugFromCFPLink(cfpLink string) string {
	const prefix = "https://cfp.ninja/e/"
	if strings.HasPrefix(cfpLink, prefix) {
		slug := strings.TrimPrefix(cfpLink, prefix)
		slug = strings.Trim(slug, "/")
		if slug != "" {
			return slug
		}
	}
	return ""
}

// makeSlug generates a slug from a site prefix and event URL path.
// For sreday, the slug is just the path. For other sites, it's prefixed.
func makeSlug(sitePrefix, eventURL string) string {
	slug := strings.Trim(eventURL, "./")
	if sitePrefix != "" {
		slug = sitePrefix + "-" + slug
	}
	return slug
}

func extractCountry(location string) string {
	parts := strings.Split(location, ",")
	if len(parts) >= 2 {
		return normalizeCountry(strings.TrimSpace(parts[len(parts)-1]))
	}
	return normalizeCountry(location)
}

// countryNormMap maps lowercase country names, codes, and common variations to a
// canonical short form. US states are mapped to "USA".
var countryNormMap = map[string]string{
	// United States
	"us": "USA", "usa": "USA", "united states": "USA", "united states of america": "USA",
	// US states (sometimes appear instead of country)
	"ny": "USA", "texas": "USA", "california": "USA",
	// United Kingdom
	"uk": "UK", "united kingdom": "UK", "england": "UK", "great britain": "UK", "gb": "UK",
	// Netherlands
	"nl": "Netherlands", "netherlands": "Netherlands", "the netherlands": "Netherlands",
	// Germany
	"de": "Germany", "germany": "Germany", "deutschland": "Germany",
	// France
	"fr": "France", "france": "France",
	// India
	"in": "India", "india": "India",
	// Brazil
	"br": "Brazil", "brazil": "Brazil", "brasil": "Brazil",
	// Portugal
	"pt": "Portugal", "portugal": "Portugal",
	// Spain
	"es": "Spain", "spain": "Spain",
	// Italy
	"it": "Italy", "italy": "Italy",
	// Japan
	"jp": "Japan", "japan": "Japan",
	// Australia
	"au": "Australia", "australia": "Australia",
	// Canada
	"ca": "Canada", "canada": "Canada",
	// Ireland
	"ie": "Ireland", "ireland": "Ireland",
	// Sweden
	"se": "Sweden", "sweden": "Sweden",
	// Switzerland
	"ch": "Switzerland", "switzerland": "Switzerland",
	// Belgium
	"be": "Belgium", "belgium": "Belgium",
	// Austria
	"at": "Austria", "austria": "Austria",
	// Poland
	"pl": "Poland", "poland": "Poland",
	// Czech Republic
	"cz": "Czechia", "czechia": "Czechia", "czech republic": "Czechia",
	// Singapore
	"sg": "Singapore", "singapore": "Singapore",
	// Israel
	"il": "Israel", "israel": "Israel",
}

// normalizeCountry maps common country name variations to a canonical form.
func normalizeCountry(raw string) string {
	// Strip trailing punctuation (e.g. "France." → "France")
	cleaned := strings.TrimRight(raw, ".")
	cleaned = strings.TrimSpace(cleaned)

	if norm, ok := countryNormMap[strings.ToLower(cleaned)]; ok {
		return norm
	}
	return cleaned
}

// countryTZMap maps canonical country names (the values produced by
// normalizeCountry) to IANA timezones. Ambiguous countries that span multiple
// zones (USA, Canada, Australia, Brazil) are intentionally absent — sync leaves
// timezone empty for those, and the organizer picks via the UI.
var countryTZMap = map[string]string{
	"UK":          "Europe/London",
	"Ireland":     "Europe/Dublin",
	"France":      "Europe/Paris",
	"Germany":     "Europe/Berlin",
	"Netherlands": "Europe/Amsterdam",
	"Belgium":     "Europe/Brussels",
	"Switzerland": "Europe/Zurich",
	"Austria":     "Europe/Vienna",
	"Italy":       "Europe/Rome",
	"Spain":       "Europe/Madrid",
	"Portugal":    "Europe/Lisbon",
	"Sweden":      "Europe/Stockholm",
	"Poland":      "Europe/Warsaw",
	"Czechia":     "Europe/Prague",
	"India":       "Asia/Kolkata",
	"Japan":       "Asia/Tokyo",
	"Singapore":   "Asia/Singapore",
	"Israel":      "Asia/Jerusalem",
}

// suggestTimezoneFromCountry returns the IANA timezone for the given canonical
// country, or empty string if the country is ambiguous or unrecognized.
func suggestTimezoneFromCountry(country string) string {
	return countryTZMap[country]
}

// extractLocationWithoutCountry strips only the last comma-segment (country) but keeps the rest.
// "Harness, New York, US" -> "Harness, New York"
// "London, UK" -> "London"
// "Online" -> "Online"
func extractLocationWithoutCountry(location string) string {
	parts := strings.Split(location, ",")
	if len(parts) >= 2 {
		return strings.TrimSpace(strings.Join(parts[:len(parts)-1], ","))
	}
	return strings.TrimSpace(location)
}

func extractCity(location string) string {
	parts := strings.Split(location, ",")
	if len(parts) >= 1 {
		return strings.TrimSpace(parts[0])
	}
	return location
}

func parseDateFromName(name string) time.Time {
	yearRegex := regexp.MustCompile(`\b(20\d{2})\b`)
	quarterRegex := regexp.MustCompile(`\bQ([1-4])\b`)

	year := time.Now().Year()
	month := time.January

	if matches := yearRegex.FindStringSubmatch(name); len(matches) > 1 {
		fmt.Sscanf(matches[1], "%d", &year)
	}

	if matches := quarterRegex.FindStringSubmatch(name); len(matches) > 1 {
		var q int
		fmt.Sscanf(matches[1], "%d", &q)
		switch q {
		case 1:
			month = time.January
		case 2:
			month = time.April
		case 3:
			month = time.July
		case 4:
			month = time.October
		}
	}

	return time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
}

func resolveURL(basePath, relativeURL string) string {
	relativeURL = strings.TrimPrefix(relativeURL, "./")

	base, err := url.Parse(basePath)
	if err != nil {
		return basePath
	}

	rel, err := url.Parse(relativeURL)
	if err != nil {
		return basePath + "/" + relativeURL
	}

	return base.ResolveReference(rel).String()
}

// conf42CloseAt is when a Conf42 CFP closes: the same day one month before
// the event (the month's last day when it has no such day), 23:59 UTC.
func conf42CloseAt(event time.Time) time.Time {
	last := time.Date(event.Year(), event.Month(), 0, 0, 0, 0, 0, time.UTC).Day()
	return time.Date(event.Year(), event.Month()-1, min(event.Day(), last), 23, 59, 0, 0, time.UTC)
}
