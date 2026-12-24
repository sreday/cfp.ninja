package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sreday/cfp.ninja/pkg/models"
)

// mockSender records all sent messages for assertions.
type mockSender struct {
	mu       sync.Mutex
	messages []*Message
}

func (m *mockSender) Send(_ context.Context, msg *Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, msg)
	return nil
}

func (m *mockSender) Messages() []*Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.messages
}

func newTestNotifyConfig(sender Sender) *NotifyConfig {
	return &NotifyConfig{
		Sender:  sender,
		From:    "CFP.ninja <test@cfp.ninja>",
		BaseURL: "https://cfp.ninja",
		Logger:  slog.New(slog.NewJSONHandler(os.Stdout, nil)),
	}
}

func makeSpeakersJSON(speakers []models.Speaker) []byte {
	data, _ := json.Marshal(speakers)
	return data
}

func TestSendProposalStatusNotification_Accepted(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Alice", Email: "alice@example.com", Primary: true},
			{Name: "Bob", Email: "bob@example.com"},
		}),
	}

	event := &models.Event{
		Name:         "SREday London",
		ContactEmail: "organisers@sreday.com",
	}

	err := SendProposalStatusNotification(ncfg, proposal, event, models.ProposalStatusAccepted)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	msg := msgs[0]
	if msg.To[0] != "alice@example.com" {
		t.Errorf("To = %v, want alice@example.com", msg.To)
	}
	if len(msg.Cc) != 1 || msg.Cc[0] != "bob@example.com" {
		t.Errorf("Cc = %v, want [bob@example.com]", msg.Cc)
	}
	if msg.ReplyTo != "organisers@sreday.com" {
		t.Errorf("ReplyTo = %q, want organisers@sreday.com", msg.ReplyTo)
	}
	if msg.Subject != "Your proposal has been accepted!" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	// Co-speakers are told where their details came from.
	for _, body := range []string{msg.HTML, msg.Text} {
		if !strings.Contains(body, "Co-speakers:") || !strings.Contains(body, "https://cfp.ninja/terms") {
			t.Errorf("no line for co-speakers:\n%s", body)
		}
	}
}

func TestSendProposalStatusNotification_Rejected(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Charlie", Email: "charlie@example.com"},
		}),
	}

	event := &models.Event{Name: "Conf"}

	err := SendProposalStatusNotification(ncfg, proposal, event, models.ProposalStatusRejected)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Subject != "Update on your proposal" {
		t.Errorf("Subject = %q", msgs[0].Subject)
	}
}

func TestSendProposalStatusNotification_Submitted_NoEmail(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "X", Email: "x@example.com"},
		}),
	}
	event := &models.Event{Name: "Conf"}

	err := SendProposalStatusNotification(ncfg, proposal, event, models.ProposalStatusSubmitted)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(mock.Messages()) != 0 {
		t.Error("no email should be sent for submitted status")
	}
}

func TestSendProposalStatusNotification_NoPrimary_FirstSpeaker(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "First", Email: "first@example.com"},
			{Name: "Second", Email: "second@example.com"},
		}),
	}
	event := &models.Event{Name: "Conf"}

	SendProposalStatusNotification(ncfg, proposal, event, models.ProposalStatusAccepted)

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].To[0] != "first@example.com" {
		t.Errorf("To = %v, want first speaker", msgs[0].To)
	}
	if len(msgs[0].Cc) != 1 || msgs[0].Cc[0] != "second@example.com" {
		t.Errorf("Cc = %v, want [second@example.com]", msgs[0].Cc)
	}
}

func TestSendAttendanceConfirmedNotification(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Speaker One", Email: "s@example.com", Primary: true},
		}),
	}

	event := &models.Event{
		Name: "SREday",
		Organizers: []models.User{
			{Email: "org1@example.com", Name: "Org One"},
			{Email: "org2@example.com", Name: "Org Two"},
		},
	}

	err := SendAttendanceConfirmedNotification(ncfg, proposal, event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	msg := msgs[0]
	if msg.To[0] != "org1@example.com" {
		t.Errorf("To = %v, want org1@example.com", msg.To)
	}
	if len(msg.Cc) != 1 || msg.Cc[0] != "org2@example.com" {
		t.Errorf("Cc = %v, want [org2@example.com]", msg.Cc)
	}
}

func TestSendAttendanceConfirmedNotification_ContactEmail(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Speaker One", Email: "s@example.com", Primary: true},
		}),
	}

	event := &models.Event{
		Name:         "SREday",
		ContactEmail: "contact@sreday.com",
		Organizers: []models.User{
			{Email: "org1@example.com", Name: "Org One"},
		},
	}

	err := SendAttendanceConfirmedNotification(ncfg, proposal, event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	msg := msgs[0]
	if msg.To[0] != "contact@sreday.com" {
		t.Errorf("To = %v, want contact@sreday.com", msg.To)
	}
	if len(msg.Cc) != 1 || msg.Cc[0] != "org1@example.com" {
		t.Errorf("Cc = %v, want [org1@example.com] (organisers Cc'd alongside the contact email)", msg.Cc)
	}
}

func TestSendAttendanceConfirmedNotification_NoOrganizers(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{Title: "Talk"}
	event := &models.Event{Name: "Conf"}

	err := SendAttendanceConfirmedNotification(ncfg, proposal, event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(mock.Messages()) != 0 {
		t.Error("no emails should be sent when there are no organizers")
	}
}

func TestSendEmergencyCancelNotification_ContactEmail(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Speaker One", Email: "s@example.com", Primary: true},
		}),
	}

	event := &models.Event{
		Name:         "SREday",
		ContactEmail: "contact@sreday.com",
		Organizers: []models.User{
			{Email: "org1@example.com", Name: "Org One"},
		},
	}

	err := SendEmergencyCancelNotification(ncfg, proposal, event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	msg := msgs[0]
	if msg.To[0] != "contact@sreday.com" {
		t.Errorf("To = %v, want contact@sreday.com", msg.To)
	}
	if len(msg.Cc) != 1 || msg.Cc[0] != "org1@example.com" {
		t.Errorf("Cc = %v, want [org1@example.com] (organisers Cc'd alongside the contact email)", msg.Cc)
	}
}

func TestSendEmergencyCancelNotification_NoContactEmail(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Speaker One", Email: "s@example.com", Primary: true},
		}),
	}

	event := &models.Event{
		Name: "SREday",
		Organizers: []models.User{
			{Email: "org1@example.com", Name: "Org One"},
			{Email: "org2@example.com", Name: "Org Two"},
		},
	}

	err := SendEmergencyCancelNotification(ncfg, proposal, event)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	msg := msgs[0]
	if msg.To[0] != "org1@example.com" {
		t.Errorf("To = %v, want org1@example.com", msg.To)
	}
	if len(msg.Cc) != 1 || msg.Cc[0] != "org2@example.com" {
		t.Errorf("Cc = %v, want [org2@example.com]", msg.Cc)
	}
}

func TestSendWeeklyDigest(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	org := &models.User{Email: "org@example.com", Name: "Org"}
	activities := []EventActivity{
		{EventName: "SREday", NewProposals: 3, Accepted: 1},
	}

	err := SendWeeklyDigest(ncfg, org, activities)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Subject != "Your weekly CFP digest" {
		t.Errorf("Subject = %q", msgs[0].Subject)
	}
	if msgs[0].Headers["List-Unsubscribe"] == "" {
		t.Error("missing List-Unsubscribe header")
	}
}

func TestOrganiserRecipients(t *testing.T) {
	tests := []struct {
		name     string
		event    *models.Event
		wantTo   []string
		wantCc   []string
		wantName string
	}{
		{
			name: "contact email plus every co-organiser",
			event: &models.Event{
				ContactEmail: "contact@sreday.com",
				Organizers: []models.User{
					{Email: "org1@example.com", Name: "Org One"},
					{Email: "org2@example.com", Name: "Org Two"},
				},
			},
			wantTo:   []string{"contact@sreday.com"},
			wantCc:   []string{"org1@example.com", "org2@example.com"},
			wantName: "Organizer",
		},
		{
			name: "organiser who is also the contact email is not repeated",
			event: &models.Event{
				ContactEmail: "Mark@SREday.com",
				Organizers: []models.User{
					{Email: "mark@sreday.com", Name: "Mark"},
					{Email: "miko@sreday.com", Name: "Miko"},
					{Email: "miko@sreday.com", Name: "Miko"},
				},
			},
			wantTo:   []string{"Mark@SREday.com"},
			wantCc:   []string{"miko@sreday.com"},
			wantName: "Organizer",
		},
		{
			name: "no contact email, first organiser with an email in To",
			event: &models.Event{
				Organizers: []models.User{
					{Email: "", Name: "No Email"},
					{Email: "org1@example.com", Name: "Org One"},
					{Email: "org2@example.com", Name: "Org Two"},
				},
			},
			wantTo:   []string{"org1@example.com"},
			wantCc:   []string{"org2@example.com"},
			wantName: "Org One",
		},
		{
			name:     "nobody to notify",
			event:    &models.Event{},
			wantTo:   nil,
			wantCc:   nil,
			wantName: "Organizer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			to, cc, name := organiserRecipients(tt.event)
			if !equalStrings(to, tt.wantTo) {
				t.Errorf("To = %v, want %v", to, tt.wantTo)
			}
			if !equalStrings(cc, tt.wantCc) {
				t.Errorf("Cc = %v, want %v", cc, tt.wantCc)
			}
			if name != tt.wantName {
				t.Errorf("recipientName = %q, want %q", name, tt.wantName)
			}
		})
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Organisers must not be copied when one of them accepts or rejects a proposal:
// they are told when the speaker confirms (see the attendance-confirmed tests).
func TestSendProposalStatusNotification_NeverCopiesOrganisers(t *testing.T) {
	for _, status := range []models.ProposalStatus{models.ProposalStatusAccepted, models.ProposalStatusRejected} {
		mock := &mockSender{}
		ncfg := newTestNotifyConfig(mock)

		proposal := &models.Proposal{
			Title: "My Talk",
			Speakers: makeSpeakersJSON([]models.Speaker{
				{Name: "Alice", Email: "alice@example.com", Primary: true},
				{Name: "Bob", Email: "bob@example.com"},
			}),
		}
		event := &models.Event{
			Name:         "SREday London",
			ContactEmail: "organisers@sreday.com",
			Organizers: []models.User{
				{Email: "mark@sreday.com", Name: "Mark"},
				{Email: "anna@sreday.com", Name: "Anna"},
			},
		}

		if err := SendProposalStatusNotification(ncfg, proposal, event, status); err != nil {
			t.Fatalf("%s: unexpected error: %v", status, err)
		}
		msg := mock.Messages()[0]
		if len(msg.Bcc) != 0 {
			t.Errorf("%s: Bcc = %v, want none", status, msg.Bcc)
		}
		if !equalStrings(msg.To, []string{"alice@example.com"}) || !equalStrings(msg.Cc, []string{"bob@example.com"}) {
			t.Errorf("%s: To=%v Cc=%v, want the speakers only", status, msg.To, msg.Cc)
		}
	}
}

// A duo with photos: both speakers in the subject and the body, one
// "<Name>.jpg" attachment each (the fast-track form's naming).
func TestSendAttendanceConfirmedNotification_DuoPhotos(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	photo := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	proposal := &models.Proposal{
		Title: "My Talk",
		Speakers: makeSpeakersJSON([]models.Speaker{
			{Name: "Bea Two", Email: "b@example.com", Company: "Initech", Photo: photo},
			{Name: "Ada One", Email: "a@example.com", Primary: true, Photo: photo},
		}),
	}
	event := &models.Event{Name: "SREday", Organizers: []models.User{{Email: "org1@example.com", Name: "Org One"}}}

	if err := SendAttendanceConfirmedNotification(ncfg, proposal, event); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	msgs := mock.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	msg := msgs[0]
	if msg.Subject != "Confirmed - Ada One & Bea Two - SREday" {
		t.Errorf("Subject = %q", msg.Subject)
	}
	if !strings.Contains(msg.Text, "Co-speaker") || !strings.Contains(msg.Text, "Initech") {
		t.Errorf("text misses the co-speaker block:\n%s", msg.Text)
	}
	if len(msg.Attachments) != 2 || msg.Attachments[0].Filename != "Ada One.jpg" || msg.Attachments[1].Filename != "Bea Two.jpg" {
		t.Errorf("attachments = %+v", msg.Attachments)
	}
	if !bytes.Equal(msg.Attachments[0].Content, buf.Bytes()) {
		t.Error("attachment content differs from the photo")
	}
}

// Proposals from before the photo rule have no photos: no attachments.
func TestSendAttendanceConfirmedNotification_NoPhoto(t *testing.T) {
	mock := &mockSender{}
	ncfg := newTestNotifyConfig(mock)
	proposal := &models.Proposal{Title: "Old Talk", Speakers: makeSpeakersJSON([]models.Speaker{{Name: "Old One", Email: "o@example.com", Primary: true}})}
	event := &models.Event{Name: "SREday", Organizers: []models.User{{Email: "org1@example.com"}}}
	if err := SendAttendanceConfirmedNotification(ncfg, proposal, event); err != nil {
		t.Fatal(err)
	}
	if n := len(mock.Messages()[0].Attachments); n != 0 {
		t.Errorf("attachments = %d, want 0", n)
	}
}
