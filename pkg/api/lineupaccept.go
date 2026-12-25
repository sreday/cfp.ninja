package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/email"
	"github.com/sreday/cfp.ninja/pkg/models"
)

// maxLineupAccept is the most proposals one call may accept.
const maxLineupAccept = 100

// AcceptLineupHandler accepts the talks a person ticked in Snort (the
// lineup tool of the Conf42 organisers). It has its own key and can do one
// thing: move proposals of ONE Conf42 event from submitted or tentative to
// accepted, exactly the ids sent. It never rejects, deletes or reads. Safe
// to repeat: a proposal that is accepted already gets no second email.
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

		accepted, already, refused := []uint{}, []uint{}, []uint{}
		var mail []models.Proposal
		for _, id := range req.IDs {
			var p models.Proposal
			if err := cfg.DB.Where("id = ? AND event_id = ?", id, event.ID).First(&p).Error; err != nil {
				refused = append(refused, id)
				continue
			}
			if p.Status == models.ProposalStatusAccepted {
				already = append(already, id)
				continue
			}
			// The status is part of the condition: of two calls at once, one wins.
			res := cfg.DB.Model(&models.Proposal{}).
				Where("id = ? AND event_id = ? AND status IN ?", id, event.ID, []models.ProposalStatus{models.ProposalStatusSubmitted, models.ProposalStatusTentative}).
				Updates(map[string]any{"status": models.ProposalStatusAccepted, "status_changed_by_id": nil}) // nobody on the platform clicked it
			if res.Error != nil || res.RowsAffected != 1 {
				refused = append(refused, id)
				continue
			}
			p.Status, p.StatusChangedByID = models.ProposalStatusAccepted, nil
			accepted = append(accepted, id)
			mail = append(mail, p)
		}
		cfg.Logger.Info("lineup accepted", "event_id", event.ID, "accepted", len(accepted), "already", len(already), "refused", len(refused))

		if len(mail) > 0 && cfg.EmailSender != nil {
			SafeGo(cfg, func() {
				ncfg := &email.NotifyConfig{Sender: cfg.EmailSender, From: cfg.EmailFrom, BaseURL: cfg.BaseURL, Logger: cfg.Logger}
				for i := range mail {
					if i > 0 {
						time.Sleep(600 * time.Millisecond) // the mail service takes two a second
					}
					if err := email.SendProposalStatusNotification(ncfg, &mail[i], &event, models.ProposalStatusAccepted); err != nil {
						cfg.Logger.Error("lineup: acceptance email not sent", "proposal_id", mail[i].ID, "error", err)
					}
				}
			})
		}
		encodeResponse(w, r, map[string]any{"accepted": accepted, "already": already, "refused": refused})
	}
}
