// CFP.ninja Frontend JavaScript - Main Entry Point
import { router } from './router.js';
import { renderNav } from './components/nav.js';
import { toast } from './components/toast.js';
import { initTheme } from './theme.js';
import { escapeHtml } from './utils.js';

// Views
import { EventsView } from './views/events.js';
import { EventDetailView } from './views/event.js';
import { SubmitProposalView } from './views/submit.js';
import { DashboardView } from './views/dashboard.js';
import { CreateEventView } from './views/create-event.js';
import { ManageEventView } from './views/manage-event.js';
import { ProposalsView } from './views/proposals.js';
import { CliView } from './views/cli.js';
import { PricingView } from './views/pricing.js';
import { EditProposalView } from './views/edit-proposal.js';
import { SubmissionSuccessView } from './views/submission-success.js';
import { StatsView } from './views/stats.js';
import { TermsView } from './views/terms.js';
import { LoginView } from './views/login.js';
import { GameView } from './views/game.js';
import { ReportPageView } from './views/report.js';

// App configuration (populated on init)
let appConfig = { auth_providers: ['github', 'google'] }; // defaults until fetched

export function getAppConfig() {
    return appConfig;
}

// API helper functions
export const API = {
    baseUrl: '/api/v0',

    async getConfig() {
        const res = await fetch(`${this.baseUrl}/config`);
        if (!res.ok) throw new Error('Failed to fetch config');
        return res.json();
    },

    async request(method, endpoint, data = null, token = null) {
        const headers = {
            'Content-Type': 'application/json',
        };

        // Only set Authorization header when an explicit token is provided (e.g. CLI).
        // Browser sessions rely on the HttpOnly session cookie (auto-sent by fetch).
        if (token) {
            headers['Authorization'] = `Bearer ${token}`;
        }

        const controller = new AbortController();
        const timeoutId = setTimeout(() => controller.abort(), 30000); // 30s timeout

        const options = {
            method,
            headers,
            signal: controller.signal,
        };

        if (data && method !== 'GET') {
            options.body = JSON.stringify(data);
        }

        let response;
        try {
            response = await fetch(`${this.baseUrl}${endpoint}`, options);
        } finally {
            clearTimeout(timeoutId);
        }

        // Handle no content responses
        if (response.status === 204) {
            return null;
        }

        const json = await response.json();

        if (!response.ok) {
            const error = new Error(json.error || 'Request failed');
            error.status = response.status; // e.g. 410: a page that is taken down
            throw error;
        }

        return json;
    },

    // Auth
    // getMe({ photo: true }) also returns the profile photo (a ~100 KB data
    // URL): only the profile and submit forms ask for it.
    getMe({ photo = false } = {}) {
        return this.request('GET', photo ? '/auth/me?photo=1' : '/auth/me');
    },

    // Events
    getEvents(params = {}) {
        const query = new URLSearchParams(params).toString();
        return this.request('GET', `/events${query ? '?' + query : ''}`);
    },

    getEvent(id) {
        return this.request('GET', `/events/${id}`);
    },

    getEventForOrganizer(id) {
        return this.request('GET', `/me/events/${id}`);
    },

    async getEventBySlug(slug) {
        const event = await this.request('GET', `/e/${slug}`);
        // A renamed event still answers on its old slug: show the current one.
        if (event && event.slug && event.slug !== slug) {
            const from = `/e/${slug}`;
            const path = window.location.pathname;
            if (path === from || path.startsWith(from + '/')) {
                history.replaceState(history.state, '', `/e/${event.slug}` + path.slice(from.length) + window.location.search);
            }
        }
        return event;
    },

    createEvent(data) {
        return this.request('POST', '/events', data);
    },

    updateEvent(id, data) {
        return this.request('PUT', `/events/${id}`, data);
    },

    deleteEvent(id) {
        return this.request('DELETE', `/events/${id}`);
    },

    // "Report this page" (anyone), and the site team's side of it
    reportPage(slug, data) {
        return this.request('POST', `/e/${encodeURIComponent(slug)}/report`, data);
    },

    getReports() {
        return this.request('GET', '/reports');
    },

    removeReport(id) {
        return this.request('DELETE', `/reports/${id}`);
    },

    setPageTakenDown(eventId, down) {
        return this.request('PUT', `/events/${eventId}/takedown`, { down });
    },

    // My Events & Proposals (for dashboard)
    getMyDashboard() {
        return this.request('GET', '/me/events');
    },

    getProposalStats(days = 7) {
        return this.request('GET', `/stats/proposals?days=${days}`);
    },

    // Proposals
    createProposal(eventId, data) {
        return this.request('POST', `/events/${eventId}/proposals`, data);
    },

    getProposal(id) {
        return this.request('GET', `/proposals/${id}`);
    },

    updateProposal(id, data) {
        return this.request('PUT', `/proposals/${id}`, data);
    },

    deleteProposal(id) {
        return this.request('DELETE', `/proposals/${id}`);
    },

    updateProposalStatus(id, status) {
        return this.request('PUT', `/proposals/${id}/status`, { status });
    },

    rateProposal(id, rating) {
        return this.request('PUT', `/proposals/${id}/rating`, { rating });
    },

    confirmAttendance(id) {
        return this.request('PUT', `/proposals/${id}/confirm`, {});
    },

    emergencyCancel(id) {
        return this.request('PUT', `/proposals/${id}/emergency-cancel`, {});
    },

    // Event proposals (for organizers)
    getEventProposals(eventId, params = {}) {
        const query = new URLSearchParams(params).toString();
        return this.request('GET', `/events/${eventId}/proposals${query ? '?' + query : ''}`);
    },

    // Countries
    getCountries() {
        return this.request('GET', '/countries');
    },

    // Organizers
    getEventOrganizers(eventId) {
        return this.request('GET', `/events/${eventId}/organizers`);
    },

    addEventOrganizer(eventId, email) {
        return this.request('POST', `/events/${eventId}/organizers`, { email });
    },

    removeEventOrganizer(eventId, userId) {
        return this.request('DELETE', `/events/${eventId}/organizers/${userId}`);
    },

    // Payments
    createEventCheckout(eventId) {
        return this.request('POST', `/events/${eventId}/checkout`);
    },

    createProposalCheckout(eventId, proposalId) {
        return this.request('POST', `/events/${eventId}/proposals/${proposalId}/checkout`);
    },

    // Profile (speaker defaults)
    updateMyProfile(data) {
        return this.request('PUT', '/me/profile', data);
    },

    // Saved talks (deck)
    listMyTalks() {
        return this.request('GET', '/me/talks');
    },

    getMyTalk(id) {
        return this.request('GET', `/me/talks/${id}`);
    },

    createMyTalk(data) {
        return this.request('POST', '/me/talks', data);
    },

    updateMyTalk(id, data) {
        return this.request('PUT', `/me/talks/${id}`, data);
    },

    deleteMyTalk(id) {
        return this.request('DELETE', `/me/talks/${id}`);
    },

    saveTalkFromProposal(proposalId) {
        return this.request('POST', `/me/talks/from-proposal/${proposalId}`);
    },

    // Frog Ninja scoreboard (/game)
    getGameScores(board) {
        return this.request('GET', '/game/scores' + (board === 'agents' ? '?board=agents' : ''));
    },

    // "that automated verdict was wrong, it was me"
    appealGameScore() {
        return this.request('POST', '/game/appeal');
    },

    submitGameScore(round) {
        return this.request('POST', '/game/scores', round);
    },

    // the event log of a finished run (anonymous), kept to find bugs
    submitGameTrace(trace) {
        return this.request('POST', '/game/traces', trace);
    }
};

// Auth management (session cookie for browser, Authorization header for CLI/API keys)
export const Auth = {
    USER_KEY: 'cfpninja_user',

    getUser() {
        const user = localStorage.getItem(this.USER_KEY);
        if (!user) return null;
        try {
            return JSON.parse(user);
        } catch (e) {
            localStorage.removeItem(this.USER_KEY);
            return null;
        }
    },

    setUser(user) {
        localStorage.setItem(this.USER_KEY, JSON.stringify(user));
    },

    async logout() {
        // Clear server-side session cookie (best-effort)
        try {
            await fetch('/api/v0/auth/logout', { method: 'POST' });
        } catch (_) { /* ignore */ }
        localStorage.removeItem(this.USER_KEY);
        renderNav();
        router.navigate('/');
        toast.info('You have been logged out.');
    },

    isLoggedIn() {
        return !!this.getUser();
    },

    // OAuth popup login
    login(provider = 'github') {
        const width = 500;
        const height = 600;
        const left = (window.innerWidth - width) / 2;
        const top = (window.innerHeight - height) / 2;

        const popup = window.open(
            `/api/v0/auth/${provider}`,
            'CFP.ninja Login',
            `width=${width},height=${height},left=${left},top=${top}`
        );

        // Check if popup was blocked
        if (!popup) {
            toast.error('Popup was blocked. Please allow popups for this site.');
            return;
        }

        // Listen for message from popup
        const handleMessage = async (event) => {
            if (event.origin !== window.location.origin) return;

            if (event.data.type === 'oauth-success') {
                cleanup();
                popup?.close();

                // Fetch user info (cookie was set by the callback)
                try {
                    const user = await API.getMe();

                    // Record terms acceptance if not already recorded
                    if (!user.terms_accepted_at) {
                        try {
                            await API.request('POST', '/auth/accept-terms');
                            user.terms_accepted_at = new Date().toISOString();
                        } catch (err) {
                            console.error('Failed to record terms acceptance:', err);
                        }
                    }

                    this.setUser(user);
                    renderNav();
                    toast.success(`Welcome, ${user.name}!`);

                    // Refresh current view or redirect to dashboard
                    router.handleRoute();
                } catch (error) {
                    console.error('Failed to fetch user:', error);
                    toast.error('Login failed. Please try again.');
                }
            }
        };

        window.addEventListener('message', handleMessage);

        // Clean up listener if popup closes without completing
        let checkClosed = null;
        const cleanup = () => {
            window.removeEventListener('message', handleMessage);
            if (checkClosed) {
                clearInterval(checkClosed);
                checkClosed = null;
            }
        };

        checkClosed = setInterval(() => {
            if (popup.closed) {
                cleanup();
            }
        }, 500);

        // Safety timeout: clean up after 10 minutes if popup is still open
        setTimeout(() => {
            if (checkClosed) {
                cleanup();
            }
        }, 10 * 60 * 1000);
    },

    // Initialize auth state
    async init() {
        // Clean up legacy token from localStorage (now stored in HttpOnly cookie)
        localStorage.removeItem('cfpninja_token');

        // Validate session by calling /auth/me (cookie auto-sent)
        try {
            const user = await API.getMe();
            this.setUser(user);

            // Existing user who hasn't accepted terms — prompt them
            if (!user.terms_accepted_at) {
                this._showTermsAcceptanceModal();
            }
        } catch (error) {
            // Session invalid or not logged in — silently clear cached user
            localStorage.removeItem(this.USER_KEY);
        }
    },

    // Show modal requiring terms acceptance for existing users
    _showTermsAcceptanceModal() {
        // Remove any existing modal
        document.getElementById('terms-modal-backdrop')?.remove();
        document.getElementById('terms-acceptance-modal')?.remove();

        const backdrop = document.createElement('div');
        backdrop.id = 'terms-modal-backdrop';
        backdrop.className = 'modal-backdrop fade show';
        document.body.appendChild(backdrop);

        const modal = document.createElement('div');
        modal.id = 'terms-acceptance-modal';
        modal.className = 'modal fade show';
        modal.style.display = 'block';
        modal.setAttribute('role', 'dialog');
        modal.setAttribute('aria-modal', 'true');
        modal.setAttribute('aria-labelledby', 'terms-modal-title');
        modal.innerHTML = `
            <div class="modal-dialog modal-dialog-centered">
                <div class="modal-content">
                    <div class="modal-header">
                        <h5 class="modal-title" id="terms-modal-title">Terms &amp; Conditions</h5>
                    </div>
                    <div class="modal-body">
                        <p>We've updated our Terms &amp; Conditions. Please review and accept them to continue using CFP.ninja.</p>
                        <p><a href="/terms" target="_blank" rel="noopener">Read the full Terms &amp; Conditions</a></p>
                        <div class="form-check mt-3">
                            <input class="form-check-input" type="checkbox" id="terms-modal-checkbox">
                            <label class="form-check-label" for="terms-modal-checkbox">
                                I accept the <a href="/terms" target="_blank" rel="noopener">Terms &amp; Conditions</a>
                            </label>
                        </div>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-secondary" id="terms-modal-decline">Decline &amp; Log Out</button>
                        <button type="button" class="btn btn-primary" id="terms-modal-accept" disabled>Continue</button>
                    </div>
                </div>
            </div>
        `;
        document.body.appendChild(modal);
        document.body.classList.add('modal-open');

        const checkbox = document.getElementById('terms-modal-checkbox');
        const acceptBtn = document.getElementById('terms-modal-accept');
        const declineBtn = document.getElementById('terms-modal-decline');

        checkbox.addEventListener('change', () => {
            acceptBtn.disabled = !checkbox.checked;
        });

        const closeModal = () => {
            modal.remove();
            backdrop.remove();
            document.body.classList.remove('modal-open');
        };

        acceptBtn.addEventListener('click', async () => {
            acceptBtn.disabled = true;
            acceptBtn.textContent = 'Saving...';
            try {
                await API.request('POST', '/auth/accept-terms');
                const user = this.getUser();
                if (user) {
                    user.terms_accepted_at = new Date().toISOString();
                    this.setUser(user);
                }
                closeModal();
                toast.success('Terms accepted. Welcome back!');
            } catch (err) {
                console.error('Failed to accept terms:', err);
                toast.error('Failed to save. Please try again.');
                acceptBtn.disabled = false;
                acceptBtn.textContent = 'Continue';
            }
        });

        declineBtn.addEventListener('click', () => {
            closeModal();
            this.logout();
        });

        // Focus the checkbox for accessibility
        checkbox.focus();
    }
};

// Protected route wrapper
export function requireAuth(viewFn) {
    return async (params, query) => {
        if (!Auth.isLoggedIn()) {
            toast.warning('Please log in to access this page.');
            router.navigate('/login');
            return;
        }
        return viewFn(params, query);
    };
}

// Not found view
function NotFoundView(path) {
    const main = document.getElementById('main-content');
    main.innerHTML = `
        <div class="text-center py-5">
            <h1>404</h1>
            <p class="text-muted">Page not found: ${escapeHtml(path)}</p>
            <a href="/" class="btn btn-primary">Go Home</a>
        </div>
    `;
}

// Initialize application
async function init() {
    // Initialize theme early to prevent flash of wrong theme
    initTheme();

    // Fetch app config (available auth providers, etc.)
    try {
        appConfig = await API.getConfig();
    } catch (e) {
        console.warn('Could not fetch app config, using defaults');
    }

    // Initialize auth
    await Auth.init();

    // Render navigation
    renderNav();

    // Setup routes
    router
        .add('/', EventsView)
        .add('/cli', CliView)
        .add('/pricing', PricingView)
        .add('/terms', TermsView)
        .add('/login', LoginView)
        .add('/game', GameView)
        .add('/e/:slug', EventDetailView)
        .add('/e/:slug/submit', requireAuth(SubmitProposalView))
        .add('/e/:slug/submitted', requireAuth(SubmissionSuccessView))
        .add('/e/:slug/report', ReportPageView)
        .add('/proposals/:id/edit', requireAuth(EditProposalView))
        .add('/dashboard', requireAuth(DashboardView))
        .add('/dashboard/proposals', requireAuth(DashboardView))
        .add('/dashboard/events', requireAuth(DashboardView))
        .add('/dashboard/defaults', requireAuth(DashboardView))
        .add('/dashboard/saved-talks', requireAuth(DashboardView))
        .add('/dashboard/reports', requireAuth(DashboardView))
        .add('/dashboard/events/new', requireAuth(CreateEventView))
        .add('/dashboard/events/:id', requireAuth(ManageEventView))
        .add('/dashboard/events/:id/proposals', requireAuth(ProposalsView))
        .add('/dashboard/stats', requireAuth(StatsView))
        .notFound(NotFoundView);

    // Before each route - re-render nav
    router.beforeEach = async () => {
        renderNav();
        return true;
    };

    // Start router
    router.start();
}

// Run on DOM ready
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
} else {
    init();
}
