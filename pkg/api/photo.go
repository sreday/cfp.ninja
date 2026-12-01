package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg" // decode the speaker photos
	"strings"

	"github.com/sreday/cfp.ninja/pkg/config"
	"github.com/sreday/cfp.ninja/pkg/models"
	"gorm.io/datatypes"
)

// Speaker photos are kept as metadata: a small JPEG data URL in the speaker's
// JSON (proposals) or in users.photo (the profile default). The browser crops
// to the bust and shrinks the picture (static/js/photo.js); the server only
// checks the cheap things. Whether it is a real photo of a person is judged
// later, by the people (and tools) that turn it into a headshot.
const (
	photoPrefix   = "data:image/jpeg;base64,"
	maxPhotoBytes = 200 << 10 // decoded JPEG size
	minPhotoSide  = 400
	maxPhotoSide  = 1000
	// A request with up to 3 speakers, each with a photo, plus the talk.
	maxProposalBody = 2 << 20
)

var errPhotoFormat = errors.New("must be a JPEG photo")

// validatePhoto checks a speaker photo data URL. It returns a short,
// speaker-facing reason when the photo can't be used.
func validatePhoto(dataURL string) error {
	if !strings.HasPrefix(dataURL, photoPrefix) {
		return errPhotoFormat
	}
	b64 := dataURL[len(photoPrefix):]
	if base64.StdEncoding.DecodedLen(len(b64)) > maxPhotoBytes+3 {
		return errors.New("is too large (keep it under 200 KB)")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return errPhotoFormat
	}
	if len(raw) > maxPhotoBytes {
		return errors.New("is too large (keep it under 200 KB)")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" {
		return errPhotoFormat
	}
	if cfg.Width < minPhotoSide || cfg.Height < minPhotoSide {
		return errors.New("is too small (at least 400x400 pixels)")
	}
	if cfg.Width > maxPhotoSide || cfg.Height > maxPhotoSide {
		return errors.New("is too big (at most 1000x1000 pixels)")
	}
	// The full decode catches a truncated or broken file.
	if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
		return errPhotoFormat
	}
	return nil
}

// keepPhotos fills in a speaker's photo from the stored proposal when an edit
// sends the speaker back without it (matched by email), so an edit that only
// changes the title never drops a photo.
func keepPhotos(speakers, old []models.Speaker) {
	for i := range speakers {
		speakers[i].HasPhoto = false
		if speakers[i].Photo != "" {
			continue
		}
		for _, o := range old {
			if o.Photo != "" && strings.EqualFold(o.Email, speakers[i].Email) {
				speakers[i].Photo = o.Photo
				break
			}
		}
	}
}

// anyPhoto: the proposal was made under the photo rule (since 2026-11-30).
// Older proposals have no photos, and editing them never asks for one.
func anyPhoto(speakers []models.Speaker) bool {
	for _, s := range speakers {
		if s.Photo != "" {
			return true
		}
	}
	return false
}

// lightSpeakersSQL rebuilds the speakers JSON without the photos, marking who
// has one. Lists of proposals use it, so a page of 300 talks stays light.
const lightSpeakersSQL = `(SELECT COALESCE(jsonb_agg((s - 'photo') || jsonb_build_object('has_photo', COALESCE(s->>'photo', '') <> '')), '[]'::jsonb) FROM jsonb_array_elements(COALESCE(speakers, '[]'::jsonb)) AS s)`

// lightSpeakers replaces the speakers of the listed proposals with the light
// form, reading only the light form from the database.
func lightSpeakers(cfg *config.Config, proposals []models.Proposal) {
	if len(proposals) == 0 {
		return
	}
	ids := make([]uint, len(proposals))
	for i, p := range proposals {
		ids[i] = p.ID
	}
	var rows []struct {
		ID       uint
		Speakers string
	}
	if err := cfg.DB.Raw("SELECT id, "+lightSpeakersSQL+" AS speakers FROM proposals WHERE id IN ?", ids).Scan(&rows).Error; err != nil {
		cfg.Logger.Error("failed to load light speakers", "error", err)
		return
	}
	byID := make(map[uint]string, len(rows))
	for _, r := range rows {
		byID[r.ID] = r.Speakers
	}
	for i := range proposals {
		if sp, ok := byID[proposals[i].ID]; ok {
			proposals[i].Speakers = datatypes.JSON(sp)
		}
	}
}
