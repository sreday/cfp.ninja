package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/sreday/cfp.ninja/pkg/conf42"
	"github.com/sreday/cfp.ninja/pkg/models"
	"github.com/sreday/cfp.ninja/pkg/tasks"
)

func conf42Entry(name, date, shortURL, cfpSlug string, oldShortURLs ...string) conf42.EventEntry {
	e := conf42.EventEntry{Name: name, Date: date, Location: "online", ShortURL: shortURL, OldShortURLs: oldShortURLs}
	if cfpSlug != "" {
		e.CFPURL = "https://cfp.ninja/e/" + cfpSlug
	}
	return e
}

func conf42Event(t *testing.T, slug string) models.Event {
	t.Helper()
	var e models.Event
	if err := testConfig.DB.Where("slug = ?", slug).First(&e).Error; err != nil {
		t.Fatalf("event %s: %v", slug, err)
	}
	return e
}

func conf42Count(slugPattern string) int64 {
	var n int64
	testConfig.DB.Model(&models.Event{}).Where("slug LIKE ?", slugPattern).Count(&n)
	return n
}

func conf42Cleanup() {
	db := testConfig.DB
	var ids []uint
	db.Unscoped().Model(&models.Event{}).Where("slug LIKE ?", "conf42-%-2099").Pluck("id", &ids)
	if len(ids) == 0 {
		return
	}
	db.Unscoped().Where("event_id IN ?", ids).Delete(&models.Proposal{})
	db.Where("event_id IN ?", ids).Delete(&models.EventSlugAlias{})
	db.Exec("DELETE FROM event_organizers WHERE event_id IN ?", ids)
	db.Unscoped().Where("id IN ?", ids).Delete(&models.Event{})
}

// Renaming an entry in the Conf42 metadata (new name, short_url and cfp_url,
// the old short_url kept in old_short_urls) renames the cfp.ninja event in
// place: same id, same proposals, no second event, and the old link still
// resolves.
func TestConf42Sync_RenameKeepsProposals(t *testing.T) {
	db := testConfig.DB
	conf42Cleanup()
	defer conf42Cleanup()
	now := time.Date(2098, 6, 1, 12, 0, 0, 0, time.UTC)
	organisers := []uint{userAdmin.ID}

	before := &conf42.Metadata{Events: []conf42.EventEntry{
		conf42Entry("Machine Learning", "2099-02-18", "ml2099", "conf42-ml-2099"),
		conf42Entry("Chaos Engineering", "2099-12-16", "chaos2099", "conf42-chaos-2099", "ce2099"),
	}}
	created, _, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, before, organisers, now)
	if created != 2 {
		t.Fatalf("created %d events, want 2", created)
	}
	ml := conf42Event(t, "conf42-ml-2099")
	chaos := conf42Event(t, "conf42-chaos-2099")
	for _, title := range []string{"Talk one", "Talk two", "Talk three"} {
		p := models.Proposal{EventID: ml.ID, Title: title, Abstract: "x", CreatedByID: &userSpeaker.ID}
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("create proposal: %v", err)
		}
	}

	after := &conf42.Metadata{Events: []conf42.EventEntry{
		conf42Entry("Software Factory", "2099-02-18", "softwarefactory2099", "conf42-softwarefactory-2099", "ml2099"),
		conf42Entry("Chaos Engineering", "2099-12-16", "chaos2099", "conf42-chaos-2099", "ce2099"),
	}}
	created, updated, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, after, organisers, now)
	if created != 0 || updated != 1 {
		t.Fatalf("rename sync: created %d updated %d, want 0 and 1", created, updated)
	}

	sf := conf42Event(t, "conf42-softwarefactory-2099")
	if sf.ID != ml.ID {
		t.Errorf("event id changed: %d -> %d", ml.ID, sf.ID)
	}
	if sf.Name != "Conf42 Software Factory 2099" {
		t.Errorf("name = %q", sf.Name)
	}
	if sf.Website != "https://www.conf42.com/softwarefactory2099" {
		t.Errorf("website = %q", sf.Website)
	}
	if sf.Tags != "conf42,software-factory,ai,devops" {
		t.Errorf("tags = %q", sf.Tags)
	}
	if sf.CFPStatus != models.CFPStatusOpen || !sf.CFPCloseAt.Equal(ml.CFPCloseAt) {
		t.Errorf("CFP changed: status %s, closes %v (was %v)", sf.CFPStatus, sf.CFPCloseAt, ml.CFPCloseAt)
	}
	var proposals int64
	db.Model(&models.Proposal{}).Where("event_id = ?", sf.ID).Count(&proposals)
	if proposals != 3 {
		t.Errorf("proposals on the renamed event: %d, want 3", proposals)
	}
	if n := conf42Count("conf42-%-2099"); n != 2 {
		t.Errorf("conf42 2099 events: %d, want 2 (no empty duplicate)", n)
	}
	if n := conf42Count("conf42-ml-2099"); n != 0 {
		t.Errorf("an event still lives at the old slug")
	}

	// Chaos already lives at its cfp_url slug: untouched, no alias.
	chaosAfter := conf42Event(t, "conf42-chaos-2099")
	if chaosAfter.ID != chaos.ID || !chaosAfter.UpdatedAt.Equal(chaos.UpdatedAt) {
		t.Errorf("chaos event was touched")
	}
	var chaosAliases int64
	db.Model(&models.EventSlugAlias{}).Where("event_id = ?", chaos.ID).Count(&chaosAliases)
	if chaosAliases != 0 {
		t.Errorf("chaos got %d aliases, want 0", chaosAliases)
	}

	// The old link answers with the renamed event; the new one too.
	for _, slug := range []string{"conf42-ml-2099", "conf42-softwarefactory-2099"} {
		resp := doGet("/api/v0/e/" + slug)
		assertStatus(t, resp, http.StatusOK)
		var got EventResponse
		if err := parseJSON(resp, &got); err != nil {
			t.Fatalf("parse: %v", err)
		}
		if got.ID != sf.ID || got.Slug != "conf42-softwarefactory-2099" {
			t.Errorf("GET /e/%s = id %d slug %q", slug, got.ID, got.Slug)
		}
	}

	// Nobody else can take the old slug.
	resp := doPost("/api/v0/events", map[string]interface{}{
		"name": "Squatter", "slug": "conf42-ml-2099",
		"start_date": "2099-03-01T00:00:00Z", "end_date": "2099-03-02T00:00:00Z",
	}, adminToken)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("creating an event on an aliased slug: status %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()

	// A second sync changes nothing.
	created, updated, _ = tasks.SyncConf42Metadata(db, testConfig.Logger, after, organisers, now)
	if created != 0 || updated != 0 {
		t.Errorf("second sync: created %d updated %d, want 0 and 0", created, updated)
	}
	if n := conf42Count("conf42-%-2099"); n != 2 {
		t.Errorf("conf42 2099 events after the second sync: %d, want 2", n)
	}
}

// An old_short_urls entry never takes over an event that has an entry of its
// own in the metadata.
func TestConf42Sync_RenameLeavesLiveEntriesAlone(t *testing.T) {
	db := testConfig.DB
	conf42Cleanup()
	defer conf42Cleanup()
	now := time.Date(2098, 6, 1, 12, 0, 0, 0, time.UTC)

	meta := &conf42.Metadata{Events: []conf42.EventEntry{
		conf42Entry("Golang", "2099-05-13", "golang2099", "conf42-golang-2099"),
	}}
	tasks.SyncConf42Metadata(db, testConfig.Logger, meta, nil, now)
	golang := conf42Event(t, "conf42-golang-2099")

	meta.Events = append(meta.Events, conf42Entry("Agent DLC", "2099-05-27", "agentdlc2099", "conf42-agentdlc-2099", "golang2099"))
	created, _, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, meta, nil, now)
	if created != 1 {
		t.Errorf("created %d, want 1 new event", created)
	}
	if got := conf42Event(t, "conf42-golang-2099"); got.ID != golang.ID {
		t.Errorf("the live golang event was taken over")
	}
	conf42Event(t, "conf42-agentdlc-2099")
}

// cfp: false (Remix) never gets a CFP: nothing is created, an open one
// without proposals is hidden, and one with proposals is closed and kept.
func TestConf42Sync_NoCFP(t *testing.T) {
	db := testConfig.DB
	conf42Cleanup()
	defer conf42Cleanup()
	now := time.Date(2098, 6, 1, 12, 0, 0, 0, time.UTC)
	no := false

	// An earlier sync opened CFPs for both.
	withCFP := &conf42.Metadata{Events: []conf42.EventEntry{
		conf42Entry("Remix", "2099-08-19", "remix2099", ""),
		conf42Entry("Encore", "2099-08-26", "encore2099", ""),
	}}
	tasks.SyncConf42Metadata(db, testConfig.Logger, withCFP, nil, now)
	remix := conf42Event(t, "conf42-remix-2099")
	encore := conf42Event(t, "conf42-encore-2099")
	p := models.Proposal{EventID: encore.ID, Title: "Stray talk", Abstract: "x", CreatedByID: &userSpeaker.ID}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("create proposal: %v", err)
	}

	noCFP := &conf42.Metadata{Events: []conf42.EventEntry{
		{Name: "Remix", Date: "2099-08-05", ShortURL: "remix2099", CFP: &no},
		{Name: "Encore", Date: "2099-08-26", ShortURL: "encore2099", CFP: &no},
		{Name: "Replay", Date: "2099-09-02", ShortURL: "replay2099", CFP: &no},
	}}
	created, updated, _ := tasks.SyncConf42Metadata(db, testConfig.Logger, noCFP, nil, now)
	if created != 0 || updated != 2 {
		t.Errorf("no-CFP sync: created %d updated %d, want 0 and 2", created, updated)
	}
	if got := conf42Event(t, "conf42-remix-2099"); got.ID != remix.ID || got.CFPStatus != models.CFPStatusDraft {
		t.Errorf("empty Remix CFP: status %s, want draft", got.CFPStatus)
	}
	if got := conf42Event(t, "conf42-encore-2099"); got.CFPStatus != models.CFPStatusClosed {
		t.Errorf("CFP with a proposal: status %s, want closed", got.CFPStatus)
	}
	var kept int64
	db.Model(&models.Proposal{}).Where("event_id = ?", encore.ID).Count(&kept)
	if kept != 1 {
		t.Errorf("proposals kept: %d, want 1", kept)
	}
	if n := conf42Count("conf42-replay-2099"); n != 0 {
		t.Errorf("a CFP was created for a cfp: false event")
	}
	resp := doGet("/api/v0/e/conf42-remix-2099")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("hidden Remix CFP: status %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()

	created, updated, _ = tasks.SyncConf42Metadata(db, testConfig.Logger, noCFP, nil, now)
	if created != 0 || updated != 0 {
		t.Errorf("second no-CFP sync: created %d updated %d, want 0 and 0", created, updated)
	}
}
