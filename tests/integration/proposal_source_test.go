package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/sreday/cfp.ninja/pkg/models"
	"github.com/sreday/cfp.ninja/pkg/server"
)

// A proposal remembers how it reached us: "agent" when the web form was opened
// from an AI assistant's link, "cli" for the command-line tool, "" otherwise.
// Anything else a client sends is dropped.
func TestProposalSource(t *testing.T) {
	now := time.Now()
	event := createTestEvent(adminToken, EventInput{
		Name:       "Proposal Source Test",
		Slug:       "proposal-source-" + fmt.Sprintf("%d", now.UnixNano()),
		StartDate:  now.AddDate(0, 1, 0).Format(time.RFC3339),
		EndDate:    now.AddDate(0, 1, 1).Format(time.RFC3339),
		CFPOpenAt:  now.AddDate(0, 0, -1).Format(time.RFC3339),
		CFPCloseAt: now.AddDate(0, 0, 7).Format(time.RFC3339),
	})
	updateCFPStatus(adminToken, event.ID, "open")

	cases := []struct {
		name, sent, header, want string
	}{
		{"web form", "", "", ""},
		{"assistant link", "agent", "", "agent"},
		{"command line", "", "cli", "cli"},
		{"made-up value is dropped", "vip", "", ""},
	}
	for i, c := range cases {
		raw, _ := json.Marshal(ProposalInput{
			Title:    fmt.Sprintf("Source %d", i),
			Abstract: "How did this proposal reach us.",
			Format:   "talk",
			Duration: 30,
			Speakers: []Speaker{
				{Name: "Speaker User", Email: "speaker@test.com", Company: "Acme", JobTitle: "Dev", LinkedIn: "https://linkedin.com/in/speaker", Primary: true},
			},
		})
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		if c.sent != "" {
			body["source"] = c.sent
		}
		out, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, testServer.URL+"/api/v0/events/"+uintToStr(event.ID)+"/proposals", bytes.NewReader(out))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+speakerToken)
		if c.header != "" {
			req.Header.Set("X-CFP-Client", c.header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: status %d: %s", c.name, resp.StatusCode, readBody(resp))
		}
		var created struct {
			ID uint `json:"ID"`
		}
		if err := parseJSON(resp, &created); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var stored models.Proposal
		if err := testConfig.DB.First(&stored, created.ID).Error; err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if stored.Source != c.want {
			t.Errorf("%s: source = %q, want %q", c.name, stored.Source, c.want)
		}
	}
}

// The startup step adds proposals.source without touching existing rows.
func TestEnsureProposalSourceColumn_AddsColumnKeepsRows(t *testing.T) {
	db := testConfig.DB
	var before int64
	db.Model(&models.Proposal{}).Count(&before)
	if err := db.Migrator().DropColumn(&models.Proposal{}, "Source"); err != nil {
		t.Fatalf("drop column: %v", err)
	}
	server.EnsureProposalSourceColumn(db, testConfig.Logger)
	server.EnsureProposalSourceColumn(db, testConfig.Logger) // idempotent
	if !db.Migrator().HasColumn(&models.Proposal{}, "Source") {
		t.Fatal("column not added")
	}
	var after int64
	db.Model(&models.Proposal{}).Count(&after)
	if after != before {
		t.Errorf("rows changed: %d -> %d", before, after)
	}
}
