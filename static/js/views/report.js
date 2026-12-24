// "Report this page": the short form anyone can send about an event page, and
// the site team's side of it in the dashboard (the reports, taking a page down
// and bringing it back).
import { API, Auth } from '../app.js';
import { toast } from '../components/toast.js';
import { renderNav } from '../components/nav.js';
import { escapeHtml, showLoading, showError } from '../utils.js';

const UNAVAILABLE = 'This page is not available';

// What a page that the site's team has taken down shows.
export function showUnavailable(container) {
    document.title = `${UNAVAILABLE} | cfp.ninja`;
    container.innerHTML = `
        <div class="text-center py-5">
            <h1 class="h3 mb-4">${UNAVAILABLE}</h1>
            <a href="/" class="btn btn-primary">Browse Events</a>
        </div>
    `;
}

// True for the error the API gives for a page that is taken down.
export function isUnavailable(error) {
    return !!error && error.status === 410;
}

// ---- the form: /e/<slug>/report ----

export async function ReportPageView({ slug }) {
    const main = document.getElementById('main-content');
    showLoading(main);

    let event;
    try {
        event = await API.getEventBySlug(slug);
    } catch (error) {
        if (isUnavailable(error)) {
            showUnavailable(main);
        } else {
            showError(main, 'Event not found or failed to load.');
        }
        return;
    }

    const eventPath = `/e/${encodeURIComponent(event.slug)}`;
    document.title = `Report this page: ${event.name} | cfp.ninja`;

    main.innerHTML = `
        <div class="row justify-content-center">
            <div class="col-lg-6">
                <a href="${eventPath}" class="text-decoration-none">&larr; Back to the event</a>
                <h1 class="mt-3 mb-1">Report this page</h1>
                <p class="text-muted">${escapeHtml(event.name)}</p>
                <form id="report-form" class="mt-3">
                    <div class="mb-3">
                        <label class="form-label" for="report-reason">What is wrong?</label>
                        <textarea class="form-control" id="report-reason" name="reason" rows="5" minlength="3" maxlength="2000" autocomplete="off" required></textarea>
                    </div>
                    <div class="mb-3">
                        <label class="form-label" for="report-contact">Your email (optional)</label>
                        <input type="email" class="form-control" id="report-contact" name="email" maxlength="200" autocomplete="email" inputmode="email">
                        <div class="form-text">Only for a reply. Only our team sees it.</div>
                    </div>
                    <div class="report-extra" aria-hidden="true">
                        <label for="report-subject">Leave this empty</label>
                        <input type="text" id="report-subject" name="subject" tabindex="-1" autocomplete="off">
                    </div>
                    <button type="submit" class="btn btn-primary">Send report</button>
                </form>
            </div>
        </div>
    `;

    const form = main.querySelector('#report-form');
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const button = form.querySelector('button[type="submit"]');
        const data = {
            reason: form.querySelector('#report-reason').value.trim(),
            contact: form.querySelector('#report-contact').value.trim(),
            subject: form.querySelector('#report-subject').value,
        };
        button.disabled = true;
        button.textContent = 'Sending...';
        try {
            await API.reportPage(event.slug, data);
            document.title = 'Report sent | cfp.ninja';
            main.innerHTML = `
                <div class="text-center py-5">
                    <h1 class="h3 mb-3">Thank you</h1>
                    <p class="text-muted mb-4">The cfp.ninja team will look at it.</p>
                    <a href="${eventPath}" class="btn btn-outline-primary">Back to the event</a>
                </div>
            `;
        } catch (error) {
            if (isUnavailable(error)) {
                showUnavailable(main);
                return;
            }
            toast.error(error.message || 'Failed to send the report.');
            button.disabled = false;
            button.textContent = 'Send report';
        }
    });
}

// ---- the site team's list: Dashboard > Reports ----

function longDate(value) {
    if (!value) return '';
    return new Date(value).toLocaleDateString('en-US', { year: 'numeric', month: 'long', day: 'numeric' }).replace(',', '');
}

function renderTakenDown(pages) {
    if (!pages.length) return '';
    return `
        <h6 class="mt-4 mb-2">Pages taken down</h6>
        <div class="list-group">
            ${pages.map(page => `
                <div class="list-group-item report-item">
                    <h6 class="mb-1">${escapeHtml(page.name)}</h6>
                    <span class="text-muted small">Taken down ${escapeHtml(longDate(page.taken_down_at))}</span>
                    <div class="mt-2">
                        <button type="button" class="btn btn-sm btn-outline-primary bring-back-btn" data-event-id="${page.id}">Bring back</button>
                    </div>
                </div>
            `).join('')}
        </div>
    `;
}

function renderReports(reports) {
    if (!reports.length) {
        return '<p class="text-muted">No reports.</p>';
    }
    return `
        <div class="list-group">
            ${reports.map(report => {
                const page = report.page;
                const gone = !page || page.deleted;
                const down = !!(page && page.taken_down_at);
                const name = page ? escapeHtml(page.name) : 'Deleted event';
                return `
                    <div class="list-group-item report-item">
                        <h6 class="mb-1 d-flex flex-wrap align-items-center gap-2">
                            ${gone || down ? `<span>${name}</span>` : `<a href="/e/${encodeURIComponent(page.slug)}" class="text-decoration-none">${name}</a>`}
                            ${down && !gone ? '<span class="badge bg-secondary">Taken down</span>' : ''}
                            ${gone ? '<span class="badge bg-secondary">Deleted</span>' : ''}
                        </h6>
                        <span class="text-muted small">${escapeHtml(longDate(report.created_at))}${report.contact ? ` &middot; ${escapeHtml(report.contact)}` : ''}</span>
                        <p class="mt-2 mb-0 white-space-pre-wrap">${escapeHtml(report.reason)}</p>
                        <div class="mt-2">
                            ${gone ? '' : down
                                ? `<button type="button" class="btn btn-sm btn-outline-primary me-1 bring-back-btn" data-event-id="${page.id}">Bring back</button>`
                                : `<button type="button" class="btn btn-sm btn-outline-danger me-1 take-down-btn" data-event-id="${page.id}">Take down</button>`}
                            <button type="button" class="btn btn-sm btn-outline-primary remove-report-btn" data-report-id="${report.id}">Remove report</button>
                        </div>
                    </div>
                `;
            }).join('')}
        </div>
    `;
}

// The label of the dashboard tab, with the number of reports that wait.
export function reportsTabLabel(waiting) {
    return waiting > 0 ? `Reports (${waiting})` : 'Reports';
}

// Fills the dashboard's Reports tab and keeps it current after each action.
export async function loadReportsTab() {
    const container = document.getElementById('reports-container');
    if (!container) return;
    showLoading(container);

    let data;
    try {
        data = await API.getReports();
    } catch (error) {
        container.innerHTML = `<p class="text-muted">${escapeHtml(error.message || 'Failed to load reports.')}</p>`;
        return;
    }
    const reports = data.reports || [];
    const takenDown = data.taken_down || [];

    // the number in the tab and in the menu follows the list
    const tab = document.getElementById('reports-tab');
    if (tab) tab.textContent = reportsTabLabel(reports.length);
    const user = Auth.getUser();
    if (user && user.is_admin && user.reports_waiting !== reports.length) {
        Auth.setUser({ ...user, reports_waiting: reports.length });
        renderNav();
    }

    container.innerHTML = renderReports(reports) + renderTakenDown(takenDown);

    const act = async (button, working, action, done) => {
        const label = button.textContent;
        button.disabled = true;
        button.textContent = working;
        try {
            await action();
            toast.success(done);
            await loadReportsTab();
        } catch (error) {
            toast.error(error.message || 'That did not work. Please try again.');
            button.disabled = false;
            button.textContent = label;
        }
    };

    container.querySelectorAll('.take-down-btn').forEach(button => {
        button.addEventListener('click', () => act(button, 'Taking down...',
            () => API.setPageTakenDown(button.dataset.eventId, true), 'Page taken down.'));
    });
    container.querySelectorAll('.bring-back-btn').forEach(button => {
        button.addEventListener('click', () => act(button, 'Bringing back...',
            () => API.setPageTakenDown(button.dataset.eventId, false), 'Page is back.'));
    });
    container.querySelectorAll('.remove-report-btn').forEach(button => {
        button.addEventListener('click', () => {
            // A removed report is gone for good: the second press does it.
            if (button.dataset.armed !== 'yes') {
                button.dataset.armed = 'yes';
                button.textContent = 'Remove for good';
                button.classList.replace('btn-outline-primary', 'btn-danger');
                return;
            }
            act(button, 'Removing...', () => API.removeReport(button.dataset.reportId), 'Report removed.');
        });
    });
}
