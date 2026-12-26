package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/email"
	"github.com/sreday/cfp.ninja/pkg/models"
	"gorm.io/gorm"
)

// maxLineupAccept is the most proposals one call may accept.
const maxLineupAccept = 100

// One call stops starting emails after lineupAcceptFor: the answer must be out
// before the server's and Heroku's 30 seconds. What is left comes back as
// "failed", untouched, and the caller sends it again.
const lineupAcceptFor = 15 * time.Second

// lineupMailGap: the mail service takes two emails a second.
const lineupMailGap = 600 * time.Millisecond

// AcceptLineupHandler accepts the talks a person ticked in Snort (the
// lineup tool of the Conf42 organisers). It has its own key and can do one
// thing: move proposals of ONE Conf42 event from submitted or tentative to
// accepted, exactly the ids sent. It never rejects, deletes or reads. Safe
// to repeat: a proposal that is accepted already gets no second email.
//
// The email goes first, inside the request, and only then is the proposal
// accepted: a restart or a refusal by the mail service leaves the proposal as
// it was, so the next call tries it again, and the email's idempotency key
// keeps that from being a second email.
func AcceptLineupHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(cfg.LineupAcceptKey) < 32 || subtle.ConstantTimeCompare([]byte(key), []byte(cfg.LineupAcceptKey)) != 1 {
			encodeError(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Event string `json:"event"` // the event's slug on conf42.com, e.g. devops2027
			IDs   []uint `json:"ids"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Event == "" || len(req.IDs) == 0 || len(req.IDs) > maxLineupAccept {
			encodeError(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		var event models.Event
		if err := cfg.DB.Where("website = ? AND is_online = ?", "https://www.conf42.com/"+req.Event, true).First(&event).Error; err != nil {
			encodeError(w, "Event not found", http.StatusNotFound)
			return
		}

		started, sent := time.Now(), 0
		accepted, already, refused, failed := []uint{}, []uint{}, []uint{}, []uint{}
		for _, id := range req.IDs {
			var p models.Proposal
			if err := cfg.DB.Where("id = ? AND event_id = ?", id, event.ID).First(&p).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					refused = append(refused, id)
				} else {
					failed = append(failed, id)
				}
				continue
			}
			if p.Status == models.ProposalStatusAccepted {
				already = append(already, id)
				continue
			}
			if p.Status != models.ProposalStatusSubmitted && p.Status != models.ProposalStatusTentative {
				refused = append(refused, id)
				continue
			}
			if time.Since(started) > lineupAcceptFor {
				failed = append(failed, id)
				continue
			}
			if cfg.EmailSender != nil {
				if sent > 0 {
					time.Sleep(lineupMailGap)
				}
				sent++
				p.Status, p.StatusChangedByID = models.ProposalStatusAccepted, nil
				ncfg := &email.NotifyConfig{Sender: cfg.EmailSender, From: cfg.EmailFrom, BaseURL: cfg.BaseURL, Logger: cfg.Logger,
					IdempotencyKey: fmt.Sprintf("lineup-accept-%d", id)}
				if err := email.SendProposalStatusNotification(ncfg, &p, &event, models.ProposalStatusAccepted); err != nil {
					cfg.Logger.Error("lineup: acceptance email not sent, proposal left as it was", "proposal_id", id, "error", err)
					failed = append(failed, id)
					continue
				}
			}
			// The status is part of the condition: of two calls at once, one wins.
			res := cfg.DB.Model(&models.Proposal{}).
				Where("id = ? AND event_id = ? AND status IN ?", id, event.ID, []models.ProposalStatus{models.ProposalStatusSubmitted, models.ProposalStatusTentative}).
				Updates(map[string]any{"status": models.ProposalStatusAccepted, "status_changed_by_id": nil}) // nobody on the platform clicked it
			if res.Error != nil || res.RowsAffected != 1 {
				failed = append(failed, id) // the next call finds it accepted, or tries again
				continue
			}
			accepted = append(accepted, id)
		}
		cfg.Logger.Info("lineup accepted", "event_id", event.ID, "accepted", len(accepted), "already", len(already), "refused", len(refused), "failed", len(failed))
		encodeResponse(w, r, map[string]any{"accepted": accepted, "already": already, "refused": refused, "failed": failed})
	}
}
