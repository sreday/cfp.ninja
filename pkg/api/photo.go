package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg" // decode the speaker photos
	"sort"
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
	if len(raw) > maxPhotoBytes {
		return errors.New("is too large (keep it under 200 KB)")
	}
	// The full decode catches a truncated or broken file.
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return errPhotoFormat
	}
	if notAPerson(img) {
		return errNotAPerson
	}
	return nil
}

var errNotAPerson = errors.New("does not look like a photo of a person (a logo, text or drawing?). Please use a real photo of yourself")

// notAPerson catches pictures that are not a photo of someone: logos, text,
// emoji, identicons and flat drawings. No face model on the server (that
// would mean a new dependency and a newer Go); cheap signs are enough for
// these, and the people (and tools) that turn the photo into a headshot
// check the rest by eye. A plain studio or edited backdrop is fine: the
// backdrop (the colour along the picture's border) is set aside and only
// what stands in front of it is judged:
//   - almost nothing in front of the backdrop (a blank or tiny graphic);
//   - few colours, or large areas of exactly one colour (graphics, text);
//   - in a colour picture, no skin-coloured pixels at all (after cropping
//     to face and shoulders a face is always there). Black-and-white
//     photos skip this one and need enough shades of grey instead.
func notAPerson(img image.Image) bool {
	m := personMetrics(img)
	if !m.ok {
		return false
	}
	switch {
	case m.content < 0.10:
		return true
	case m.colours < 150, m.chroma > 0.10 && m.colours < 300:
		return true
	case m.same > 0.3: // photos measured 0.00-0.10, flat cartoons and logos 0.45 and up
		return true
	case m.chroma > 0.10 && m.skin < 0.025:
		return true
	case m.chroma <= 0.10 && m.greys < 24:
		return true
	}
	return false
}

type photoMetrics struct {
	ok                          bool
	content, same, chroma, skin float64 // shares of the content pixels (content: of the picture)
	colours, greys              int
}

func personMetrics(img image.Image) photoMetrics {
	const n = 96
	b := img.Bounds()
	if b.Dx() < n || b.Dy() < n {
		return photoMetrics{}
	}
	px := make([][3]int, n*n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			r16, g16, b16, _ := img.At(b.Min.X+x*b.Dx()/n, b.Min.Y+y*b.Dy()/n).RGBA()
			px[y*n+x] = [3]int{int(r16 >> 8), int(g16 >> 8), int(b16 >> 8)}
		}
	}
	// The backdrop: the median colour of the border.
	var border [3][]int
	for i := 0; i < n; i++ {
		for _, p := range [][3]int{px[i], px[(n-1)*n+i], px[i*n], px[i*n+n-1]} {
			for c := 0; c < 3; c++ {
				border[c] = append(border[c], p[c])
			}
		}
	}
	var bg [3]int
	for c := 0; c < 3; c++ {
		sort.Ints(border[c])
		bg[c] = border[c][len(border[c])/2]
	}
	near := func(p [3]int) bool {
		return absInt(p[0]-bg[0])+absInt(p[1]-bg[1])+absInt(p[2]-bg[2]) < 36
	}
	colours := map[int]bool{}
	greys := map[int]bool{}
	var content, same, chroma, skin int
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			p := px[y*n+x]
			if near(p) {
				continue
			}
			content++
			q := (p[0]>>3)<<10 | (p[1]>>3)<<5 | p[2]>>3
			colours[q] = true
			greys[(p[0]+p[1]+p[2])/12] = true
			if x > 0 && !near(px[y*n+x-1]) && px[y*n+x-1] == p {
				same++
			}
			if absInt(p[0]-p[1]) > 12 || absInt(p[1]-p[2]) > 12 || absInt(p[0]-p[2]) > 12 {
				chroma++
			}
			r, g, bl := float64(p[0]), float64(p[1]), float64(p[2])
			cb := 128 - 0.168736*r - 0.331264*g + 0.5*bl
			cr := 128 + 0.5*r - 0.418688*g - 0.081312*bl
			if cb >= 77 && cb <= 127 && cr >= 133 && cr <= 173 { // Chai and Ngan, wide on purpose
				skin++
			}
		}
	}
	m := photoMetrics{ok: true, content: float64(content) / float64(n*n), colours: len(colours), greys: len(greys)}
	if content > 0 {
		m.same = float64(same) / float64(content)
		m.chroma = float64(chroma) / float64(content)
		m.skin = float64(skin) / float64(content)
	}
	return m
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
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
