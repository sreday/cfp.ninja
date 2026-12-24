// Proposals review view (organizer)
import { API } from '../app.js';
import { router } from '../router.js';
import { toast } from '../components/toast.js';
import {
    escapeHtml,
    escapeAttr,
    sanitizeUrl,
    formatDate,
    showLoading,
    showError,
    truncate,
    PROPOSAL_STATUSES,
    EXPERIENCE_LEVELS
} from '../utils.js';
import { bucket as tzBucket, TZ_BUCKETS } from '../timezone.js';
import { readSheet, makePlan, checkPlan, renderPlan } from './accept-csv.js';

let anonymousMode = localStorage.getItem('cfpninja_anonymous_review') === 'true';

export async function ProposalsView({ id }) {
    const main = document.getElementById('main-content');
    showLoading(main);

    try {
        const [event, proposalsResult] = await Promise.all([
            // (a page the site's team has taken down is still its organisers' to work with)
            API.getEvent(id).catch(() => API.getEventForOrganizer(id)),
            API.getEventProposals(id)
        ]);

        const proposals = proposalsResult.proposals || proposalsResult || [];
        renderProposalsView(main, event, proposals);
    } catch (error) {
        console.error('Error loading proposals:', error);
        showError(main, 'Failed to load proposals or you do not have permission.');
    }
}

function renderProposalsView(container, event, proposals) {
    const stats = calculateStats(proposals);

    container.innerHTML = `
        <div class="mb-4 d-flex justify-content-between align-items-center">
            <a href="/dashboard" class="text-decoration-none">&larr; Back to Dashboard</a>
            <div class="d-flex gap-2">
                <button class="btn btn-outline-success btn-sm" id="export-inperson">Export CSV (In-Person)</button>
                <button class="btn btn-outline-success btn-sm" id="export-online">Export CSV (Online)</button>
                <a href="/dashboard/events/${event.ID || event.id}" class="btn btn-outline-secondary btn-sm">Event Settings</a>
            </div>
        </div>

        <div class="d-flex justify-content-between align-items-start mb-4">
            <div>
                <h1 class="mb-2">Proposals</h1>
                <p class="text-muted mb-0">${escapeHtml(event.name)}</p>
            </div>
        </div>

        <div class="row mb-4">
            <div class="col-md-3">
                <div class="card text-center">
                    <div class="card-body py-3">
                        <div class="stat-value">${escapeHtml(String(stats.total))}</div>
                        <div class="stat-label">Total</div>
                    </div>
                </div>
            </div>
            <div class="col-md-3">
                <div class="card text-center">
                    <div class="card-body py-3">
                        <div class="stat-value stat-value-warning">${escapeHtml(String(stats.pending))}</div>
                        <div class="stat-label">Pending</div>
                    </div>
                </div>
            </div>
            <div class="col-md-3">
                <div class="card text-center">
                    <div class="card-body py-3">
                        <div class="stat-value stat-value-success">${escapeHtml(String(stats.accepted))}</div>
                        <div class="stat-label">Accepted</div>
                    </div>
                </div>
            </div>
            <div class="col-md-3">
                <div class="card text-center">
                    <div class="card-body py-3">
                        <div class="stat-value stat-value-error">${escapeHtml(String(stats.rejected))}</div>
                        <div class="stat-label">Rejected</div>
                    </div>
                </div>
            </div>
        </div>

        ${proposals.length > 1 ? renderTimelineChart(proposals) : ''}

        <div class="card mb-4">
            <div class="card-header">
                <div class="row align-items-center g-2">
                    <div class="col-md-3">
                        <input type="text" class="form-control form-control-sm" id="search-proposals" placeholder="Search proposals...">
                    </div>
                    <div class="col-md-2">
                        <select class="form-select form-select-sm" id="filter-status">
                            <option value="">All Statuses</option>
                            ${PROPOSAL_STATUSES.map(s => `<option value="${s.value}">${s.label}</option>`).join('')}
                        </select>
                    </div>
                    <div class="col-md-2">
                        <select class="form-select form-select-sm" id="filter-format">
                            <option value="">All Formats</option>
                            <option value="talk">Talk</option>
                            <option value="workshop">Workshop</option>
                            <option value="lightning">Lightning Talk</option>
                            <option value="keynote">Keynote</option>
                        </select>
                    </div>
                    ${!event.is_online ? `
                    <div class="col-md-3">
                        <select class="form-select form-select-sm" id="filter-tz" title="${event.timezone ? 'Filter by how local the speaker is to the event' : 'Set the event timezone (Manage Event) to compare speakers — buckets are Unknown until then'}">
                            <option value="">All Timezones</option>
                            <option value="local">Local (±3h)</option>
                            <option value="regional">Regional (3–6h)</option>
                            <option value="remote">Remote (&gt;6h)</option>
                            <option value="unknown">Unknown</option>
                        </select>
                    </div>` : ''}
                    <div class="col text-end d-flex align-items-center justify-content-end gap-2">
                        <span class="small text-muted" id="proposal-count"></span>
                        <div class="form-check form-switch mb-0">
                            <input class="form-check-input" type="checkbox" id="anonymous-mode" ${localStorage.getItem('cfpninja_anonymous_review') === 'true' ? 'checked' : ''}>
                            <label class="form-check-label small" for="anonymous-mode">Anonymous</label>
                        </div>
                        <button class="btn btn-outline-success btn-sm text-nowrap" id="accept-csv-btn" title="Upload your lineup (a CSV with the speakers' emails): you see who would be accepted and confirm">Accept speakers with .csv</button>
                        <input type="file" id="accept-csv-file" accept=".csv,text/csv" hidden>
                    </div>
                </div>
            </div>
            <div class="card-body p-0">
                <div id="proposals-list">
                    ${proposals.length > 0 ? renderProposalsList(proposals, event) : renderEmptyState()}
                </div>
            </div>
        </div>

        <!-- Proposal detail modal -->
        <div class="modal fade" id="proposal-modal" tabindex="-1" aria-labelledby="proposal-modal-label">
            <div class="modal-dialog modal-lg">
                <div class="modal-content" id="modal-content"></div>
            </div>
        </div>
    `;

    // Attach handlers
    attachHandlers(event, proposals);
}

function renderTimelineChart(proposals) {
    // Group proposals by day and build cumulative counts
    const dayCounts = {};
    proposals.forEach(p => {
        const d = (p.CreatedAt || p.created_at || '').slice(0, 10);
        if (d) dayCounts[d] = (dayCounts[d] || 0) + 1;
    });
    const sortedDays = Object.keys(dayCounts).sort();
    if (sortedDays.length === 0) return '';

    let cumulative = 0;
    const points = sortedDays.map(d => { cumulative += dayCounts[d]; return { day: d, count: cumulative }; });

    const svgW = 700, svgH = 200, padL = 45, padR = 15, padT = 15, padB = 35;
    const chartW = svgW - padL - padR, chartH = svgH - padT - padB;
    const maxCount = points[points.length - 1].count;
    const xStep = points.length > 1 ? chartW / (points.length - 1) : 0;

    const coords = points.map((p, i) => ({
        x: points.length === 1 ? padL + chartW / 2 : padL + i * xStep,
        y: padT + chartH - (maxCount > 0 ? (p.count / maxCount) * chartH : 0)
    }));

    const polyline = coords.map(c => `${c.x},${c.y}`).join(' ');
    const areaPath = `M${coords[0].x},${padT + chartH} ${coords.map(c => `L${c.x},${c.y}`).join(' ')} L${coords[coords.length - 1].x},${padT + chartH} Z`;

    // Y-axis labels (0, mid, max)
    const mid = Math.round(maxCount / 2);
    const yLabels = [
        { val: 0, y: padT + chartH },
        ...(maxCount > 1 ? [{ val: mid, y: padT + chartH - (mid / maxCount) * chartH }] : []),
        { val: maxCount, y: padT }
    ];

    // X-axis labels
    const fmt = d => { const parts = d.split('-'); return `${parts[1]}/${parts[2]}`; };
    const xLabels = [];
    if (points.length === 1) {
        xLabels.push({ label: fmt(sortedDays[0]), x: coords[0].x });
    } else {
        const midIdx = Math.floor(points.length / 2);
        xLabels.push({ label: fmt(sortedDays[0]), x: coords[0].x });
        if (midIdx > 0 && midIdx < points.length - 1) {
            xLabels.push({ label: fmt(sortedDays[midIdx]), x: coords[midIdx].x });
        }
        xLabels.push({ label: fmt(sortedDays[sortedDays.length - 1]), x: coords[coords.length - 1].x });
    }

    return `
        <div class="card mb-4">
            <div class="card-body py-3">
                <h6 class="mb-3">Submissions Over Time</h6>
                <div class="timeline-chart">
                    <svg viewBox="0 0 ${svgW} ${svgH}" preserveAspectRatio="xMidYMid meet">
                        <path d="${areaPath}" class="timeline-area"/>
                        <polyline points="${polyline}" class="timeline-line"/>
                        ${coords.map((c, i) => `<circle cx="${c.x}" cy="${c.y}" r="${points.length === 1 ? 5 : 3}" class="timeline-dot"><title>${escapeHtml(sortedDays[i])}: ${points[i].count}</title></circle>`).join('')}
                        ${yLabels.map(l => `<text x="${padL - 8}" y="${l.y + 4}" class="timeline-label-y">${l.val}</text>`).join('')}
                        ${xLabels.map(l => `<text x="${l.x}" y="${padT + chartH + 22}" class="timeline-label-x">${l.label}</text>`).join('')}
                        <line x1="${padL}" y1="${padT}" x2="${padL}" y2="${padT + chartH}" class="timeline-axis"/>
                        <line x1="${padL}" y1="${padT + chartH}" x2="${padL + chartW}" y2="${padT + chartH}" class="timeline-axis"/>
                    </svg>
                </div>
            </div>
        </div>
    `;
}

function renderProposalsList(proposals, event) {
    return `
        <div class="list-group list-group-flush">
            ${proposals.map(p => renderProposalItem(p, event)).join('')}
        </div>
    `;
}

function renderProposalItem(proposal, event) {
    const proposalId = proposal.ID || proposal.id;
    const status = proposal.status || 'submitted';
    const statusInfo = PROPOSAL_STATUSES.find(s => s.value === status) || PROPOSAL_STATUSES[0];
    const levelInfo = EXPERIENCE_LEVELS.find(l => l.value === proposal.level);
    const speakers = proposal.speakers || [];

    // Search index: title plus speaker names (only when not in anonymous review mode).
    // Used by filterProposals so that organizers can search by speaker as well.
    const searchParts = [proposal.title || ''];
    if (!anonymousMode) {
        speakers.forEach(s => { if (s.name) searchParts.push(s.name); });
    }
    const searchIndex = searchParts.join(' ').toLowerCase();

    // Timezone bucket: relies on the primary speaker's frozen timezone vs the event's.
    let tzBucketName = TZ_BUCKETS.UNKNOWN;
    if (event && !event.is_online && event.timezone) {
        const primary = speakers.find(s => s.primary) || speakers[0];
        const speakerTz = primary && primary.timezone;
        if (speakerTz) {
            const eventStart = event.start_date ? new Date(event.start_date) : new Date();
            tzBucketName = tzBucket(speakerTz, event.timezone, eventStart);
        }
    }

    return `
        <div class="list-group-item proposal-item" data-id="${proposalId}" data-status="${status}" data-format="${proposal.format}" data-tz-bucket="${tzBucketName}" data-search="${escapeAttr(searchIndex)}">
            <div class="d-flex justify-content-between align-items-start">
                <div class="flex-grow-1">
                    <h6 class="mb-1 proposal-title" role="button" data-id="${proposalId}">${escapeHtml(proposal.title)}</h6>
                    <p class="text-muted small mb-2">${escapeHtml(truncate((proposal.abstract || '').split('\n')[0], 150))}</p>
                    <div class="d-flex flex-wrap gap-2 align-items-center">
                        <span class="badge ${statusInfo.class}">${escapeHtml(statusInfo.label)}</span>
                        ${status === 'accepted' && proposal.status_changed_by ? `<span class="small text-muted accepted-by">Accepted by ${escapeHtml(proposal.status_changed_by)}</span>` : ''}
                        ${proposal.source === 'agent' ? '<span class="small text-muted">via AI assistant</span>' : proposal.source === 'cli' ? '<span class="small text-muted">via cfp command line</span>' : ''}
                        ${status === 'accepted' ? (proposal.attendance_confirmed
                            ? '<span class="badge bg-success">&#10003; Attendance Confirmed</span>'
                            : '<span class="badge bg-warning text-dark">&#9203; Awaiting Confirmation</span>'
                        ) : ''}
                        <span class="badge bg-light text-dark">${escapeHtml(proposal.format)}</span>
                        <span class="badge bg-light text-dark">${escapeHtml(String(proposal.duration))} min</span>
                        ${levelInfo ? `<span class="badge bg-light text-dark">${escapeHtml(levelInfo.label)}</span>` : ''}
                        ${proposal.created_at || proposal.CreatedAt ? `<span class="text-muted small">${escapeHtml(formatDate(proposal.created_at || proposal.CreatedAt))}</span>` : ''}
                    </div>
                    ${!anonymousMode && speakers.length > 0 ? `
                        <div class="text-muted small mt-1">by ${speakers.map(s => {
                            let display = s.linkedin
                                ? `<a href="${sanitizeUrl(s.linkedin)}" target="_blank" rel="noopener">${escapeHtml(s.name)}</a>`
                                : escapeHtml(s.name);
                            if (s.job_title && s.company) display += `, ${escapeHtml(s.job_title)} at ${escapeHtml(s.company)}`;
                            else if (s.job_title) display += `, ${escapeHtml(s.job_title)}`;
                            else if (s.company) display += ` at ${escapeHtml(s.company)}`;
                            return display;
                        }).join('; ')}</div>
                    ` : ''}
                </div>
                <div class="d-flex flex-column align-items-end gap-2">
                    ${renderRating(proposal.rating)}
                    <button class="btn btn-sm btn-primary view-proposal" data-id="${proposalId}">View</button>
                </div>
            </div>
        </div>
    `;
}

function renderRating(rating) {
    const stars = [];
    for (let i = 1; i <= 5; i++) {
        stars.push(`<span class="rating-star font-size-1 ${i <= (rating || 0) ? 'active' : ''}">★</span>`);
    }
    return `<div class="rating">${stars.join('')}</div>`;
}

function renderEmptyState() {
    return `
        <div class="empty-state">
            <p class="text-muted">No proposals yet.</p>
            <img src="/img/sherlock-toadmes.png" alt="No results" class="empty-state-img mt-3">
        </div>
    `;
}

function calculateStats(proposals) {
    return {
        total: proposals.length,
        pending: proposals.filter(p => (p.status || 'submitted') === 'submitted').length,
        accepted: proposals.filter(p => p.status === 'accepted').length,
        rejected: proposals.filter(p => p.status === 'rejected').length
    };
}

function updateStatsDisplay(proposals) {
    const stats = calculateStats(proposals);
    const statCards = document.querySelectorAll('.stat-value');
    if (statCards.length >= 4) {
        statCards[0].textContent = stats.total;
        statCards[1].textContent = stats.pending;
        statCards[2].textContent = stats.accepted;
        statCards[3].textContent = stats.rejected;
    }
}

function renderProposalModal(proposal) {
    const proposalId = proposal.ID || proposal.id;
    const status = proposal.status || 'submitted';
    const statusInfo = PROPOSAL_STATUSES.find(s => s.value === status) || PROPOSAL_STATUSES[0];
    const speakers = proposal.speakers || [];
    const customAnswers = proposal.custom_answers || {};

    return `
        <div class="modal-header">
            <h5 class="modal-title" id="proposal-modal-label">${escapeHtml(proposal.title)}</h5>
            <button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>
        </div>
        <div class="modal-body">
            <div class="mb-3">
                <span class="badge ${statusInfo.class} me-2">${escapeHtml(statusInfo.label)}</span>
                ${proposal.status === 'accepted' && proposal.status_changed_by ? `<span class="small text-muted me-2 accepted-by">Accepted by ${escapeHtml(proposal.status_changed_by)}</span>` : ''}
                ${proposal.source === 'agent' ? '<span class="small text-muted me-2">via AI assistant</span>' : proposal.source === 'cli' ? '<span class="small text-muted me-2">via cfp command line</span>' : ''}
                <span class="badge bg-light text-dark me-2">${escapeHtml(proposal.format)}</span>
                <span class="badge bg-light text-dark me-2">${escapeHtml(String(proposal.duration))} min</span>
                <span class="badge bg-light text-dark">${escapeHtml(proposal.level)}</span>
            </div>

            <h6>Update Status</h6>
            <div class="btn-group mb-4" role="group">
                ${PROPOSAL_STATUSES.map(s => `
                    <button type="button" class="btn btn-sm ${status === s.value ? s.class : 'btn-outline-secondary'} status-btn" data-status="${s.value}">
                        ${escapeHtml(s.label)}
                    </button>
                `).join('')}
            </div>

            <h6>Abstract</h6>
            <p class="mb-4" style="white-space:pre-wrap">${escapeHtml(proposal.abstract)}</p>

            ${proposal.notes ? `
                <h6>Speaker Notes (Private)</h6>
                <p class="mb-4 text-muted" style="white-space:pre-wrap">${escapeHtml(proposal.notes)}</p>
            ` : ''}

            <h6>Speakers</h6>
            <div class="mb-4">
                ${anonymousMode ? `
                    <p class="text-muted"><em>Speaker details hidden in anonymous review mode.</em></p>
                ` : speakers.map((s, si) => `
                    <div class="card mb-2">
                        <div class="card-body py-2 d-flex gap-3">
                            ${s.has_photo || s.photo ? `<img class="speaker-photo-thumb rounded" data-speaker-photo="${si}" alt="" ${s.photo ? `src="${escapeHtml(s.photo)}"` : ''}>` : ''}
                            <div>
                            <strong>${escapeHtml(s.name)}</strong>
                            <span class="text-muted">&lt;${escapeHtml(s.email)}&gt;</span>
                            ${s.job_title ? `<span class="text-muted ms-2">${escapeHtml(s.job_title)}</span>` : ''}
                            ${s.company ? `<span class="text-muted ms-2">at ${escapeHtml(s.company)}</span>` : ''}
                            ${s.bio ? `<p class="small text-muted mb-0 mt-1">${escapeHtml(s.bio)}</p>` : ''}
                            ${s.linkedin ? `<a href="${sanitizeUrl(s.linkedin)}" target="_blank" rel="noopener" class="small d-block mt-1">LinkedIn Profile</a>` : ''}
                            </div>
                        </div>
                    </div>
                `).join('')}
            </div>

            ${Object.keys(customAnswers).length > 0 ? `
                <h6>Additional Answers</h6>
                <dl class="mb-4">
                    ${Object.entries(customAnswers).map(([q, a]) => `
                        <dt>${escapeHtml(q)}</dt>
                        <dd>${escapeHtml(a)}</dd>
                    `).join('')}
                </dl>
            ` : ''}

            ${status === 'accepted' ? `
                <h6>Attendance</h6>
                <p class="mb-4">${proposal.attendance_confirmed
                    ? '<span class="badge bg-success">&#10003; Attendance Confirmed</span>'
                    : '<span class="badge bg-warning text-dark">&#9203; Awaiting Confirmation</span>'
                }</p>
            ` : ''}

            <h6>Rating</h6>
            <div class="rating mb-3" data-proposal-id="${proposalId}">
                ${[1, 2, 3, 4, 5].map(i => `
                    <span class="rating-star rate-btn ${i <= (proposal.rating || 0) ? 'active' : ''}" data-rating="${i}">★</span>
                `).join('')}
            </div>

            <h6>Update Status</h6>
            <div class="btn-group" role="group">
                ${PROPOSAL_STATUSES.map(s => `
                    <button type="button" class="btn btn-sm ${status === s.value ? s.class : 'btn-outline-secondary'} status-btn" data-status="${s.value}">
                        ${escapeHtml(s.label)}
                    </button>
                `).join('')}
            </div>
        </div>
        <div class="modal-footer">
            <button type="button" class="btn btn-secondary" data-bs-dismiss="modal">Close</button>
        </div>
    `;
}

function downloadCSV(eventId, format) {
    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 30000); // 30s timeout

    fetch(`/api/v0/events/${eventId}/proposals/export?format=${format}`, {
        signal: controller.signal
    })
    .then(resp => {
        clearTimeout(timeoutId);
        if (!resp.ok) throw new Error('Export failed');
        return resp.blob();
    })
    .then(blob => {
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `proposals-${format}.csv`;
        a.click();
        URL.revokeObjectURL(url);
    })
    .catch(() => {
        clearTimeout(timeoutId);
        toast.error('Failed to export CSV.');
    });
}

function attachHandlers(event, allProposals) {
    const searchInput = document.getElementById('search-proposals');
    const statusFilter = document.getElementById('filter-status');
    const formatFilter = document.getElementById('filter-format');
    const tzFilter = document.getElementById('filter-tz');
    const proposalsList = document.getElementById('proposals-list');
    const modal = document.getElementById('proposal-modal');
    const modalContent = document.getElementById('modal-content');

    const eventId = event.ID || event.id;

    // Export buttons
    document.getElementById('export-inperson')?.addEventListener('click', () => downloadCSV(eventId, 'in-person'));
    document.getElementById('export-online')?.addEventListener('click', () => downloadCSV(eventId, 'online'));

    // Anonymous mode toggle
    document.getElementById('anonymous-mode')?.addEventListener('change', (e) => {
        anonymousMode = e.target.checked;
        localStorage.setItem('cfpninja_anonymous_review', anonymousMode);
        // Re-render proposals list and reapply active filters
        proposalsList.innerHTML = allProposals.length > 0 ? renderProposalsList(allProposals, event) : renderEmptyState();
        filterProposals();
    });

    let currentProposal = null;

    // Accept speakers with a .csv (accept-csv.js): pick the file, see the
    // list, confirm. Only the listed proposals change.
    const csvInput = document.getElementById('accept-csv-file');
    document.getElementById('accept-csv-btn')?.addEventListener('click', () => {
        csvInput.value = '';
        csvInput.click();
    });
    csvInput?.addEventListener('change', async () => {
        const file = csvInput.files && csvInput.files[0];
        if (!file) return;
        let plan;
        try {
            plan = makePlan(readSheet(await file.text()), allProposals);
        } catch (error) {
            toast.error(error.message || 'Could not read the CSV.');
            return;
        }
        currentProposal = null;
        modalContent.innerHTML = renderPlan(plan, event, file.name);
        openModal();
        document.getElementById('accept-csv-go')?.addEventListener('click', async (e) => {
            if (checkPlan(plan)) return;
            const go = e.currentTarget;
            go.disabled = true;
            modalContent.querySelectorAll('[data-bs-dismiss="modal"]').forEach(b => { b.disabled = true; });
            const progress = document.getElementById('accept-csv-progress');
            let done = 0;
            const failed = [];
            for (const it of plan.accept) {
                const p = allProposals.find(x => (x.ID || x.id) === it.id);
                // Changed since the list was made (someone else, another tab): leave it.
                if (!p || (p.status || 'submitted') !== it.status) { failed.push(`#${it.id} changed meanwhile, skipped`); continue; }
                try {
                    await API.updateProposalStatus(it.id, 'accepted');
                    p.status = 'accepted';
                    p.status_changed_by = '';
                    done++;
                    const li = proposalsList.querySelector(`.proposal-item[data-id="${it.id}"]`);
                    if (li) {
                        li.dataset.status = 'accepted';
                        const badge = li.querySelector('.badge');
                        const st = PROPOSAL_STATUSES.find(x => x.value === 'accepted');
                        if (badge && st) { badge.className = `badge ${st.class}`; badge.textContent = st.label; }
                    }
                } catch (error) {
                    failed.push(`#${it.id} ${it.speakers}: ${error.message || 'failed'}`);
                }
                progress.textContent = `Accepted ${done} of ${plan.accept.length}...`;
            }
            updateStatsDisplay(allProposals);
            filterProposals();
            progress.innerHTML = `<b>Done: ${done} of ${plan.accept.length} accepted.</b>` +
                (failed.length ? `<div class="text-danger">${failed.map(f => escapeHtml(f)).join('<br>')}</div>` : '');
            go.remove();
            modalContent.querySelectorAll('[data-bs-dismiss="modal"]').forEach(b => { b.disabled = false; });
            if (failed.length) toast.error(`${failed.length} not accepted, see the list.`);
            else toast.success(`${done} speakers accepted.`);
        });
    });

    // Filter function
    const filterProposals = () => {
        const search = searchInput?.value?.toLowerCase() || '';
        const status = statusFilter?.value || '';
        const format = formatFilter?.value || '';
        const tz = tzFilter?.value || '';

        const items = proposalsList.querySelectorAll('.proposal-item');
        let visibleCount = 0;

        items.forEach(item => {
            const searchIndex = item.dataset.search || '';
            const itemStatus = item.dataset.status;
            const itemFormat = item.dataset.format;
            const itemTz = item.dataset.tzBucket;

            const matchesSearch = !search || searchIndex.includes(search);
            const matchesStatus = !status || itemStatus === status;
            const matchesFormat = !format || itemFormat === format;
            const matchesTz = !tz || itemTz === tz;

            const visible = matchesSearch && matchesStatus && matchesFormat && matchesTz;
            item.style.display = visible ? '' : 'none';
            if (visible) visibleCount++;
        });

        const countEl = document.getElementById('proposal-count');
        if (countEl) countEl.textContent = `${visibleCount} proposals`;
    };

    // Debounce search input to avoid excessive DOM reflows on every keystroke
    let searchDebounceTimer = null;
    searchInput?.addEventListener('input', () => {
        clearTimeout(searchDebounceTimer);
        searchDebounceTimer = setTimeout(filterProposals, 150);
    });
    statusFilter?.addEventListener('change', filterProposals);
    formatFilter?.addEventListener('change', filterProposals);
    tzFilter?.addEventListener('change', filterProposals);

    // View proposal
    proposalsList?.addEventListener('click', async (e) => {
        const viewBtn = e.target.closest('.view-proposal') || e.target.closest('.proposal-title');
        if (!viewBtn) return;

        const proposalId = +viewBtn.dataset.id;
        const proposal = allProposals.find(p => (p.ID || p.id) === proposalId);
        if (!proposal) return;

        currentProposal = proposal;
        modalContent.innerHTML = renderProposalModal(proposal);
        openModal();

        // Lists carry has_photo, not the photos: fetch this proposal's photos.
        if ((proposal.speakers || []).some(s => s.has_photo)) {
            API.getProposal(proposalId).then(full => {
                (full.speakers || []).forEach((s, i) => {
                    const img = modalContent.querySelector(`[data-speaker-photo="${i}"]`);
                    if (img && s.photo && s.photo.startsWith('data:image/jpeg;base64,')) img.src = s.photo;
                });
            }).catch(() => {});
        }
    });

    function openModal() {
        // Simple modal show (without Bootstrap JS)
        modal.style.display = 'block';
        modal.classList.add('show');
        modal.setAttribute('role', 'dialog');
        modal.setAttribute('aria-modal', 'true');
        document.body.classList.add('modal-open');
        // Remove any stale backdrops before creating a new one
        document.querySelectorAll('.modal-backdrop').forEach(el => el.remove());
        const backdrop = document.createElement('div');
        backdrop.className = 'modal-backdrop fade show';
        document.getElementById('app').appendChild(backdrop);

        // Focus first interactive element inside the modal, or the modal itself
        const focusTarget = modal.querySelector('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])');
        (focusTarget || modal).focus();

        // Escape key handler — remove any stale handler before adding a new one
        if (modal._escHandler) {
            document.removeEventListener('keydown', modal._escHandler);
        }
        modal._escHandler = (e) => {
            if (e.key === 'Escape') closeModal();
        };
        document.addEventListener('keydown', modal._escHandler);
    }

    // Close modal
    modal?.addEventListener('click', (e) => {
        if (e.target === modal || e.target.closest('[data-bs-dismiss="modal"]')) {
            closeModal();
        }
    });

    function closeModal() {
        modal.style.display = 'none';
        modal.classList.remove('show');
        modal.removeAttribute('aria-modal');
        document.body.classList.remove('modal-open');
        // Remove backdrop
        const backdrop = document.querySelector('.modal-backdrop');
        if (backdrop) {
            backdrop.remove();
        }
        // Clean up Escape key handler
        if (modal._escHandler) {
            document.removeEventListener('keydown', modal._escHandler);
            delete modal._escHandler;
        }
    }

    // Use event delegation on modalContent to avoid re-attaching handlers
    modalContent?.addEventListener('click', async (e) => {
        // Rating
        const rateBtn = e.target.closest('.rate-btn');
        if (rateBtn && currentProposal) {
            const rating = parseInt(rateBtn.dataset.rating);
            const proposalId = currentProposal.ID || currentProposal.id;
            try {
                await API.rateProposal(proposalId, rating);
                currentProposal.rating = rating;
                toast.success('Rating saved.');
                // Update stars
                modalContent.querySelectorAll('.rate-btn').forEach((s, i) => {
                    s.classList.toggle('active', i < rating);
                });
                // Update in list - use DOM parsing instead of regex for safety
                const listItem = proposalsList.querySelector(`[data-id="${proposalId}"]`);
                if (listItem) {
                    const ratingDiv = listItem.querySelector('.rating');
                    if (ratingDiv) {
                        const tempDiv = document.createElement('div');
                        tempDiv.innerHTML = renderRating(rating);
                        const ratingContent = tempDiv.querySelector('.rating');
                        ratingDiv.innerHTML = ratingContent ? ratingContent.innerHTML : '';
                    }
                }
            } catch (error) {
                toast.error('Failed to save rating.');
            }
            return;
        }

        // Status update
        const statusBtn = e.target.closest('.status-btn');
        if (statusBtn && currentProposal) {
            const status = statusBtn.dataset.status;
            const proposalId = currentProposal.ID || currentProposal.id;
            try {
                await API.updateProposalStatus(proposalId, status);
                currentProposal.status = status;
                currentProposal.status_changed_by = '';   // you changed it now: no "Accepted by"

                // Update the proposal in allProposals array
                const proposalIndex = allProposals.findIndex(p => (p.ID || p.id) === proposalId);
                if (proposalIndex !== -1) {
                    allProposals[proposalIndex].status = status;
                    allProposals[proposalIndex].status_changed_by = '';
                }
                modalContent.querySelectorAll('.accepted-by').forEach(el => el.remove());

                toast.success('Status updated.');
                // Update buttons
                modalContent.querySelectorAll('.status-btn').forEach(b => {
                    const s = PROPOSAL_STATUSES.find(ps => ps.value === b.dataset.status);
                    b.className = `btn btn-sm ${currentProposal.status === b.dataset.status ? s?.class : 'btn-outline-secondary'} status-btn`;
                });
                // Update badge
                const newStatus = PROPOSAL_STATUSES.find(s => s.value === status);
                const badge = modalContent.querySelector('.badge');
                if (badge && newStatus) {
                    badge.className = `badge ${newStatus.class} me-2`;
                    badge.textContent = newStatus.label;
                }
                // Update in list
                const listItem = proposalsList.querySelector(`[data-id="${proposalId}"]`);
                if (listItem) {
                    listItem.dataset.status = status;
                    const listBadge = listItem.querySelector('.badge');
                    if (listBadge && newStatus) {
                        listBadge.className = `badge ${newStatus.class}`;
                        listBadge.textContent = newStatus.label;
                    }
                    listItem.querySelectorAll('.accepted-by').forEach(el => el.remove());
                }
                // Update stats display
                updateStatsDisplay(allProposals);
            } catch (error) {
                toast.error('Failed to update status.');
            }
        }
    });
}
