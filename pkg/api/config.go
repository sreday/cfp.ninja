package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sreday/cfp.ninja/pkg/config"
)

// AppConfig represents the public application configuration
type AppConfig struct {
	AuthProviders                []string `json:"auth_providers"`
	StripePublishableKey         string   `json:"stripe_publishable_key,omitempty"`
	EventListingFee              int      `json:"event_listing_fee,omitempty"`
	EventListingFeeCurrency      string   `json:"event_listing_fee_currency,omitempty"`
	SubmissionListingFee         int      `json:"submission_listing_fee,omitempty"`
	SubmissionListingFeeCurrency string   `json:"submission_listing_fee_currency,omitempty"`
	PaymentsEnabled              bool     `json:"payments_enabled"`
	MaxProposalsPerEvent         int      `json:"max_proposals_per_event"`
	MaxOrganizersPerEvent        int      `json:"max_organizers_per_event"`
	NotificationEmail            string   `json:"notification_email,omitempty"`
	LegalName                    string   `json:"legal_name"`
	LegalAddress                 string   `json:"legal_address"`
	LegalEmail                   string   `json:"legal_email"`
	LegalCompanyNo               string   `json:"legal_company_no"`
}

// ConfigHandler returns the public application configuration
func ConfigHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			encodeError(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		providers := []string{}
		if cfg.GitHubClientID != "" && cfg.GitHubClientSecret != "" {
			providers = append(providers, "github")
		}
		if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
			providers = append(providers, "google")
		}

		paymentsEnabled := cfg.StripeSecretKey != "" && cfg.StripePublishableKey != ""

		resp := AppConfig{
			AuthProviders:         providers,
			PaymentsEnabled:       paymentsEnabled,
			MaxProposalsPerEvent:  cfg.MaxProposalsPerEvent,
			MaxOrganizersPerEvent: cfg.MaxOrganizersPerEvent,
			LegalName:             cfg.LegalName,
			LegalAddress:          cfg.LegalAddress,
			LegalEmail:            cfg.LegalEmail,
			LegalCompanyNo:        cfg.LegalCompanyNo,
		}
		if paymentsEnabled {
			resp.StripePublishableKey = cfg.StripePublishableKey
			resp.EventListingFee = cfg.EventListingFee
			resp.EventListingFeeCurrency = cfg.EventListingFeeCurrency
			resp.SubmissionListingFee = cfg.SubmissionListingFee
			resp.SubmissionListingFeeCurrency = cfg.SubmissionListingFeeCurrency
		}

		// Extract bare email address from EmailFrom (format: "Name <addr>")
		notifEmail := cfg.EmailFrom
		if i := strings.Index(notifEmail, "<"); i >= 0 {
			if j := strings.Index(notifEmail, ">"); j > i {
				notifEmail = notifEmail[i+1 : j]
			}
		}
		// The "Send us an email" button on the submitted page writes to this
		// address. Offer it only while the address can receive mail: a
		// send-only domain (no MX record) bounces every speaker who writes.
		notifEmail = strings.TrimSpace(notifEmail)
		if at := strings.LastIndex(notifEmail, "@"); at >= 0 && CanReceiveMail(notifEmail[at+1:]) {
			resp.NotificationEmail = notifEmail
		}

		encodeResponse(w, r, resp)
	}
}

// CanReceiveMail reports whether a domain accepts mail (has an MX record).
// A variable so tests can replace the DNS lookup.
var CanReceiveMail = mxCached

var (
	mxMu      sync.Mutex
	mxAnswers = map[string]mxAnswer{}
)

type mxAnswer struct {
	ok bool
	at time.Time
}

// mxCached asks DNS at most once every 10 minutes per domain, so the button
// comes back by itself once the domain gets an MX record. A failed lookup
// counts as "cannot receive": better no button than a bounce.
func mxCached(domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return false
	}
	mxMu.Lock()
	a, seen := mxAnswers[domain]
	mxMu.Unlock()
	if seen && time.Since(a.at) < 10*time.Minute {
		return a.ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mxs, err := net.DefaultResolver.LookupMX(ctx, domain)
	ok := false
	if err == nil {
		for _, mx := range mxs {
			// "." is the null MX: the domain says it takes no mail.
			if mx != nil && mx.Host != "" && mx.Host != "." {
				ok = true
				break
			}
		}
	}
	mxMu.Lock()
	mxAnswers[domain] = mxAnswer{ok: ok, at: time.Now()}
	mxMu.Unlock()
	return ok
}
