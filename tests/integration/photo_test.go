package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/sreday/cfp.ninja/pkg/models"
)

// Speaker photos (since 2026-11-30): every new proposal needs one per
// speaker, kept as a JPEG data URL in the speakers JSON; the profile keeps a
// default one. Not retroactive: older proposals have none and stay editable.

func photoProposal(email string, s ...Speaker) ProposalInput {
	if len(s) == 0 {
		s = []Speaker{{Name: "Photo Speaker", Email: email, Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-speaker", Primary: true}}
	}
	return ProposalInput{Title: "Photo talk", Abstract: "About photos", Format: "talk", Duration: 30, Level: "beginner", Speakers: s}
}

func TestCreateProposal_PhotoRequired(t *testing.T) {
	_, token := createTestUserWithJWT("photo-required@test.com", "Photo Required")
	url := fmt.Sprintf("/api/v0/events/%d/proposals", eventGopherCon.ID)
	base := Speaker{Name: "Photo Required", Email: "photo-required@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-required", Primary: true}

	for _, tc := range []struct {
		name  string
		photo string
		none  bool
		want  int
		say   string
	}{
		{name: "no photo", none: true, want: http.StatusBadRequest, say: "every speaker needs a photo"},
		{name: "not a data URL", photo: "https://example.com/me.jpg", want: http.StatusBadRequest, say: "must be a JPEG photo"},
		{name: "PNG data URL", photo: "data:image/png;base64,iVBORw0KGgo=", want: http.StatusBadRequest, say: "must be a JPEG photo"},
		{name: "too small", photo: makeTestPhoto(200, 200), want: http.StatusBadRequest, say: "too small"},
		{name: "too big", photo: makeTestPhoto(1200, 1200), want: http.StatusBadRequest, say: "too big"},
		{name: "good photo", photo: makeTestPhoto(1000, 1000), want: http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			s.Photo, s.NoPhoto = tc.photo, tc.none
			resp := doPost(url, photoProposal("", s), token)
			if tc.say != "" {
				var body map[string]interface{}
				parseJSON(resp, &body)
				msg, _ := body["error"].(string)
				if resp.StatusCode != tc.want || !strings.Contains(msg, tc.say) {
					t.Fatalf("status %d (%q), want %d with %q", resp.StatusCode, msg, tc.want, tc.say)
				}
				return
			}
			assertStatus(t, resp, tc.want)
		})
	}
}

// A co-speaker needs a photo too.
func TestCreateProposal_CoSpeakerPhotoRequired(t *testing.T) {
	_, token := createTestUserWithJWT("photo-duo@test.com", "Photo Duo")
	in := photoProposal("", Speaker{Name: "Photo Duo", Email: "photo-duo@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-duo", Primary: true},
		Speaker{Name: "Co Speaker", Email: "co@test.com", Company: "Initech", JobTitle: "SRE", LinkedIn: "https://linkedin.com/in/co-speaker", NoPhoto: true})
	resp := doPost(fmt.Sprintf("/api/v0/events/%d/proposals", eventGopherCon.ID), in, token)
	assertStatus(t, resp, http.StatusBadRequest)
}

// Lists carry has_photo, never the photo itself; the single proposal has it.
func TestProposalList_LightSpeakers(t *testing.T) {
	_, token := createTestUserWithJWT("photo-list@test.com", "Photo List")
	p := createTestProposal(token, eventGopherCon.ID, photoProposal("", Speaker{Name: "Photo List", Email: "photo-list@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-list", Primary: true}))
	if p == nil {
		t.Fatal("proposal not created")
	}

	resp := doAuthGet(fmt.Sprintf("/api/v0/events/%d/proposals", eventGopherCon.ID), token)
	assertStatus(t, resp, http.StatusOK)
	var list []map[string]json.RawMessage
	parseJSON(resp, &list)
	found := false
	for _, item := range list {
		var id uint
		raw := item["ID"] // gorm.Model has no json tags
		if raw == nil {
			raw = item["id"]
		}
		json.Unmarshal(raw, &id)
		if id != p.ID {
			continue
		}
		found = true
		var speakers []map[string]interface{}
		json.Unmarshal(item["speakers"], &speakers)
		if len(speakers) != 1 || speakers[0]["has_photo"] != true || speakers[0]["photo"] != nil {
			t.Errorf("list speakers = %v, want has_photo and no photo", speakers)
		}
		if speakers[0]["name"] != "Photo List" {
			t.Errorf("list speaker name = %v", speakers[0]["name"])
		}
	}
	if !found {
		t.Fatal("proposal missing from the list")
	}

	one := doAuthGet(fmt.Sprintf("/api/v0/proposals/%d", p.ID), token)
	assertStatus(t, one, http.StatusOK)
	var full map[string]json.RawMessage
	parseJSON(one, &full)
	var speakers []map[string]interface{}
	json.Unmarshal(full["speakers"], &speakers)
	if photo, _ := speakers[0]["photo"].(string); !strings.HasPrefix(photo, "data:image/jpeg;base64,") {
		t.Error("single proposal misses the photo")
	}
}

// An edit that sends the speakers back without photos keeps the stored ones.
func TestUpdateProposal_KeepsPhoto(t *testing.T) {
	_, token := createTestUserWithJWT("photo-keep@test.com", "Photo Keep")
	p := createTestProposal(token, eventGopherCon.ID, photoProposal("", Speaker{Name: "Photo Keep", Email: "photo-keep@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-keep", Primary: true}))
	if p == nil {
		t.Fatal("proposal not created")
	}
	resp := doPut(fmt.Sprintf("/api/v0/proposals/%d", p.ID), map[string]interface{}{
		"title":    "Photo talk, renamed",
		"speakers": []Speaker{{Name: "Photo Keep", Email: "photo-keep@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-keep", Primary: true, NoPhoto: true}},
	}, token)
	assertStatus(t, resp, http.StatusOK)

	var stored models.Proposal
	if err := testConfig.DB.First(&stored, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	sp, _ := stored.GetSpeakers()
	if len(sp) != 1 || sp[0].Photo == "" {
		t.Error("the stored photo was dropped by the edit")
	}
}

// Not retroactive: a proposal from before the photo rule (no photos) can be
// edited without adding one.
func TestUpdateProposal_OldProposalNoPhoto(t *testing.T) {
	user, token := createTestUserWithJWT("photo-old@test.com", "Photo Old")
	old := models.Proposal{EventID: eventGopherCon.ID, Title: "Old talk", Abstract: "From before", Format: "talk", Duration: 30, Level: "beginner",
		Status: models.ProposalStatusSubmitted, CreatedByID: &user.ID}
	old.SetSpeakers([]models.Speaker{{Name: "Photo Old", Email: "photo-old@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-old", Primary: true}})
	if err := testConfig.DB.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	resp := doPut(fmt.Sprintf("/api/v0/proposals/%d", old.ID), map[string]interface{}{
		"title":    "Old talk, edited",
		"speakers": []Speaker{{Name: "Photo Old", Email: "photo-old@test.com", Company: "Acme", JobTitle: "Engineer", LinkedIn: "https://linkedin.com/in/photo-old", Primary: true, NoPhoto: true}},
	}, token)
	assertStatus(t, resp, http.StatusOK)
}

// The profile photo: saved with the profile, returned only on /auth/me?photo=1.
func TestProfilePhoto(t *testing.T) {
	_, token := createTestUserWithJWT("photo-profile@test.com", "Photo Profile")

	bad := doPut("/api/v0/me/profile", map[string]interface{}{"photo": makeTestPhoto(100, 100)}, token)
	assertStatus(t, bad, http.StatusBadRequest)

	resp := doPut("/api/v0/me/profile", map[string]interface{}{"bio": "Bio", "photo": testPhoto}, token)
	assertStatus(t, resp, http.StatusOK)
	var out map[string]interface{}
	parseJSON(resp, &out)
	if out["has_photo"] != true {
		t.Errorf("has_photo = %v, want true", out["has_photo"])
	}

	plain := doAuthGet("/api/v0/auth/me", token)
	var me map[string]interface{}
	parseJSON(plain, &me)
	if _, ok := me["photo"]; ok {
		t.Error("/auth/me carries the photo without ?photo=1")
	}

	with := doAuthGet("/api/v0/auth/me?photo=1", token)
	var me2 map[string]interface{}
	parseJSON(with, &me2)
	if me2["photo"] != testPhoto {
		t.Error("/auth/me?photo=1 misses the photo")
	}

	// A profile save without "photo" leaves it; "" removes it.
	doPut("/api/v0/me/profile", map[string]interface{}{"bio": "New bio"}, token)
	if p, _ := models.UserPhoto(testConfig.DB, me2IDs(me2)); p == "" {
		t.Error("a save without photo removed it")
	}
	doPut("/api/v0/me/profile", map[string]interface{}{"photo": ""}, token)
	if p, _ := models.UserPhoto(testConfig.DB, me2IDs(me2)); p != "" {
		t.Error(`"photo": "" did not remove it`)
	}
}

func me2IDs(me map[string]interface{}) uint {
	id, _ := me["id"].(float64)
	return uint(id)
}
