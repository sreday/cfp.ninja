package integration

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sreday/cfp.ninja/pkg/email"
	"github.com/sreday/cfp.ninja/pkg/models"
)

// Snort's key accepts exactly the ids sent, of one Conf42 event, once.
// lineupMail is a mail service that notes each try, and can refuse.
type lineupMail struct {
	fail bool
	keys []string
}

func (m *lineupMail) Send(_ context.Context, msg *email.Message) error {
	m.keys = append(m.keys, msg.IdempotencyKey)
	if m.fail {
		return errors.New("rate limit")
	}
	return nil
}

func TestLineupAccept(t *testing.T) {
	db := testConfig.DB
	key := strings.Repeat("k", 40)
	old := testConfig.LineupAcceptKey
	testConfig.LineupAcceptKey = key
	defer func() { testConfig.LineupAcceptKey = old }()

	input := func(title string) ProposalInput {
		return ProposalInput{Title: title, Abstract: "Test abstract", Format: "talk", Duration: 30, Speakers: []Speaker{
			{Name: "Speaker User", Email: "speaker@test.com", Company: "Acme Inc", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/speaker", Primary: true}}}
	}
	ticked := createTestProposal(speakerToken, eventGopherCon.ID, input("Lineup ticked"))
	left := createTestProposal(speakerToken, eventGopherCon.ID, input("Lineup not ticked"))
	rejected := createTestProposal(speakerToken, eventGopherCon.ID, input("Lineup rejected"))
	updateProposalStatus(adminToken, rejected.ID, "rejected")

	var was models.Event
	db.First(&was, eventGopherCon.ID)
	db.Model(&models.Event{}).Where("id = ?", was.ID).Updates(map[string]any{"website": "https://www.conf42.com/testville2027", "is_online": true})
	defer db.Model(&models.Event{}).Where("id = ?", was.ID).Updates(map[string]any{"website": was.Website, "is_online": was.IsOnline})

	status := func(id uint) models.ProposalStatus {
		var p models.Proposal
		db.First(&p, id)
		return p.Status
	}
	body := func(event string, ids ...uint) map[string]any { return map[string]any{"event": event, "ids": ids} }

	for _, tok := range []string{"", "wrong", adminToken} {
		resp := doPost("/api/v0/lineup/accept", body("testville2027", ticked.ID), tok)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || status(ticked.ID) != models.ProposalStatusSubmitted {
			t.Fatalf("opened without the key: %d", resp.StatusCode)
		}
	}
	resp := doPost("/api/v0/lineup/accept", body("elsewhere2027", ticked.ID), key)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown event: %d", resp.StatusCode)
	}

	var a struct{ Accepted, Already, Refused, Failed []uint }

	// The mail service refuses: the proposal stays as it was, for the next try.
	mail := &lineupMail{fail: true}
	oldSender := testConfig.EmailSender
	testConfig.EmailSender = mail
	defer func() { testConfig.EmailSender = oldSender }()
	resp = doPost("/api/v0/lineup/accept", body("testville2027", ticked.ID), key)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &a)
	if len(a.Failed) != 1 || len(a.Accepted) != 0 || status(ticked.ID) != models.ProposalStatusSubmitted {
		t.Fatalf("an email that was not sent: %+v, %s", a, status(ticked.ID))
	}
	a.Failed, mail.fail = nil, false

	resp = doPost("/api/v0/lineup/accept", body("testville2027", ticked.ID, rejected.ID, 99999999), key)
	assertStatus(t, resp, http.StatusOK)
	parseJSON(resp, &a)
	if len(a.Accepted) != 1 || a.Accepted[0] != ticked.ID || len(a.Refused) != 2 {
		t.Fatalf("%+v", a)
	}
	if status(ticked.ID) != models.ProposalStatusAccepted || status(left.ID) != models.ProposalStatusSubmitted || status(rejected.ID) != models.ProposalStatusRejected {
		t.Fatal("wrong proposals changed")
	}
	a.Accepted, a.Already, a.Refused = nil, nil, nil
	resp = doPost("/api/v0/lineup/accept", body("testville2027", ticked.ID), key)
	parseJSON(resp, &a)
	if len(a.Accepted) != 0 || len(a.Already) != 1 {
		t.Fatalf("second time: %+v", a)
	}
	// Two tries of one email (the refused one, the good one), the same key.
	if len(mail.keys) != 2 || mail.keys[0] == "" || mail.keys[0] != mail.keys[1] {
		t.Fatalf("emails: %v", mail.keys)
	}
}
