package models

import (
	"encoding/json"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type ProposalFormat string

const (
	FormatTalk      ProposalFormat = "talk"
	FormatWorkshop  ProposalFormat = "workshop"
	FormatLightning ProposalFormat = "lightning"
)

type ProposalStatus string

const (
	ProposalStatusSubmitted ProposalStatus = "submitted"
	ProposalStatusAccepted  ProposalStatus = "accepted"
	ProposalStatusRejected  ProposalStatus = "rejected"
	ProposalStatusTentative ProposalStatus = "tentative"
)

// Speaker is embedded in Proposal.Speakers JSONB field (not a GORM model).
//
// Example JSON structure in database:
//
//	[
//	  {
//	    "name": "Jane Doe",
//	    "email": "jane@example.com",
//	    "bio": "Senior engineer at...",
//	    "job_title": "Staff Engineer",
//	    "linkedin": "https://linkedin.com/in/janedoe",
//	    "company": "Acme Corp",
//	    "primary": true
//	  },
//	  {
//	    "name": "John Smith",
//	    "email": "john@example.com",
//	    "bio": "DevOps lead...",
//	    "job_title": "DevOps Lead",
//	    "linkedin": "https://linkedin.com/in/johnsmith",
//	    "company": "Acme Corp",
//	    "primary": false
//	  }
//	]
type Speaker struct {
	Name     string `json:"name"`                // Required: speaker's full name
	Email    string `json:"email"`               // Required: contact email
	Bio      string `json:"bio"`                 // Speaker biography
	JobTitle string `json:"job_title,omitempty"` // Required: current job title
	LinkedIn string `json:"linkedin,omitempty"`  // Required: full LinkedIn profile URL
	Company  string `json:"company,omitempty"`   // Required: current employer
	Primary  bool   `json:"primary"`             // Is this the primary/submitting speaker?
	Timezone string `json:"timezone,omitempty"`  // IANA timezone frozen at submission (primary speaker only)
	// Photo is the speaker's picture as a small JPEG data URL
	// ("data:image/jpeg;base64,..."), at most 1000x1000. Required on every
	// proposal submitted since 2026-11-30; older proposals have none. List
	// responses carry HasPhoto instead (see api.lightSpeakers).
	Photo    string `json:"photo,omitempty"`
	HasPhoto bool   `json:"has_photo,omitempty"`
}

type Proposal struct {
	gorm.Model
	EventID  uint           `gorm:"index;not null;constraint:OnDelete:CASCADE" json:"event_id"` // Links to Event (which has the CFP)
	Title    string         `gorm:"index" json:"title"`
	Abstract string         `json:"abstract"`
	Format   ProposalFormat `gorm:"index" json:"format"` // talk, workshop, lightning
	Duration int            `json:"duration"`            // minutes
	Level    string         `json:"level"`               // beginner, intermediate, advanced
	Tags     string         `json:"tags"`                // comma-separated
	Status   ProposalStatus `gorm:"index;default:'submitted'" json:"status"`

	// Rating by event organizers (0-5, null if not rated)
	Rating *int `gorm:"index" json:"rating,omitempty"` // 0-5 stars

	// Attendance confirmation (speaker confirms after acceptance)
	AttendanceConfirmed   bool       `gorm:"default:false" json:"attendance_confirmed"`
	AttendanceConfirmedAt *time.Time `json:"attendance_confirmed_at,omitempty"`

	// Multiple speakers stored as JSONB - see Speaker type for schema
	Speakers datatypes.JSON `gorm:"type:jsonb" json:"speakers"`

	// Notes
	SpeakerNotes   string `json:"speaker_notes,omitempty"`   // Private notes from speaker to organizers
	OrganizerNotes string `json:"organizer_notes,omitempty"` // Internal notes from organizers

	// Answers to custom questions (stored as JSONB).
	// Keys are question IDs from Event.CFPQuestions, values are the answers.
	// Example: {"travel_needs": "Yes", "dietary": "Vegetarian"}
	CustomAnswers datatypes.JSON `gorm:"type:jsonb" json:"custom_answers,omitempty"`

	// Payment (for submission fees)
	IsPaid          bool   `gorm:"default:false" json:"is_paid"`
	StripePaymentID string `json:"stripe_payment_id,omitempty"`

	CreatedByID *uint `gorm:"index;constraint:OnDelete:SET NULL" json:"created_by_id,omitempty"` // User who submitted

	// How the proposal reached us (2026-12-16): "" = the web form, "agent" = the
	// web form opened from a link a person's AI assistant prepared (?ref=agent),
	// "cli" = the cfp command-line tool. Set by the server when the proposal is
	// created; never changed afterwards.
	Source string `gorm:"size:16;not null;default:''" json:"source,omitempty"`

	// Organiser who last changed the status (accept/reject/...). Nullable: older
	// proposals and API-created ones have none.
	StatusChangedByID *uint `gorm:"index" json:"status_changed_by_id,omitempty"`
	// First name of that organiser, filled for organisers only when it was someone
	// else ("Accepted by Anna" in the proposals view). Not stored.
	StatusChangedBy string `gorm:"-" json:"status_changed_by,omitempty"`
}

// GetSpeakers unmarshals the speakers JSON
func (p *Proposal) GetSpeakers() ([]Speaker, error) {
	var speakers []Speaker
	if p.Speakers == nil {
		return speakers, nil
	}
	err := json.Unmarshal(p.Speakers, &speakers)
	return speakers, err
}

// SetSpeakers marshals speakers to JSON
func (p *Proposal) SetSpeakers(speakers []Speaker) error {
	data, err := json.Marshal(speakers)
	if err != nil {
		return err
	}
	p.Speakers = data
	return nil
}

// GetCustomAnswers unmarshals the custom answers JSON
func (p *Proposal) GetCustomAnswers() (map[string]interface{}, error) {
	var answers map[string]interface{}
	if p.CustomAnswers == nil {
		return make(map[string]interface{}), nil
	}
	err := json.Unmarshal(p.CustomAnswers, &answers)
	return answers, err
}

// SetCustomAnswers marshals custom answers to JSON
func (p *Proposal) SetCustomAnswers(answers map[string]interface{}) error {
	data, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	p.CustomAnswers = data
	return nil
}
