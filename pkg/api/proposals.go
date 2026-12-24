package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/email"
	"github.com/sreday/cfp.ninja/pkg/models"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// errMaxAcceptedReached is returned when the accepted proposal limit is hit.
var errMaxAcceptedReached = errors.New("maximum accepted proposals reached")

// Rating constants for proposal reviews
const (
	MinRating = 0 // Minimum rating value (not rated/lowest)
	MaxRating = 5 // Maximum rating value (highest quality)
)

// Field length limits for proposals
const (
	MaxProposalTitleLen          = 300
	MaxProposalAbstractLen       = 10000
	MaxProposalOrganizerNotesLen = 5000
	MaxSpeakerNameLen            = 200
	MaxSpeakerEmailLen           = 320
	MaxSpeakerBioLen             = 2000
	MaxSpeakerCompanyLen         = 200
	MaxSpeakerJobTitleLen        = 200
	MaxSpeakerLinkedInLen        = 500
)

// MaxCustomAnswerLen is the maximum length for a custom question answer value.
const MaxCustomAnswerLen = 5000

// validateCustomAnswers checks that custom answer values match expected types
// from the event's question definitions. Returns an error message or empty string.
func validateCustomAnswers(answers map[string]interface{}, questions []models.CustomQuestion) string {
	questionMap := make(map[string]models.CustomQuestion)
	for _, q := range questions {
		questionMap[q.ID] = q
	}

	for id, val := range answers {
		q, known := questionMap[id]
		if !known {
			return "Unknown question: '" + id + "'"
		}

		switch q.Type {
		case "checkbox":
			b, ok := val.(bool)
			if !ok {
				return "Answer for '" + id + "' must be a boolean"
			}
			if q.Required && !b {
				return "Answer for '" + id + "' must be checked"
			}
		default: // text, select, multiselect, and any future string types
			str, ok := val.(string)
			if !ok {
				return "Answer for '" + id + "' must be a string"
			}
			if q.Required && strings.TrimSpace(str) == "" {
				return "Answer for '" + id + "' is required"
			}
			if len(str) > MaxCustomAnswerLen {
				return "Answer for '" + id + "' must be at most 5000 characters"
			}
		}
	}
	return ""
}

// linkedInURLRegex matches valid LinkedIn profile URLs (HTTPS only).
// Valid examples:
//   - "https://linkedin.com/in/johndoe"
//   - "https://www.linkedin.com/in/jane-doe-123"
//   - "https://linkedin.com/in/user_name/"
//
// Invalid examples:
//   - "http://linkedin.com/in/user" (HTTP not allowed)
//   - "linkedin.com/in/user" (missing protocol)
//   - "https://linkedin.com/company/acme" (not a profile URL)
//   - "https://linkedin.com/in/" (missing username)
var linkedInURLRegex = regexp.MustCompile(`^https://(www\.)?linkedin\.com/in/[a-zA-Z0-9_-]+/?$`)

// CreateProposalHandler creates a new proposal for an event
// proposalSource says how a new proposal reached us: "cli" for the cfp
// command-line tool (it names itself in X-CFP-Client), "agent" when the web
// form was opened from a link prepared by a person's AI assistant (the page
// passes on ?ref=agent), otherwise "" (the web form). Anything else a client
// sends is dropped. It is a count for the organisers, not a security control.
func proposalSource(r *http.Request, sent string) string {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-CFP-Client")), "cli") {
		return "cli"
	}
	if sent == "agent" {
		return "agent"
	}
	return ""
}

func CreateProposalHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		eventID, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid event ID", http.StatusBadRequest)
			return
		}

		// Get event and check CFP is open
		var event models.Event
		if err := cfg.DB.First(&event, eventID).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		// A page the site's team has taken down takes no new proposals
		if event.TakenDownAt != nil {
			pageUnavailable(w)
			return
		}

		if !event.IsCFPOpen() {
			encodeError(w, "CFP is not accepting submissions", http.StatusBadRequest)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProposalBody) // photos included
		defer r.Body.Close()

		var proposal models.Proposal
		if err := json.NewDecoder(r.Body).Decode(&proposal); err != nil {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		// Validate required fields
		if proposal.Title == "" {
			encodeError(w, "Title is required", http.StatusBadRequest)
			return
		}

		if proposal.Abstract == "" {
			encodeError(w, "Abstract is required", http.StatusBadRequest)
			return
		}

		// Validate field lengths
		if len(proposal.Title) > MaxProposalTitleLen {
			encodeError(w, "Title must be at most 300 characters", http.StatusBadRequest)
			return
		}
		if len(proposal.Abstract) > MaxProposalAbstractLen {
			encodeError(w, "Abstract must be at most 10000 characters", http.StatusBadRequest)
			return
		}

		// Validate speakers
		speakers, err := proposal.GetSpeakers()
		if err != nil {
			encodeError(w, "Invalid speakers data", http.StatusBadRequest)
			return
		}
		if len(speakers) == 0 {
			encodeError(w, "At least one speaker is required", http.StatusBadRequest)
			return
		}
		if len(speakers) > 3 {
			encodeError(w, "Maximum 3 speakers allowed", http.StatusBadRequest)
			return
		}
		for i, speaker := range speakers {
			speakerNum := strconv.Itoa(i + 1)
			if speaker.Name == "" {
				encodeError(w, "Speaker "+speakerNum+": name is required", http.StatusBadRequest)
				return
			}
			if speaker.Email == "" {
				encodeError(w, "Speaker "+speakerNum+": email is required", http.StatusBadRequest)
				return
			}
			if speaker.Company == "" {
				encodeError(w, "Speaker "+speakerNum+": company is required", http.StatusBadRequest)
				return
			}
			if speaker.JobTitle == "" {
				encodeError(w, "Speaker "+speakerNum+": job_title is required", http.StatusBadRequest)
				return
			}
			if speaker.LinkedIn == "" {
				encodeError(w, "Speaker "+speakerNum+": linkedin is required", http.StatusBadRequest)
				return
			}
			if !linkedInURLRegex.MatchString(speaker.LinkedIn) {
				encodeError(w, "Speaker "+speakerNum+": invalid LinkedIn URL. Must be a full URL like https://linkedin.com/in/username", http.StatusBadRequest)
				return
			}
			if len(speaker.Name) > MaxSpeakerNameLen {
				encodeError(w, "Speaker "+speakerNum+": name must be at most 200 characters", http.StatusBadRequest)
				return
			}
			if len(speaker.Email) > MaxSpeakerEmailLen {
				encodeError(w, "Speaker "+speakerNum+": email must be at most 320 characters", http.StatusBadRequest)
				return
			}
			if _, err := mail.ParseAddress(speaker.Email); err != nil {
				encodeError(w, "Speaker "+speakerNum+": invalid email address", http.StatusBadRequest)
				return
			}
			if len(speaker.Bio) > MaxSpeakerBioLen {
				encodeError(w, "Speaker "+speakerNum+": bio must be at most 2000 characters", http.StatusBadRequest)
				return
			}
			if len(speaker.Company) > MaxSpeakerCompanyLen {
				encodeError(w, "Speaker "+speakerNum+": company must be at most 200 characters", http.StatusBadRequest)
				return
			}
			if len(speaker.JobTitle) > MaxSpeakerJobTitleLen {
				encodeError(w, "Speaker "+speakerNum+": job_title must be at most 200 characters", http.StatusBadRequest)
				return
			}
			if !models.IsValidTimezone(speaker.Timezone) {
				encodeError(w, "Speaker "+speakerNum+": invalid timezone. Use an IANA name like 'Europe/London'.", http.StatusBadRequest)
				return
			}
			// Every speaker needs a photo (since 2026-11-30, every event).
			if speaker.Photo == "" {
				encodeError(w, "Speaker "+speakerNum+": every speaker needs a photo", http.StatusBadRequest)
				return
			}
			if err := validatePhoto(speaker.Photo); err != nil {
				encodeError(w, "Speaker "+speakerNum+": the photo "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		for i := range speakers {
			speakers[i].HasPhoto = false
		}
		if err := proposal.SetSpeakers(speakers); err != nil {
			encodeError(w, "Invalid speakers data", http.StatusBadRequest)
			return
		}

		// Require at least one speaker email matches the authenticated user
		// to prevent abuse of email notifications via fake speaker addresses
		speakerEmailMatch := false
		for _, speaker := range speakers {
			if strings.EqualFold(speaker.Email, user.Email) {
				speakerEmailMatch = true
				break
			}
		}
		if !speakerEmailMatch {
			encodeError(w, "At least one speaker email must match your account email", http.StatusBadRequest)
			return
		}

		// Validate custom questions if event has them
		if len(event.CFPQuestions) > 0 {
			var questions []models.CustomQuestion
			if err := json.Unmarshal(event.CFPQuestions, &questions); err != nil {
				cfg.Logger.Error("event has invalid cfp_questions JSON", "event_id", eventID, "error", err)
				encodeError(w, "Event has invalid CFP questions configuration", http.StatusInternalServerError)
				return
			}

			answers, err := proposal.GetCustomAnswers()
			if err != nil {
				encodeError(w, "Invalid custom answers data", http.StatusBadRequest)
				return
			}

			for _, q := range questions {
				if q.Required {
					if _, ok := answers[q.ID]; !ok {
						encodeError(w, "Required question '"+q.ID+"' not answered", http.StatusBadRequest)
						return
					}
				}
			}

			if errMsg := validateCustomAnswers(answers, questions); errMsg != "" {
				encodeError(w, errMsg, http.StatusBadRequest)
				return
			}
		}

		// Set fields
		proposal.EventID = uint(eventID)
		proposal.CreatedByID = &user.ID
		proposal.Status = models.ProposalStatusSubmitted

		// Zero out server-controlled fields to prevent mass assignment
		proposal.IsPaid = false
		proposal.StripePaymentID = ""
		proposal.Rating = nil
		proposal.AttendanceConfirmed = false
		proposal.AttendanceConfirmedAt = nil
		proposal.OrganizerNotes = ""
		proposal.StatusChangedByID = nil
		proposal.Source = proposalSource(r, proposal.Source)

		// Use a transaction with row-level locking to enforce the per-user
		// per-event proposal limit atomically with creation.
		tx := cfg.DB.Begin()
		if tx.Error != nil {
			cfg.Logger.Error("failed to begin transaction", "error", tx.Error)
			encodeError(w, "Failed to create proposal", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback()

		// Lock the event row to serialize concurrent proposal creations
		var lockedEvent models.Event
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&lockedEvent, eventID).Error; err != nil {
			cfg.Logger.Error("failed to lock event for proposal creation", "error", err)
			encodeError(w, "Failed to create proposal", http.StatusInternalServerError)
			return
		}

		var proposalCount int64
		if err := tx.Model(&models.Proposal{}).
			Where("event_id = ? AND created_by_id = ?", eventID, user.ID).
			Count(&proposalCount).Error; err != nil {
			cfg.Logger.Error("failed to count proposals", "error", err)
			encodeError(w, "Failed to create proposal", http.StatusInternalServerError)
			return
		}
		if proposalCount >= int64(cfg.MaxProposalsPerEvent) {
			encodeError(w, fmt.Sprintf("You have reached the maximum of %d submissions for this event", cfg.MaxProposalsPerEvent), http.StatusBadRequest)
			return
		}

		if err := tx.Create(&proposal).Error; err != nil {
			cfg.Logger.Error("failed to create proposal", "error", err)
			encodeError(w, "Failed to create proposal", http.StatusInternalServerError)
			return
		}

		if err := tx.Commit().Error; err != nil {
			cfg.Logger.Error("failed to commit proposal creation", "error", err)
			encodeError(w, "Failed to create proposal", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		encodeResponse(w, r, proposal)
	}
}

// GetProposalHandler returns a proposal by ID
func GetProposalHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		idStr := r.PathValue("id")
		id, err := strconv.ParseUint(idStr, 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		// Check authorization: owner or event organizer
		var event models.Event
		if err := cfg.DB.Preload("Organizers").First(&event, proposal.EventID).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		isOwner := proposal.CreatedByID != nil && *proposal.CreatedByID == user.ID
		isOrganizer := event.IsOrganizer(user.ID)

		if !isOwner && !isOrganizer {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Hide organizer notes from non-organizers
		if !isOrganizer {
			proposal.OrganizerNotes = ""
		}

		encodeResponse(w, r, proposal)
	}
}

// UpdateProposalHandler updates an existing proposal
func UpdateProposalHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		idStr := r.PathValue("id")
		id, err := strconv.ParseUint(idStr, 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		var event models.Event
		if err := cfg.DB.Preload("Organizers").First(&event, proposal.EventID).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		isOwner := proposal.CreatedByID != nil && *proposal.CreatedByID == user.ID
		isOrganizer := event.IsOrganizer(user.ID)

		// Owner can update if CFP is still open
		// Organizer can update organizer_notes
		if isOwner && !event.IsCFPOpen() && !isOrganizer {
			encodeError(w, "CFP is closed", http.StatusBadRequest)
			return
		}

		// Owner can only edit proposals still in "submitted" status
		if isOwner && !isOrganizer && proposal.Status != models.ProposalStatusSubmitted {
			encodeError(w, "Proposal can only be edited while in pending review status", http.StatusBadRequest)
			return
		}

		if !isOwner && !isOrganizer {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProposalBody) // photos included
		defer r.Body.Close()

		var updates map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		// Only allow known safe fields to be updated (allowlist approach)
		allowedFields := map[string]bool{
			"title": true, "abstract": true, "format": true, "duration": true,
			"level": true, "tags": true, "speakers": true, "speaker_notes": true,
			"custom_answers": true,
		}
		if isOrganizer {
			// Note: status and rating are NOT in this allowlist.
			// Use the dedicated UpdateProposalStatusHandler and
			// UpdateProposalRatingHandler which enforce max_accepted
			// limits, rating range validation, and send notifications.
			allowedFields["organizer_notes"] = true
		}
		filtered := make(map[string]interface{})
		for k, v := range updates {
			if allowedFields[k] {
				filtered[k] = v
			}
		}
		updates = filtered

		// Validate speakers if being updated
		if speakersData, ok := updates["speakers"]; ok {
			speakersJSON, err := json.Marshal(speakersData)
			if err != nil {
				encodeError(w, "Invalid speakers data", http.StatusBadRequest)
				return
			}
			var speakers []models.Speaker
			if err := json.Unmarshal(speakersJSON, &speakers); err != nil {
				encodeError(w, "Invalid speakers format", http.StatusBadRequest)
				return
			}
			// Photos: an edit that leaves a photo out keeps the stored one.
			// Proposals made before the photo rule (no photos at all) are
			// never asked for one: not retroactive.
			old, _ := proposal.GetSpeakers()
			keepPhotos(speakers, old)
			photoRule := anyPhoto(old)
			for i, speaker := range speakers {
				speakerNum := strconv.Itoa(i + 1)
				if speaker.Photo == "" {
					if photoRule {
						encodeError(w, "Speaker "+speakerNum+": every speaker needs a photo", http.StatusBadRequest)
						return
					}
					continue
				}
				if err := validatePhoto(speaker.Photo); err != nil {
					encodeError(w, "Speaker "+speakerNum+": the photo "+err.Error(), http.StatusBadRequest)
					return
				}
			}
			updates["speakers"] = speakers
			if len(speakers) == 0 {
				encodeError(w, "At least one speaker is required", http.StatusBadRequest)
				return
			}
			if len(speakers) > 3 {
				encodeError(w, "Maximum 3 speakers allowed", http.StatusBadRequest)
				return
			}
			for i, speaker := range speakers {
				speakerNum := strconv.Itoa(i + 1)
				if speaker.Name == "" {
					encodeError(w, "Speaker "+speakerNum+": name is required", http.StatusBadRequest)
					return
				}
				if speaker.Email == "" {
					encodeError(w, "Speaker "+speakerNum+": email is required", http.StatusBadRequest)
					return
				}
				if speaker.Company == "" {
					encodeError(w, "Speaker "+speakerNum+": company is required", http.StatusBadRequest)
					return
				}
				if speaker.JobTitle == "" {
					encodeError(w, "Speaker "+speakerNum+": job_title is required", http.StatusBadRequest)
					return
				}
				if speaker.LinkedIn == "" {
					encodeError(w, "Speaker "+speakerNum+": linkedin is required", http.StatusBadRequest)
					return
				}
				if !linkedInURLRegex.MatchString(speaker.LinkedIn) {
					encodeError(w, "Speaker "+speakerNum+": invalid LinkedIn URL. Must be a full URL like https://linkedin.com/in/username", http.StatusBadRequest)
					return
				}
				if len(speaker.Name) > MaxSpeakerNameLen {
					encodeError(w, "Speaker "+speakerNum+": name must be at most 200 characters", http.StatusBadRequest)
					return
				}
				if len(speaker.Email) > MaxSpeakerEmailLen {
					encodeError(w, "Speaker "+speakerNum+": email must be at most 320 characters", http.StatusBadRequest)
					return
				}
				if _, err := mail.ParseAddress(speaker.Email); err != nil {
					encodeError(w, "Speaker "+speakerNum+": invalid email address", http.StatusBadRequest)
					return
				}
				if len(speaker.Bio) > MaxSpeakerBioLen {
					encodeError(w, "Speaker "+speakerNum+": bio must be at most 2000 characters", http.StatusBadRequest)
					return
				}
				if len(speaker.Company) > MaxSpeakerCompanyLen {
					encodeError(w, "Speaker "+speakerNum+": company must be at most 200 characters", http.StatusBadRequest)
					return
				}
				if len(speaker.JobTitle) > MaxSpeakerJobTitleLen {
					encodeError(w, "Speaker "+speakerNum+": job_title must be at most 200 characters", http.StatusBadRequest)
					return
				}
			}
			// Non-organizer owners must keep at least one speaker email matching their account
			if !isOrganizer {
				speakerEmailMatch := false
				for _, speaker := range speakers {
					if strings.EqualFold(speaker.Email, user.Email) {
						speakerEmailMatch = true
						break
					}
				}
				if !speakerEmailMatch {
					encodeError(w, "At least one speaker email must match your account email", http.StatusBadRequest)
					return
				}
			}
		}

		// Validate field lengths on update
		if title, ok := updates["title"].(string); ok && len(title) > MaxProposalTitleLen {
			encodeError(w, "Title must be at most 300 characters", http.StatusBadRequest)
			return
		}
		if abstract, ok := updates["abstract"].(string); ok && len(abstract) > MaxProposalAbstractLen {
			encodeError(w, "Abstract must be at most 10000 characters", http.StatusBadRequest)
			return
		}
		if notes, ok := updates["organizer_notes"].(string); ok && len(notes) > MaxProposalOrganizerNotesLen {
			encodeError(w, "Organizer notes must be at most 5000 characters", http.StatusBadRequest)
			return
		}

		// Validate custom answer types if being updated
		if answersData, ok := updates["custom_answers"]; ok && answersData != nil {
			if answersMap, ok := answersData.(map[string]interface{}); ok {
				if event.CFPQuestions != nil && len(event.CFPQuestions) > 0 {
					var questions []models.CustomQuestion
					if err := json.Unmarshal(event.CFPQuestions, &questions); err != nil {
						cfg.Logger.Error("event has invalid cfp_questions JSON", "event_id", proposal.EventID, "error", err)
						encodeError(w, "Event has invalid CFP questions configuration", http.StatusInternalServerError)
						return
					}
					if errMsg := validateCustomAnswers(answersMap, questions); errMsg != "" {
						encodeError(w, errMsg, http.StatusBadRequest)
						return
					}
				}
			}
		}

		// Re-marshal JSONB fields so GORM/pgx stores them correctly.
		// Without this, the map values are raw Go types ([]interface{}, map[string]interface{})
		// which pgx cannot properly encode for jsonb columns.
		for _, jsonbField := range []string{"speakers", "custom_answers"} {
			if val, ok := updates[jsonbField]; ok && val != nil {
				jsonBytes, err := json.Marshal(val)
				if err != nil {
					encodeError(w, "Invalid "+jsonbField+" data", http.StatusBadRequest)
					return
				}
				updates[jsonbField] = datatypes.JSON(jsonBytes)
			}
		}

		if err := cfg.DB.Model(&proposal).Updates(updates).Error; err != nil {
			cfg.Logger.Error("failed to update proposal", "error", err)
			encodeError(w, "Failed to update proposal", http.StatusInternalServerError)
			return
		}

		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			cfg.Logger.Error("failed to reload proposal after update", "error", err)
			encodeError(w, "Failed to reload proposal", http.StatusInternalServerError)
			return
		}
		// Hide organizer notes from non-organizers
		if !isOrganizer {
			proposal.OrganizerNotes = ""
		}
		encodeResponse(w, r, proposal)
	}
}

// DeleteProposalHandler deletes a proposal
func DeleteProposalHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		idStr := r.PathValue("id")
		id, err := strconv.ParseUint(idStr, 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		// Only the owner can delete their proposal
		if proposal.CreatedByID == nil || *proposal.CreatedByID != user.ID {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Prevent deletion of accepted or tentative proposals
		if proposal.Status == models.ProposalStatusAccepted || proposal.Status == models.ProposalStatusTentative {
			encodeError(w, "Accepted or tentative proposals cannot be deleted. Use emergency cancel instead.", http.StatusConflict)
			return
		}

		if err := cfg.DB.Delete(&proposal).Error; err != nil {
			cfg.Logger.Error("failed to delete proposal", "error", err)
			encodeError(w, "Failed to delete proposal", http.StatusInternalServerError)
			return
		}

		encodeResponse(w, r, map[string]string{"message": "Proposal deleted"})
	}
}

// UpdateProposalStatusHandler updates the status of a proposal
func UpdateProposalStatusHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		var event models.Event
		if err := cfg.DB.Preload("Organizers").First(&event, proposal.EventID).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		if !event.IsOrganizer(user.ID) {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB limit
		defer r.Body.Close()

		var req struct {
			Status models.ProposalStatus `json:"status"`
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		// Validate status
		validStatuses := map[models.ProposalStatus]bool{
			models.ProposalStatusSubmitted: true,
			models.ProposalStatusAccepted:  true,
			models.ProposalStatusRejected:  true,
			models.ProposalStatusTentative: true,
		}

		if !validStatuses[req.Status] {
			encodeError(w, "Invalid status", http.StatusBadRequest)
			return
		}

		// Use a transaction with row-level locking to prevent race conditions
		// when checking max_accepted limits. Lock the event row to serialize
		// concurrent acceptance decisions (FOR UPDATE cannot be used with COUNT).
		oldStatus := proposal.Status
		err = cfg.DB.Transaction(func(tx *gorm.DB) error {
			if req.Status == models.ProposalStatusAccepted && event.MaxAccepted != nil {
				// Lock the event row to serialize concurrent acceptances
				var lockedEvent models.Event
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&lockedEvent, event.ID).Error; err != nil {
					return fmt.Errorf("lock event: %w", err)
				}

				var acceptedCount int64
				if err := tx.Model(&models.Proposal{}).
					Where("event_id = ? AND status = ?", event.ID, models.ProposalStatusAccepted).
					Count(&acceptedCount).Error; err != nil {
					return fmt.Errorf("count accepted: %w", err)
				}

				if acceptedCount >= int64(*event.MaxAccepted) {
					return errMaxAcceptedReached
				}
			}

			return tx.Model(&proposal).Updates(map[string]interface{}{
				"status":               req.Status,
				"status_changed_by_id": user.ID,
			}).Error
		})
		if err != nil {
			if errors.Is(err, errMaxAcceptedReached) {
				encodeError(w, err.Error(), http.StatusBadRequest)
			} else {
				encodeError(w, "Failed to update status", http.StatusInternalServerError)
			}
			return
		}
		proposal.Status = req.Status
		proposal.StatusChangedByID = &user.ID

		cfg.Logger.Info("proposal status changed",
			"proposal_id", proposal.ID,
			"event_id", proposal.EventID,
			"old_status", string(oldStatus),
			"new_status", string(req.Status),
			"actor_id", user.ID,
		)

		// Send email notification to speakers (fire-and-forget)
		if oldStatus != req.Status && cfg.EmailSender != nil {
			p := proposal // copy for goroutine
			e := event
			status := req.Status
			SafeGo(cfg, func() {
				ncfg := &email.NotifyConfig{
					Sender:  cfg.EmailSender,
					From:    cfg.EmailFrom,
					BaseURL: cfg.BaseURL,
					Logger:  cfg.Logger,
				}
				email.SendProposalStatusNotification(ncfg, &p, &e, status)
			})
		}

		encodeResponse(w, r, proposal)
	}
}

// UpdateProposalRatingHandler updates the rating of a proposal
func UpdateProposalRatingHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		var event models.Event
		if err := cfg.DB.Preload("Organizers").First(&event, proposal.EventID).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		if !event.IsOrganizer(user.ID) {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB limit
		defer r.Body.Close()

		var req struct {
			Rating int `json:"rating"`
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		// Validate rating range
		if req.Rating < MinRating || req.Rating > MaxRating {
			encodeError(w, "Rating must be between 0 and 5", http.StatusBadRequest)
			return
		}

		proposal.Rating = &req.Rating
		if err := cfg.DB.Model(&proposal).Update("rating", req.Rating).Error; err != nil {
			encodeError(w, "Failed to update rating", http.StatusInternalServerError)
			return
		}

		encodeResponse(w, r, proposal)
	}
}

// ConfirmAttendanceHandler allows the proposal owner to confirm attendance after acceptance
func ConfirmAttendanceHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB limit
		defer r.Body.Close()

		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		// Only the proposal owner can confirm
		if proposal.CreatedByID == nil || *proposal.CreatedByID != user.ID {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Only accepted proposals can be confirmed
		if proposal.Status != models.ProposalStatusAccepted {
			encodeError(w, "Only accepted proposals can be confirmed", http.StatusBadRequest)
			return
		}

		// Already confirmed — return current state (idempotent)
		if proposal.AttendanceConfirmed {
			proposal.OrganizerNotes = "" // the answer goes to the speaker
			encodeResponse(w, r, proposal)
			return
		}

		now := time.Now()
		if err := cfg.DB.Model(&proposal).Updates(map[string]interface{}{
			"attendance_confirmed":    true,
			"attendance_confirmed_at": now,
		}).Error; err != nil {
			encodeError(w, "Failed to confirm attendance", http.StatusInternalServerError)
			return
		}

		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			cfg.Logger.Error("failed to reload proposal after confirmation", "error", err)
			encodeError(w, "Failed to confirm attendance", http.StatusInternalServerError)
			return
		}

		// Notify event organisers (fire-and-forget)
		if cfg.EmailSender != nil {
			p := proposal // copy for goroutine
			SafeGo(cfg, func() {
				var ev models.Event
				if err := cfg.DB.Preload("Organizers").First(&ev, p.EventID).Error; err != nil {
					cfg.Logger.Error("failed to load event for attendance notification", "proposal_id", p.ID, "event_id", p.EventID, "error", err)
					return
				}
				ncfg := &email.NotifyConfig{
					Sender:  cfg.EmailSender,
					From:    cfg.EmailFrom,
					BaseURL: cfg.BaseURL,
					Logger:  cfg.Logger,
				}
				email.SendAttendanceConfirmedNotification(ncfg, &p, &ev)
			})
		}

		proposal.OrganizerNotes = "" // the answer goes to the speaker
		encodeResponse(w, r, proposal)
	}
}

// EmergencyCancelHandler allows the proposal owner to emergency-cancel a confirmed proposal
func EmergencyCancelHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB limit
		defer r.Body.Close()

		user := GetUserFromContext(r.Context())
		if user == nil {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
		if err != nil {
			encodeError(w, "Invalid proposal ID", http.StatusBadRequest)
			return
		}

		var proposal models.Proposal
		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			encodeError(w, "Proposal not found", http.StatusNotFound)
			return
		}

		// Only the proposal owner can emergency-cancel
		if proposal.CreatedByID == nil || *proposal.CreatedByID != user.ID {
			encodeError(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Only accepted proposals can be emergency-cancelled
		if proposal.Status != models.ProposalStatusAccepted {
			encodeError(w, "Only accepted proposals can be emergency-cancelled", http.StatusBadRequest)
			return
		}

		// Attendance must be confirmed
		if !proposal.AttendanceConfirmed {
			encodeError(w, "Only confirmed proposals can be emergency-cancelled", http.StatusBadRequest)
			return
		}

		if err := cfg.DB.Model(&proposal).Updates(map[string]interface{}{
			"status":               models.ProposalStatusRejected,
			"attendance_confirmed": false,
		}).Error; err != nil {
			encodeError(w, "Failed to cancel proposal", http.StatusInternalServerError)
			return
		}

		if err := cfg.DB.First(&proposal, id).Error; err != nil {
			cfg.Logger.Error("failed to reload proposal after emergency cancel", "error", err)
			encodeError(w, "Failed to cancel proposal", http.StatusInternalServerError)
			return
		}

		cfg.Logger.Info("proposal emergency cancelled",
			"proposal_id", proposal.ID,
			"event_id", proposal.EventID,
			"actor_id", user.ID,
		)

		// Notify event organisers (fire-and-forget)
		if cfg.EmailSender != nil {
			p := proposal // copy for goroutine
			SafeGo(cfg, func() {
				var ev models.Event
				if err := cfg.DB.Preload("Organizers").First(&ev, p.EventID).Error; err != nil {
					cfg.Logger.Error("failed to load event for emergency cancel notification", "proposal_id", p.ID, "event_id", p.EventID, "error", err)
					return
				}
				ncfg := &email.NotifyConfig{
					Sender:  cfg.EmailSender,
					From:    cfg.EmailFrom,
					BaseURL: cfg.BaseURL,
					Logger:  cfg.Logger,
				}
				email.SendEmergencyCancelNotification(ncfg, &p, &ev)
			})
		}

		proposal.OrganizerNotes = "" // the answer goes to the speaker
		encodeResponse(w, r, proposal)
	}
}
