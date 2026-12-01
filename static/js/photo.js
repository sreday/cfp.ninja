// Speaker photos (since 2026-11-30): every speaker on a new proposal needs a
// real photo. The browser does the work: the speaker frames their face and
// shoulders in a square, and the picture is cut from the full-size original,
// then shrunk to at most 1000x1000 and saved as a small JPEG data URL (the
// re-encode also drops EXIF/GPS). Cropping first matters: a zoomed-out photo
// shrunk whole would leave the face tiny, and the event headshot made from it
// would stop looking like the person.
//
// renderPhotoField(id, photo) -> HTML; attachPhotoField(id, {onChange}) wires
// it; getPhotoValue(id) reads the current data URL ("" when none).

import { escapeAttr } from './utils.js';

const OUT_MAX = 1000;      // longest side of the saved photo
const MIN_SIDE = 400;      // smallest acceptable crop, in original pixels
const MAX_BYTES = 190000;  // the server takes up to 200 KB
const VIEW = 300;          // the crop frame on screen, CSS pixels

export function renderPhotoField(id, photo, { label = 'Photo', required = true } = {}) {
    const has = !!photo;
    return `
        <div class="mb-3 speaker-photo-field" data-photo-field="${escapeAttr(id)}">
            <label class="form-label">${label} ${required ? '<span class="text-danger">*</span>' : ''}</label>
            <div class="d-flex align-items-center gap-3">
                <img class="speaker-photo-thumb rounded" alt="" ${has ? `src="${escapeAttr(photo)}"` : 'hidden'}>
                <div>
                    <input type="file" accept="image/*" class="form-control form-control-sm" data-photo-input>
                    <input type="hidden" data-photo-value value="${escapeAttr(photo || '')}">
                    <div class="form-text">A real, recent photo of you: face and shoulders, good light. We turn it into your event headshot with AI tools (see <a href="/terms" target="_blank" rel="noopener">Terms</a>).</div>
                    <div class="text-danger small" data-photo-error hidden></div>
                </div>
            </div>
            <div class="speaker-photo-crop mt-2" data-photo-crop hidden>
                <div class="speaker-photo-frame">
                    <canvas width="${VIEW}" height="${VIEW}" data-photo-canvas></canvas>
                    <div class="speaker-photo-guide"></div>
                </div>
                <div class="small text-muted mt-1">Drag to move. Face and shoulders in the frame.</div>
                <input type="range" class="form-range mt-1 speaker-photo-zoom" min="1" max="6" step="0.01" value="1" data-photo-zoom aria-label="Zoom">
                <div class="d-flex gap-2 mt-1">
                    <button type="button" class="btn btn-sm btn-primary" data-photo-use>Use this photo</button>
                    <button type="button" class="btn btn-sm btn-outline-secondary" data-photo-cancel>Cancel</button>
                </div>
            </div>
        </div>`;
}

export function getPhotoValue(id) {
    const el = document.querySelector(`[data-photo-field="${CSS.escape(id)}"] [data-photo-value]`);
    return el ? el.value : '';
}

export function setPhotoValue(id, photo) {
    const field = document.querySelector(`[data-photo-field="${CSS.escape(id)}"]`);
    if (!field) return;
    field.querySelector('[data-photo-value]').value = photo || '';
    const thumb = field.querySelector('.speaker-photo-thumb');
    if (photo) { thumb.src = photo; thumb.hidden = false; } else { thumb.removeAttribute('src'); thumb.hidden = true; }
}

export function attachPhotoField(id, { onChange } = {}) {
    const field = document.querySelector(`[data-photo-field="${CSS.escape(id)}"]`);
    if (!field || field.dataset.wired) return;
    field.dataset.wired = '1';
    const input = field.querySelector('[data-photo-input]');
    const crop = field.querySelector('[data-photo-crop]');
    const canvas = field.querySelector('[data-photo-canvas]');
    const zoomEl = field.querySelector('[data-photo-zoom]');
    const errEl = field.querySelector('[data-photo-error]');
    const ctx = canvas.getContext('2d');
    const dpr = window.devicePixelRatio || 1;
    canvas.width = VIEW * dpr; canvas.height = VIEW * dpr;
    canvas.style.width = VIEW + 'px'; canvas.style.height = VIEW + 'px';

    let img = null;
    // The crop square in original pixels: centre (cx, cy) and side.
    let cx = 0, cy = 0, side = 0, base = 0;

    const say = (msg) => { errEl.textContent = msg || ''; errEl.hidden = !msg; };

    const clamp = () => {
        side = Math.min(side, img.naturalWidth, img.naturalHeight);
        cx = Math.min(Math.max(cx, side / 2), img.naturalWidth - side / 2);
        cy = Math.min(Math.max(cy, side / 2), img.naturalHeight - side / 2);
    };
    const draw = () => {
        clamp();
        ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
        ctx.fillStyle = '#000'; ctx.fillRect(0, 0, VIEW, VIEW);
        ctx.drawImage(img, cx - side / 2, cy - side / 2, side, side, 0, 0, VIEW, VIEW);
    };

    input.addEventListener('change', async () => {
        say('');
        const file = input.files && input.files[0];
        if (!file) return;
        try {
            img = await loadImage(file);
        } catch {
            say('That file could not be read as a picture. Please use a JPEG or PNG photo.');
            return;
        }
        if (Math.min(img.naturalWidth, img.naturalHeight) < MIN_SIDE) {
            say(`This photo is too small (at least ${MIN_SIDE}x${MIN_SIDE} pixels).`);
            return;
        }
        base = Math.min(img.naturalWidth, img.naturalHeight);
        side = base; cx = img.naturalWidth / 2; cy = side / 2; // top-centre square
        await autoPlace(img).then(box => {
            if (!box) return;
            // The bust: the face box widened ~2.4x, head in the upper third.
            side = Math.max(MIN_SIDE, Math.min(base, box.width * 2.4));
            cx = box.x + box.width / 2;
            cy = box.y + box.height / 2 + side * 0.17;
        }).catch(() => {});
        zoomEl.max = String(Math.max(1, base / MIN_SIDE));
        zoomEl.value = String(base / side);
        crop.hidden = false;
        draw();
    });

    zoomEl.addEventListener('input', () => {
        if (!img) return;
        side = base / parseFloat(zoomEl.value);
        draw();
    });

    let drag = null;
    canvas.addEventListener('pointerdown', (e) => {
        if (!img) return;
        drag = { x: e.clientX, y: e.clientY, cx, cy };
        canvas.setPointerCapture(e.pointerId);
    });
    canvas.addEventListener('pointermove', (e) => {
        if (!drag) return;
        const k = side / VIEW;
        cx = drag.cx - (e.clientX - drag.x) * k;
        cy = drag.cy - (e.clientY - drag.y) * k;
        draw();
    });
    canvas.addEventListener('pointerup', () => { drag = null; });
    canvas.addEventListener('pointercancel', () => { drag = null; });

    field.querySelector('[data-photo-cancel]').addEventListener('click', () => {
        crop.hidden = true; input.value = ''; img = null; say('');
    });

    field.querySelector('[data-photo-use]').addEventListener('click', () => {
        if (!img) return;
        clamp();
        if (side < MIN_SIDE) {
            say(`Zoomed in too far: the frame needs at least ${MIN_SIDE}x${MIN_SIDE} pixels of the photo.`);
            return;
        }
        // Biggest first; a very detailed photo steps down in quality, then size.
        let url = '';
        let flat = null;
        for (const max of [OUT_MAX, 800]) {
            const out = Math.min(max, Math.round(side));
            const c = document.createElement('canvas');
            c.width = out; c.height = out;
            const cctx = c.getContext('2d');
            cctx.imageSmoothingQuality = 'high';
            cctx.drawImage(img, cx - side / 2, cy - side / 2, side, side, 0, 0, out, out);
            if (flat === null) flat = looksFlat(c);
            if (flat) break;
            for (const q of [0.82, 0.72, 0.62, 0.52]) {
                url = c.toDataURL('image/jpeg', q);
                if (dataURLBytes(url) <= MAX_BYTES) break;
            }
            if (dataURLBytes(url) <= MAX_BYTES) break;
        }
        if (flat) {
            say('This does not look like a photo of a person (a logo, text or drawing?). Please use a real photo of yourself.');
            return;
        }
        if (dataURLBytes(url) > MAX_BYTES) {
            say('This photo is too detailed to save small enough. Please try another one.');
            return;
        }
        setPhotoValue(id, url);
        crop.hidden = true; input.value = ''; img = null; say('');
        if (onChange) onChange(url);
    });
}

// loadImage reads the file as a data URL (the page's CSP allows data: images,
// not blob: ones).
function loadImage(file) {
    return new Promise((resolve, reject) => {
        const reader = new FileReader();
        reader.onerror = () => reject(new Error('read'));
        reader.onload = () => {
            const im = new Image();
            im.onload = () => resolve(im);
            im.onerror = () => reject(new Error('decode'));
            im.src = reader.result;
        };
        reader.readAsDataURL(file);
    });
}

// autoPlace: the biggest face, where the browser has a built-in face
// detector (Chrome on some systems). Elsewhere null: the frame starts
// top-centre and the speaker moves it.
async function autoPlace(im) {
    if (!('FaceDetector' in window)) return null;
    const faces = await new window.FaceDetector({ fastMode: true, maxDetectedFaces: 3 }).detect(im);
    if (!faces || !faces.length) return null;
    return faces.map(f => f.boundingBox).sort((a, b) => b.width * b.height - a.width * a.height)[0];
}

// looksFlat ("not a person"): the same cheap signs the server checks
// (pkg/api/photo.go notAPerson). The backdrop (the colour along the border)
// is set aside, so a plain studio or edited background is fine; what stands
// in front of it must look like a photo of someone: enough content, many
// colours, no big areas of exactly one colour, and in a colour picture some
// skin-coloured pixels. Logos, text, emoji and flat drawings fail.
function looksFlat(src) {
    const n = 96;
    const c = document.createElement('canvas');
    c.width = n; c.height = n;
    const x = c.getContext('2d');
    x.drawImage(src, 0, 0, n, n);
    const d = x.getImageData(0, 0, n, n).data;
    const px = (i) => [d[i * 4], d[i * 4 + 1], d[i * 4 + 2]];
    const border = [[], [], []];
    for (let i = 0; i < n; i++) {
        for (const k of [i, (n - 1) * n + i, i * n, i * n + n - 1]) {
            const p = px(k);
            for (let ch = 0; ch < 3; ch++) border[ch].push(p[ch]);
        }
    }
    const bg = border.map(a => a.sort((u, v) => u - v)[a.length >> 1]);
    const near = (p) => Math.abs(p[0] - bg[0]) + Math.abs(p[1] - bg[1]) + Math.abs(p[2] - bg[2]) < 36;
    const colours = new Set(), greys = new Set();
    let content = 0, same = 0, chroma = 0, skin = 0;
    for (let y = 0; y < n; y++) {
        for (let xx = 0; xx < n; xx++) {
            const i = y * n + xx, p = px(i);
            if (near(p)) continue;
            content++;
            colours.add(((p[0] >> 3) << 10) | ((p[1] >> 3) << 5) | (p[2] >> 3));
            greys.add(Math.floor((p[0] + p[1] + p[2]) / 12));
            if (xx > 0) {
                const q = px(i - 1);
                if (!near(q) && q[0] === p[0] && q[1] === p[1] && q[2] === p[2]) same++;
            }
            if (Math.abs(p[0] - p[1]) > 12 || Math.abs(p[1] - p[2]) > 12 || Math.abs(p[0] - p[2]) > 12) chroma++;
            const cb = 128 - 0.168736 * p[0] - 0.331264 * p[1] + 0.5 * p[2];
            const cr = 128 + 0.5 * p[0] - 0.418688 * p[1] - 0.081312 * p[2];
            if (cb >= 77 && cb <= 127 && cr >= 133 && cr <= 173) skin++;
        }
    }
    if (content / (n * n) < 0.10) return true;
    const ch = chroma / content;
    if (colours.size < 150 || (ch > 0.10 && colours.size < 300)) return true;
    if (same / content > 0.3) return true;
    if (ch > 0.10 && skin / content < 0.025) return true;
    if (ch <= 0.10 && greys.size < 24) return true;
    return false;
}

function dataURLBytes(url) {
    const b64 = url.slice(url.indexOf(',') + 1);
    return Math.floor(b64.length * 3 / 4);
}
