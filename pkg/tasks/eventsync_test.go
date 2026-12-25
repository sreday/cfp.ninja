package tasks

import (
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/sreday/cfp.ninja/pkg/conf42"
	"github.com/sreday/cfp.ninja/pkg/models"
)

func TestConf42Slug(t *testing.T) {
	tests := []struct {
		shortURL string
		want     string
	}{
		{"golang2026", "conf42-golang-2026"},
		{"machinelearning2026", "conf42-machinelearning-2026"},
		{"sre2026", "conf42-sre-2026"},
		{"devsecops2026", "conf42-devsecops-2026"},
		{"cloud2026", "conf42-cloud-2026"},
		{"dbd2026", "conf42-dbd-2026"},
		{"llms2026", "conf42-llms-2026"},
		{"obs2026", "conf42-obs-2026"},
		{"agents2026", "conf42-agents-2026"},
		{"prompt2026", "conf42-prompt-2026"},
		{"platform2026", "conf42-platform-2026"},
		{"mlops2026", "conf42-mlops-2026"},
		{"ce2026", "conf42-ce-2026"},
		{"GoLang2026", "conf42-golang-2026"},
		// Invalid inputs
		{"", ""},
		{"2026", ""},
		{"golang", ""},
		{"golang-2026", ""},
		{"golang_2026", ""},
		{"go2026extra", ""},
	}

	for _, tt := range tests {
		t.Run(tt.shortURL, func(t *testing.T) {
			got := conf42Slug(tt.shortURL)
			if got != tt.want {
				t.Errorf("conf42Slug(%q) = %q, want %q", tt.shortURL, got, tt.want)
			}
		})
	}
}

func TestConf42Tags(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"Machine Learning", "conf42,ml,ai"},
		{"SRE", "conf42,sre,reliability"},
		{"Cloud Native", "conf42,cloud,cloud-native"},
		{"Golang", "conf42,go,golang"},
		{"Database & Data", "conf42,database,data"},
		{"Large Language Models", "conf42,llm,ai"},
		{"Observability", "conf42,observability,monitoring"},
		{"Autonomous Agents", "conf42,agents,ai"},
		{"DevSecOps", "conf42,devsecops,security"},
		{"Prompt Engineering", "conf42,prompt-engineering,ai"},
		{"Platform Engineering", "conf42,platform-engineering,devops"},
		{"MLOps", "conf42,mlops,ml"},
		{"Chaos Engineering", "conf42,chaos-engineering,sre"},
		// Unknown topic falls back to just "conf42"
		{"Something New", "conf42"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := conf42Tags(tt.name)
			if got != tt.want {
				t.Errorf("conf42Tags(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

func TestGetSitePrefix(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://sreday.com", "sreday"},
		{"https://llmday.com", "llmday"},
		{"https://devopsnotdead.com", "devopsnotdead"},
		{"https://platformday.com", "platformday"},
		{"https://www.example.com", "www"},
		{"not-a-url", ""},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got := getSitePrefix(tt.url)
			if got != tt.want {
				t.Errorf("getSitePrefix(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestSlugFromCFPLink(t *testing.T) {
	tests := []struct {
		cfpLink string
		want    string
	}{
		{"https://cfp.ninja/e/my-event", "my-event"},
		{"https://cfp.ninja/e/my-event/", "my-event"},
		{"https://cfp.ninja/e/sreday-london-2026", "sreday-london-2026"},
		{"", ""},
		{"https://example.com/e/foo", ""},
		{"https://cfp.ninja/e/", ""},
	}

	for _, tt := range tests {
		t.Run(tt.cfpLink, func(t *testing.T) {
			got := slugFromCFPLink(tt.cfpLink)
			if got != tt.want {
				t.Errorf("slugFromCFPLink(%q) = %q, want %q", tt.cfpLink, got, tt.want)
			}
		})
	}
}

func TestMakeSlug(t *testing.T) {
	tests := []struct {
		prefix   string
		eventURL string
		want     string
	}{
		{"sreday", "./2026-london-q1/", "sreday-2026-london-q1"},
		{"llmday", "./2026-berlin/", "llmday-2026-berlin"},
		{"", "2026-london", "2026-london"},
		{"devopsnotdead", "2026-q2", "devopsnotdead-2026-q2"},
		{"platformday", "./2026-austin-q4/", "platformday-2026-austin-q4"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := makeSlug(tt.prefix, tt.eventURL)
			if got != tt.want {
				t.Errorf("makeSlug(%q, %q) = %q, want %q", tt.prefix, tt.eventURL, got, tt.want)
			}
		})
	}
}

func TestRenderDescription(t *testing.T) {
	event := models.Event{
		Name:      "SREday London 2026",
		Slug:      "sreday-london-2026",
		Location:  "London",
		Country:   "UK",
		StartDate: time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 3, 16, 0, 0, 0, 0, time.UTC),
		Website:   "https://sreday.com/2026-london",
	}

	tests := []struct {
		name     string
		template string
		want     string
	}{
		{"empty template", "", ""},
		{"plain text", "Welcome to the conference!", "Welcome to the conference!"},
		{"event name", "Join us at {{ name }}", "Join us at SREday London 2026"},
		{"multiple fields", "{{ name }} in {{ location }}, {{ country }}", "SREday London 2026 in London, UK"},
		{"start date", "on {{ start_date }}", "on 15 March 2026"},
		{"website", "[link]({{ website }})", "[link](https://sreday.com/2026-london)"},
		{"invalid template", "{{.BadSyntax", ""},
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderDescription(logger, tt.template, event)
			if got != tt.want {
				t.Errorf("renderDescription(%q) = %q, want %q", tt.template, got, tt.want)
			}
		})
	}
}

func TestLogoForSource(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://sreday.com", "/img/stickers/sreday.png"},
		{"https://llmday.com", "/img/stickers/llmday.png"},
		{"https://devopsnotdead.com", "/img/stickers/devopsnotdead.png"},
		{"https://platformday.com", "/img/stickers/platformday.png"},
		{"https://www.conf42.com", "/img/stickers/conf42.png"},
		{"https://example.com", ""},
		{"://not-a-url", ""},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got := logoForSource(tt.url)
			if got != tt.want {
				t.Errorf("logoForSource(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestTermsURLForSource(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://sreday.com", "https://sreday.com/assets/tnc.pdf"},
		{"https://llmday.com", "https://llmday.com/assets/tnc.pdf"},
		{"https://devopsnotdead.com", "https://devopsnotdead.com/assets/tnc.pdf"},
		{"https://platformday.com", "https://platformday.com/assets/tnc.pdf"},
		{"https://www.conf42.com", "https://www.conf42.com/terms-and-conditions.pdf"},
		{"https://example.com", ""},
		{"://not-a-url", ""},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got := termsURLForSource(tt.url)
			if got != tt.want {
				t.Errorf("termsURLForSource(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestConf42EventSlug(t *testing.T) {
	tests := []struct {
		shortURL, cfpURL, want string
	}{
		// a renamed short_url keeps the slug of its existing CFP
		{"chaos2026", "https://cfp.ninja/e/conf42-ce-2026", "conf42-ce-2026"},
		{"chaos2027", "https://www.cfp.ninja/e/conf42-ce-2027/", "conf42-ce-2027"},
		// no cfp_url, or one that isn't a cfp.ninja event: derive from short_url
		{"golang2027", "", "conf42-golang-2027"},
		{"ce2025", "https://www.papercall.io/conf42-chaos-engineering-2025", "conf42-ce-2025"},
		{"sre2027", "https://cfp.ninja/e/", "conf42-sre-2027"},
	}
	for _, tt := range tests {
		got := conf42EventSlug(conf42.EventEntry{ShortURL: tt.shortURL, CFPURL: tt.cfpURL})
		if got != tt.want {
			t.Errorf("conf42EventSlug(%q, %q) = %q, want %q", tt.shortURL, tt.cfpURL, got, tt.want)
		}
	}
}

func TestConf42TagsNewNames(t *testing.T) {
	tests := []struct{ name, want string }{
		{"Software Factory", "conf42,software-factory,ai,devops"},
		{"Software Delivery", "conf42,software-delivery,devops,ci-cd"},
		{"Software Supply Chain Security", "conf42,supply-chain,security,devsecops"},
		{"Agent DLC", "conf42,agents,ai,sdlc"},
		// the longer key wins, whatever the map order
		{"DevSecOps", "conf42,devsecops,security"},
		{"Database DevOps", "conf42,database,devops"},
		{"DevOps", "conf42,devops"},
		{"Something New", "conf42"},
	}
	for _, tt := range tests {
		for i := 0; i < 20; i++ {
			if got := conf42Tags(tt.name); got != tt.want {
				t.Fatalf("conf42Tags(%q) = %q, want %q", tt.name, got, tt.want)
			}
		}
	}
}

func TestConf42EntryHasCFP(t *testing.T) {
	no := false
	yes := true
	if !(conf42.EventEntry{}).HasCFP() {
		t.Error("an entry without cfp: must have a CFP")
	}
	if !(conf42.EventEntry{CFP: &yes}).HasCFP() {
		t.Error("cfp: true must have a CFP")
	}
	if (conf42.EventEntry{CFP: &no}).HasCFP() {
		t.Error("cfp: false must not have a CFP")
	}
}

func TestConf42ClosesOneMonthBefore(t *testing.T) {
	for event, want := range map[string]string{
		"2027-02-04": "2027-01-04", "2027-01-21": "2026-12-21", "2027-03-31": "2027-02-28", "2028-03-30": "2028-02-29", "2027-05-31": "2027-04-30",
	} {
		d, _ := time.Parse("2006-01-02", event)
		if got := conf42CloseAt(d).Format("2006-01-02 15:04"); got != want+" 23:59" {
			t.Errorf("%s closes %s, want %s", event, got, want)
		}
	}
}
