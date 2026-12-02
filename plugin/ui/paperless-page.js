// @ts-nocheck -- plain browser JS served as-is by the core
// paperless-page: the Paperless-ngx servers of this system (list, remove) and,
// inside the "Gerät hinzufügen" dialog, the fields that add one
// (paperless-add-page). The plugin validates again and stays authoritative.
// DOM is built with createElement/textContent only.
const PLUGIN_ID = 'paperless';
const REFRESH_MS = 10000;

// --- texts ---------------------------------------------------------------------
// Inside the sandbox frame of market plugins the page has an opaque origin: it
// cannot fetch /api and cannot submit forms. Texts therefore come from
// window.smarthome.t (the bridge knows the plugin's translations); only
// outside the sandbox the config-schema endpoint is the fallback.

let texts = {};

async function loadTexts() {
  if (window.origin === 'null') return; // sandboxed: no fetch of /api possible
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const tr = (await res.json()).translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

/** The text for key, or undefined if neither the bridge nor the fallback knows it. */
function lookup(key) {
  const t = window.smarthome && window.smarthome.t;
  if (typeof t === 'function') {
    const v = t(key);
    if (typeof v === 'string' && v !== '' && v !== key) return v;
  }
  return texts[key];
}

function tr(key, params) {
  let msg = lookup(key);
  if (msg === undefined) msg = key;
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_duplicate" -> "duplicate"). */
function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

/** Plain-language text for an error code of the plugin. */
function codeText(code) {
  const known = code ? lookup(`paperless.err.${code}`) : undefined;
  return known !== undefined ? known : code;
}

function errorText(e) {
  const known = codeText(errorCode(e));
  if (known) return known;
  return e && e.message ? e.message : String(e);
}

// --- validation (the Go side checks again) --------------------------------------

/** Error text per field name for the form values (empty object: valid). */
export function validate(v) {
  const errors = {};
  const url = v.url.trim();
  if (url === '' || /\s/.test(url) || !/^(https?:\/\/)?[^\/\s?#@]+(\/[^\s?#]*)?$/i.test(url)) errors.url = tr('paperless.val.url');
  if (v.auth === 'token') {
    if (v.token.trim() === '') errors.token = tr('paperless.val.token');
  } else {
    if (v.username.trim() === '') errors.username = tr('paperless.val.username');
    if (v.password === '') errors.password = tr('paperless.val.password');
  }
  const name = v.name.trim();
  if ([...name].length > 64) errors.name = tr('paperless.val.name_long');
  else if (/[\u0000-\u001f\u007f-\u009f]/.test(name)) errors.name = tr('paperless.val.name_control');
  return errors;
}

// --- DOM -----------------------------------------------------------------------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

function button(label, onClick, className = '') {
  const b = el('button', { type: 'button', textContent: label, className });
  b.addEventListener('click', onClick);
  return b;
}

const style = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 1rem 0 .5rem; font-size: 1rem; }

  section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  td.actions { display: flex; gap: .5rem; align-items: center; }
  details { margin-block: .75rem; }
  summary { cursor: pointer; font-weight: 600; margin-bottom: .5rem; }
  label.field { display: grid; gap: .35rem; margin-block: .6rem; max-width: 28rem; }
  /* Same look as the app's controls: the theme tokens reach into the shadow DOM. */
  input, select {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); min-height: var(--control-height, 2.5rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit); max-width: 100%;
  }
  input[aria-invalid="true"] { border-color: var(--color-problem, #c00); }
  input:focus-visible, select:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-text, #000) 30%, var(--color-border, #8884)); }
  button:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 2px; }
  button:disabled { opacity: .55; cursor: default; }
  button.primary, button.danger { min-height: var(--control-height, 2.5rem); padding-inline: var(--space-4, 1rem); border-color: transparent; }
  button.primary { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); }
  button.danger { background: var(--color-problem, #c0392b); color: #fff; }
`;

/** Servers sorted by name (case-insensitive, natural numbers), then address. */
function sortedByName(list) {
  const collator = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true });
  return [...list].sort((a, b) => collator.compare(a.name, b.name) || collator.compare(a.url, b.url));
}

function messageNodes(message) {
  if (!message) return [];
  return [el('p', { className: message.kind, role: message.kind === 'error' ? 'alert' : 'status', textContent: message.text })];
}

const fmt = (n) => (n === null || n === undefined ? '–' : new Intl.NumberFormat().format(n));

class PaperlessPage extends HTMLElement {
  data = null; // {instances}
  message = null; // {kind: 'error' | 'ok', text}
  confirmId = null; // server waiting for the removal confirmation

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
    this.timer = setInterval(() => this.refresh(true), REFRESH_MS);
  }

  disconnectedCallback() {
    clearInterval(this.timer);
  }

  async refresh(quiet = false) {
    try {
      this.data = await call('list');
      if (!quiet) this.message = this.message && this.message.kind === 'ok' ? this.message : null;
    } catch (e) {
      if (!quiet) this.message = { kind: 'error', text: `${tr('paperless.ui.error')}: ${errorText(e)}` };
    }
    this.render();
  }

  render() {
    const parts = [el('style', { textContent: style }), ...messageNodes(this.message)];
    if (this.data) parts.push(this.table(sortedByName(this.data.instances)));
    parts.push(el('p', {}, button(tr('paperless.ui.refresh'), () => this.refresh())));
    this.shadowRoot.replaceChildren(...parts);
  }

  table(list) {
    if (list.length === 0) return el('p', { className: 'meta', textContent: tr('paperless.ui.empty') });
    const th = (k) => el('th', { textContent: tr(k) });
    const rows = list.map((c) => {
      const status = c.error ? el('td', { className: 'error', textContent: codeText(c.error) })
        : el('td', { textContent: tr(c.known ? 'paperless.ui.status.ok' : 'paperless.ui.status.unknown') });
      return el('tr', {}, el('td', { textContent: c.name }), el('td', { textContent: c.url }), el('td', { textContent: c.version || '–' }),
        el('td', { textContent: fmt(c.documents) }), el('td', { textContent: fmt(c.inbox) }), status,
        el('td', { className: 'actions' }, ...this.actionsOf(c)));
    });
    return el('div', { className: 'table-wrap' }, el('table', {},
      el('thead', {}, el('tr', {}, th('paperless.ui.col.name'), th('paperless.ui.col.url'), th('paperless.ui.col.version'),
        th('paperless.ui.col.documents'), th('paperless.ui.col.inbox'), th('paperless.ui.col.status'), el('th'))),
      el('tbody', {}, ...rows)));
  }

  actionsOf(c) {
    if (this.confirmId === c.id) {
      return [el('span', { textContent: tr('paperless.ui.remove_confirm', { name: c.name }) }),
        button(tr('paperless.ui.remove_yes'), () => this.remove(c), 'danger'),
        button(tr('paperless.ui.remove_no'), () => { this.confirmId = null; this.render(); })];
    }
    return [button(tr('paperless.ui.remove'), () => { this.confirmId = c.id; this.render(); })];
  }

  async remove(c) {
    this.confirmId = null;
    this.message = null;
    try {
      await call('remove', { id: c.id });
      this.message = { kind: 'ok', text: tr('paperless.ui.removed', { name: c.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    await this.refresh(true);
  }
}

if (!customElements.get('paperless-page')) customElements.define('paperless-page', PaperlessPage);

const isHttp = (u) => /^\s*http:\/\//i.test(u);

const emptyValues = () => ({ url: '', auth: 'token', token: '', username: '', password: '', name: '' });

/**
 * The "Gerät hinzufügen" dialog: address and token (or user name and
 * password). No <form>: the sandbox frame does not allow submitting, so the
 * button and Enter call submit() directly.
 */
class PaperlessAddPage extends HTMLElement {
  values = emptyValues();
  shown = {}; // errors shown (after the first change of a field or a click)
  busy = false;
  message = null;
  detailsOpen = false;
  httpOffer = false; // https is unreachable, plain http waits for the user's confirmation
  allowHttp = false;

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    this.render();
  }

  field(name, labelKey, props = {}) {
    const id = `f-${name}`;
    const input = el('input', { id, type: 'text', value: this.values[name], autocomplete: 'off', spellcheck: false, ...props });
    input.disabled = this.busy;
    const err = this.shown[name];
    if (err) input.setAttribute('aria-invalid', 'true');
    const kids = [el('span', { className: 'meta', textContent: tr(labelKey) }), input];
    if (err) kids.push(el('span', { className: 'error', role: 'alert', textContent: err }));
    input.addEventListener('input', () => {
      this.values[name] = input.value;
      if (name === 'url') {
        this.httpOffer = false;
        this.allowHttp = false;
        if (this.warn) this.warn.hidden = !isHttp(input.value);
      }
      // Live: update this field's message without rebuilding (keeps the focus).
      const msg = validate(this.values)[name];
      this.shown[name] = msg;
      if (msg) input.setAttribute('aria-invalid', 'true');
      else input.removeAttribute('aria-invalid');
      let note = input.parentNode.querySelector('.error');
      if (msg) {
        if (!note) { note = el('span', { className: 'error', role: 'alert' }); input.parentNode.append(note); }
        note.textContent = msg;
      } else if (note) note.remove();
    });
    input.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); this.submit(); }
    });
    return el('label', { className: 'field', htmlFor: id }, ...kids);
  }

  authSelect() {
    const select = el('select', { id: 'f-auth' },
      el('option', { value: 'token', textContent: tr('paperless.add.auth_token'), selected: this.values.auth === 'token' }),
      el('option', { value: 'login', textContent: tr('paperless.add.auth_login'), selected: this.values.auth === 'login' }));
    select.disabled = this.busy;
    select.addEventListener('change', () => {
      this.values.auth = select.value;
      this.shown = {};
      this.render();
    });
    return el('label', { className: 'field', htmlFor: 'f-auth' }, el('span', { className: 'meta', textContent: tr('paperless.add.auth') }), select);
  }

  render() {
    const auth = this.values.auth === 'token'
      ? [this.field('token', 'paperless.add.token', { type: 'password' })]
      : [this.field('username', 'paperless.add.username', { autocomplete: 'username' }),
        this.field('password', 'paperless.add.password', { type: 'password', autocomplete: 'off' })];
    const details = el('details', { open: this.detailsOpen },
      el('summary', { textContent: tr('paperless.add.more') }),
      this.field('name', 'paperless.add.name', { maxLength: 200 }));
    details.addEventListener('toggle', () => { this.detailsOpen = details.open; });
    const submit = button(tr(this.busy ? 'paperless.add.busy' : 'paperless.add.submit'), () => this.submit(), 'primary');
    submit.disabled = this.busy;
    this.warn = el('p', { className: 'notice', role: 'status', textContent: tr('paperless.add.http_warning'), hidden: !isHttp(this.values.url) });
    const offer = this.httpOffer ? [el('p', { className: 'row' }, button(tr('paperless.add.http_confirm'), () => { this.allowHttp = true; this.submit(); }, 'danger'))] : [];
    this.shadowRoot.replaceChildren(el('style', { textContent: style }), ...messageNodes(this.message), ...offer,
      el('p', { className: 'meta', textContent: tr('paperless.add.intro') }), this.warn,
      this.field('url', 'paperless.add.url', { placeholder: 'http://192.168.1.10:8000', inputMode: 'url' }),
      this.authSelect(), ...auth, details, el('div', { className: 'row' }, submit));
  }

  async submit() {
    if (this.busy) return;
    this.message = null;
    this.shown = validate(this.values);
    if (Object.keys(this.shown).length > 0) {
      if (this.shown.name) this.detailsOpen = true;
      this.message = { kind: 'error', text: tr('paperless.add.fix') };
      this.render();
      return;
    }
    this.busy = true;
    this.render();
    const v = this.values;
    const payload = { url: v.url.trim(), name: v.name.trim() };
    if (this.allowHttp) payload.allow_http = true;
    if (v.auth === 'token') payload.token = v.token.trim();
    else { payload.username = v.username.trim(); payload.password = v.password; }
    try {
      const added = await call('add', payload);
      this.message = { kind: 'ok', text: tr('paperless.add.success', { name: added.name, url: added.url }) };
      this.values = { ...emptyValues(), auth: v.auth };
      this.shown = {};
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
      this.httpOffer = errorCode(e) === 'http_only';
      // Nothing was sent yet on http_only; after any other failed try never keep the password around.
      if (!this.httpOffer) this.values.password = '';
    }
    this.allowHttp = false;
    this.busy = false;
    this.render();
  }
}

if (!customElements.get('paperless-add-page')) customElements.define('paperless-add-page', PaperlessAddPage);
