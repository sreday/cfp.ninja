package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sreday/cfp.ninja/pkg/models"
)

func TestOrganizerRefs(t *testing.T) {
	u := models.User{Name: "Ada Example", Email: "ada@example.com", Bio: "a bio", Company: "Example Ltd",
		JobTitle: "Engineer", LinkedIn: "https://www.linkedin.com/in/example", Timezone: "Europe/London", PictureURL: "https://example.com/p.jpg"}
	u.ID = 7
	refs := organizerRefs([]models.User{u})
	if len(refs) != 1 || refs[0].ID != 7 || refs[0].Name != u.Name || refs[0].Email != u.Email {
		t.Fatalf("id, name and email must stay: %+v", refs)
	}
	out, err := json.Marshal(models.Event{Organizers: refs})
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{u.Bio, u.Company, u.JobTitle, u.LinkedIn, u.PictureURL} {
		if strings.Contains(string(out), private) {
			t.Errorf("the response carries %q", private)
		}
	}
	if !(&models.Event{Organizers: refs}).IsOrganizer(7) {
		t.Error("the page still has to recognise an organiser by id")
	}
}
