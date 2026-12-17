// Search and filter controls: the search box, the Filters panel and the
// button that clears both.
//
// The Filters panel narrows by type, status (with a "closed within" window),
// Ongoing / Project (the tasks of the parents picked, any number of them),
// owner, assignee, blocked and end date. A set of filters worth going back
// to is saved as a bookmark (bookmarks.js); the Active, Backlog and Ideas
// buttons that used to stand beside the panel are gone, and their criteria
// (filters.js PRESETS) remain only as what a user starts with (Active) and
// behind the old #/active, #/backlog and #/ideas addresses.
//
// renderSearch(slot, ctx) renders controls into the toolbar slot and returns
// a function (groups) => groups that applies the current search/filter.
// It must call ctx.rerender() whenever the criteria change. The "N items
// match" count is drawn into ctx.countSlot, which the page puts beside the
// effort total.
//
// The page rebuilds the toolbar (and so calls renderSearch again) on every
// render, and keeps using the filter function returned by the FIRST call.
// All criteria therefore live in module-level state, never in the DOM, and
// the returned function reads that live state. Because every change triggers
// a full re-render that recreates the controls, focus and caret position are
// saved before each rerender and restored into the freshly mounted controls.
// (The Ongoing / Project picker is the exception: one button for the life of
// the page, moved into each new panel, so that its open list stays where it
// is while boxes in it are ticked.)
//
// Persistence: the criteria (everything but the search text) are saved as
// the "filters" preference (prefs.js) whenever they change, and app.js calls
// restoreFilters() after loading an account's preferences, so the filter
// settings survive a reload and follow the account.
//
// Semantics: an item matches on its own fields (the status filter never
// excludes Ongoing rows, which have no status; `recentDays` also admits items
// closed within that many days). The starting filters' window is not a number
// of its own but the closed_days setting (`recentAuto`), so it follows the
// setting when that changes; a number typed into the Filters panel is the
// user's own, unless it is the setting's value. With parents picked, a task
// matches only under one of them, and an Ongoing or Project only when it is
// one of them (a picked parent that no longer exists picks nothing; when
// none of them exists the filter is off). A parent row is shown if it matches itself
// or any of its tasks match, and only matching tasks are shown;
// `hideEmptyParents` additionally drops parents with no matching tasks. With
// nothing active the groups pass through unchanged, but for the retention
// rule (filters.js isRetained), which holds whatever the filters are: while
// History is off a done or cancelled item closed more than closed_days ago
// matches nothing, so a "closed within" window longer than that narrows
// nothing further, and a shorter one narrows (with History on it applies as
// typed). A parent the rule hides still shows above tasks of its that are
// shown, as a parent that does not match the filters does.
//
// Bookmarks (bookmarks.js) read and set the criteria through
// filtersValue(), canonicalFilters(), applyFilters() and searchText().

import { state, STATUSES, STATUS_LABEL, isBlocked, isClosed, isParent, withinLastDays } from './state.js';
import { PRESETS, closedDays, isRetained, historyOn } from './filters.js';
import { el } from './util.js';
import { multiSelect } from '../_ui/js/widgets.js';
import { icon } from './icons.js';
import { prefs } from './prefs.js';

const TYPES = [['ongoing', 'Ongoing'], ['project', 'Project'], ['task', 'Task']];

const MAX_PARENTS = 200; // the server's store.MaxFilterParents

function emptyCriteria() {
  return {
    text: '',
    types: new Set(),
    statuses: new Set(),
    recentDays: 0,  // also match items closed within this many days (0 = off)
    recentAuto: false, // the window is the closed_days setting instead (recentDays is then unused)
    hideEmptyParents: false, // drop Ongoing/Project rows without matching tasks
    parents: new Set(), // ids of Ongoing/Project items: only they and their tasks match (empty = any)
    owner: '',      // '' any | 'none' | user id (string)
    assignee: '',   // '' any | 'none' | user id (string)
    blocked: '',    // '' any | 'yes' | 'no'
    endAfter: '',   // YYYY-MM-DD, inclusive
    endBefore: '',  // YYYY-MM-DD, inclusive
  };
}

/** Criteria for a combination of the old filter templates (unknown names
 *  such as 'all' are ignored; none = no status/recent/type filters at all). */
function presetsCriteria(names) {
  const c = emptyCriteria();
  const used = names.filter((k) => PRESETS[k]);
  for (const k of used) {
    const p = PRESETS[k];
    for (const s of p.statuses) c.statuses.add(s);
    for (const t of p.types) c.types.add(t);
    if (p.recentAuto) c.recentAuto = true;
  }
  c.hideEmptyParents = used.length > 0 && used.every((k) => !!PRESETS[k].hideEmptyParents);
  return c;
}

/** Apply the combined status/recent/type filters of these templates, keeping
 *  any other criteria (parents, owner, assignee, blocked, dates, text). */
function applyPresets(names) {
  pinned.clear();
  const p = presetsCriteria(names);
  criteria.statuses = p.statuses;
  criteria.recentDays = p.recentDays;
  criteria.recentAuto = p.recentAuto;
  criteria.types = p.types;
  criteria.hideEmptyParents = p.hideEmptyParents;
}

/** Apply exactly one template (the old #/active, #/backlog, #/ideas addresses; 'all' = none). */
export function applyPreset(name) {
  applyPresets([name]);
}

/** The "closed within" window in effect, in days (0 = none). */
const recentDays = (c) => (c.recentAuto ? closedDays() : c.recentDays);

// The window of filters stored before the closed_days setting existed: a
// stored 14 was the starting filters', so it now follows the setting.
const LEGACY_CLOSED_DAYS = 14;

/** Status for a new project/task: the configured default (the default_status
 *  setting) whenever the status filter in effect admits it, so the new row
 *  stays visible; otherwise the single filtered status, then To-Do when it is
 *  admitted, then the first admitted status. */
export function newStatus() {
  const st = criteria.statuses;
  const def = STATUSES.includes(state.settings.default_status) ? state.settings.default_status : 'todo';
  if (!st.size || st.has(def)) return def;
  if (st.size === 1) return [...st][0];
  if (st.has('todo')) return 'todo';
  return STATUSES.find((s) => st.has(s)) || def;
}

/** Whether the type filter lets a newly created item of this type show. */
export function typeAllowed(type) {
  return !criteria.types.size || criteria.types.has(type);
}

// ---- persistence (the "filters" preference) ----

/** The criteria as stored in the preference (the search text is left out). */
function criteriaToPref(c) {
  return {
    types: [...c.types], statuses: [...c.statuses], recent_days: recentDays(c), recent_auto: !!c.recentAuto, hide_empty_parents: !!c.hideEmptyParents,
    parents: sortedIds(c.parents),
    owner: c.owner, assignee: c.assignee, blocked: c.blocked, end_after: c.endAfter, end_before: c.endBefore,
  };
}

const sortedIds = (set) => [...set].sort((a, b) => a - b);

function criteriaFromPref(p) {
  const c = emptyCriteria();
  c.types = new Set((p.types || []).filter((t) => TYPES.some(([v]) => v === t)));
  c.statuses = new Set((p.statuses || []).filter((s) => STATUSES.includes(s)));
  c.recentDays = Math.max(0, Number(p.recent_days) || 0);
  c.recentAuto = p.recent_auto == null ? c.recentDays === LEGACY_CLOSED_DAYS : !!p.recent_auto;
  if (c.recentAuto) c.recentDays = 0;
  c.hideEmptyParents = !!p.hide_empty_parents;
  c.parents = new Set((Array.isArray(p.parents) ? p.parents : []).map(Number).filter((id) => Number.isInteger(id) && id > 0).slice(0, MAX_PARENTS));
  c.owner = String(p.owner ?? '');
  c.assignee = String(p.assignee ?? '');
  c.blocked = ['yes', 'no'].includes(p.blocked) ? p.blocked : '';
  c.endAfter = String(p.end_after ?? '');
  c.endBefore = String(p.end_before ?? '');
  return c;
}

/** Save the current criteria as the account's (or browser's) preference. */
export function persistFilters() {
  prefs.set('filters', criteriaToPref(criteria));
}

/** The current criteria as the "filters" preference stores them (JSON). */
export function filtersValue() {
  return JSON.stringify(criteriaToPref(criteria));
}

/** The criteria a "filters" value stands for ('' or junk: the starting
 *  filters, the old Active template). */
function criteriaOf(value) {
  if (value) { try { return criteriaFromPref(JSON.parse(value)); } catch {} }
  return presetsCriteria(['active']);
}

/** A "filters" value in one spelling, so that two that filter alike compare
 *  equal: lists in display order, and no number of days where the window
 *  follows the setting. */
export function canonicalFilters(value) {
  const c = criteriaOf(value);
  return JSON.stringify({
    types: TYPES.map(([t]) => t).filter((t) => c.types.has(t)), statuses: STATUSES.filter((st) => c.statuses.has(st)),
    recent_days: c.recentAuto ? 0 : c.recentDays, recent_auto: c.recentAuto, hide_empty_parents: c.hideEmptyParents,
    parents: sortedIds(c.parents),
    owner: c.owner, assignee: c.assignee, blocked: c.blocked, end_after: c.endAfter, end_before: c.endBefore,
  });
}

/** The search box's text. */
export const searchText = () => criteria.text.trim();

/** Replace the criteria with a "filters" value and the search text (a
 *  bookmark applied); the caller saves the preference. */
export function applyFilters(value, text) {
  clearTimeout(debounceTimer);
  criteria = criteriaOf(value);
  criteria.text = text || '';
  pinned.clear();
}

/** Replace the criteria with the stored preference (the starting filters,
 *  the old Active template, when none is stored); keeps the search text.
 *  Call after prefs.load(). */
export function restoreFilters() {
  const stored = prefs.get('filters');
  let next = null;
  if (stored) { try { next = criteriaFromPref(JSON.parse(stored)); } catch { next = null; } }
  if (!next) next = presetsCriteria(['active']);
  next.text = criteria.text;
  criteria = next;
  pinned.clear();
}

// ---- module state (survives re-renders) ----
let criteria = presetsCriteria(['active']); // what a user starts with: open work and what closed lately
// Items created in this session stay visible even when the filters would hide
// them (a new project has no tasks yet, say). Cleared when the criteria are
// replaced (a bookmark, an old filter address) or cleared.
const pinned = new Set();
export function pin(id) { pinned.add(id); }
let panelOpen = false;
let currentCtx = null;
let debounceTimer = null;
let pendingFocus = null; // { key, start, end } to restore after the next mount
let countEl = null;      // the "N items match" element of the latest mount
let parentPick = null;   // the Ongoing / Project picker (a Burrow multiSelect), made once
let panelEl = null;      // the filter panel of the latest mount
let listenersInstalled = false;

export function isActive() {
  const c = criteria;
  return !!(c.text.trim() || c.types.size || c.statuses.size || recentDays(c) || c.hideEmptyParents || parentFilter().size
    || c.owner || c.assignee || c.blocked || c.endAfter || c.endBefore);
}

function activeFilterCount() {
  const c = criteria;
  return (c.types.size ? 1 : 0) + (c.statuses.size || recentDays(c) ? 1 : 0) + (parentFilter().size ? 1 : 0) + (c.owner ? 1 : 0) + (c.assignee ? 1 : 0)
    + (c.blocked ? 1 : 0) + ((c.endAfter || c.endBefore) ? 1 : 0);
}

// ---- matching ----

/** The picked parents that exist (an Ongoing or Project deleted since it was
 *  picked, or since a bookmark was saved, picks nothing; Ctrl+Z brings it
 *  back, and its place in the filter with it). Empty: no parent filter. */
function parentFilter() {
  const out = new Set();
  for (const id of criteria.parents) {
    const it = state.itemsById.get(id);
    if (it && isParent(it)) out.add(id);
  }
  return out;
}

function matches(it, parents) {
  const c = criteria;
  if (parents.size && !parents.has(isParent(it) ? it.id : it.parent_id)) return false;
  const q = c.text.trim().toLowerCase();
  if (q) {
    const hay = `${it.key || ''}\n${it.title || ''}\n${it.description || ''}`.toLowerCase();
    if (!hay.includes(q)) return false;
  }
  if (c.types.size && !c.types.has(it.type)) return false;
  if (!statusMatches(it)) return false;
  if (c.owner) {
    if (c.owner === 'none' ? it.owner_id != null : String(it.owner_id) !== c.owner) return false;
  }
  if (c.assignee) {
    if (c.assignee === 'none' ? it.assignee_id != null : String(it.assignee_id) !== c.assignee) return false;
  }
  if (c.blocked && (c.blocked === 'yes') !== isBlocked(it)) return false;
  if (c.endAfter || c.endBefore) {
    if (!it.end_date) return false;
    if (c.endAfter && it.end_date < c.endAfter) return false;
    if (c.endBefore && it.end_date > c.endBefore) return false;
  }
  return true;
}

/** Status filter on the item's own status; Ongoing rows are never excluded. */
function statusMatches(it) {
  const c = criteria;
  const days = recentDays(c);
  if (!c.statuses.size && !days) return true;
  if (it.type === 'ongoing') return true;
  if (c.statuses.has(it.status)) return true;
  if (days && isClosed(it.status) && withinLastDays(it.closed_at, days)) return true;
  return false;
}

function countLabel(n) {
  return n === 1 ? '1 item matches' : `${n} items match`;
}

function applyFilter(groups) {
  const active = isActive();
  if (countEl) { countEl.textContent = ''; countEl.hidden = true; }
  if (!active && historyOn()) return groups;
  // The retention rule holds with or without filters (see the head of the file).
  const parents = parentFilter();
  const keep = (it) => isRetained(it) && (!active || matches(it, parents));
  const out = [];
  let n = 0;
  for (const g of groups) {
    const isPinned = pinned.has(g.parent.id);
    const parentMatch = keep(g.parent) || isPinned;
    const tasks = g.tasks.filter((t) => pinned.has(t.id) || keep(t));
    if (active && criteria.hideEmptyParents && !tasks.length && !isPinned) continue;
    if (parentMatch || tasks.length) {
      out.push({ parent: g.parent, tasks });
      n += (parentMatch ? 1 : 0) + tasks.length;
    }
  }
  if (active && countEl) { countEl.textContent = countLabel(n); countEl.hidden = false; }
  return out;
}

// ---- re-render plumbing ----

const TEXTUAL = (node) => node.tagName === 'INPUT' && (node.type === 'text' || node.type === 'search');

/** Remember the focused control (and the caret in a text box) so the next
 *  mount can give it back. Every render rebuilds the controls, so app.js
 *  calls this before it empties the toolbar, whatever triggered the render
 *  (a save, a live update); the re-renders started here call it too. */
export function captureFocus() {
  if (pendingFocus) return;
  const a = document.activeElement;
  if (!(a && a.dataset && a.dataset.searchKey)) return;
  pendingFocus = { key: a.dataset.searchKey };
  if (TEXTUAL(a)) {
    pendingFocus.start = a.selectionStart;
    pendingFocus.end = a.selectionEnd;
  }
}

function rerender() {
  persistFilters();
  captureFocus();
  if (currentCtx) currentCtx.rerender();
}

function restoreFocus(slot) {
  if (!pendingFocus) return;
  const { key, start, end } = pendingFocus;
  pendingFocus = null;
  const node = slot.querySelector(`[data-search-key="${key}"]`);
  if (!node) return;
  node.focus();
  if (start != null && TEXTUAL(node)) {
    try { node.setSelectionRange(start, end); } catch {}
  }
}

function setPanel(open) {
  panelOpen = open;
  if (panelEl) panelEl.hidden = !open;
  const btn = document.getElementById('btn-filters');
  if (btn) btn.setAttribute('aria-expanded', open ? 'true' : 'false');
}

function installListeners() {
  if (listenersInstalled) return;
  listenersInstalled = true;
  document.addEventListener('click', (e) => {
    // (The Ongoing / Project picker's list floats outside the panel.)
    if (panelOpen && !e.target.closest('.search-slot, .multi-panel')) setPanel(false);
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && panelOpen) setPanel(false);
  });
}

// ---- controls ----

function toggleChip(label, key, selected, onToggle) {
  return el('button', {
    type: 'button', class: `search-chip${selected ? ' active' : ''}`, 'aria-pressed': selected ? 'true' : 'false',
    dataset: { searchKey: key }, onClick: () => { onToggle(); rerender(); },
  }, label);
}

function chipGroup(label, chips) {
  return el('div', { class: 'search-field' }, el('span', { class: 'search-label' }, label), el('div', { class: 'search-chips' }, chips));
}

function select(key, label, value, options, onChange) {
  const sel = el('select', { dataset: { searchKey: key }, 'aria-label': label, onChange: () => { onChange(sel.value); rerender(); } });
  for (const [v, text] of options) sel.append(el('option', { value: v, selected: v === value }, text));
  return el('label', { class: 'search-field' }, el('span', { class: 'search-label' }, label), sel);
}

function dateInput(key, label, value, onChange) {
  const inp = el('input', { type: 'date', value, dataset: { searchKey: key }, 'aria-label': label,
    onChange: () => { onChange(inp.value); rerender(); } });
  return el('label', { class: 'search-field' }, el('span', { class: 'search-label' }, label), inp);
}

/** The Ongoing and Project rows that can be picked: those the retention rule
 *  keeps, and any that is picked already. */
function parentOptions() {
  return state.items.filter((it) => it.parent_id == null && isParent(it) && (isRetained(it) || criteria.parents.has(it.id)))
    .map((it) => ({ value: it.id, label: `${it.key} ${it.title}`, group: it.type === 'ongoing' ? 'Ongoing' : 'Projects', color: it.color || null }))
    .sort((a, b) => (a.group === b.group ? 0 : a.group === 'Ongoing' ? -1 : 1));
}

/** The Ongoing / Project picker: Burrow's filter button with a checklist
 *  (search, All, None). One for the life of the page (see the head of the
 *  file); each render gives it the criteria's choice and puts it into the
 *  new panel. */
function parentField() {
  parentPick ??= multiSelect({
    label: 'Ongoing / Project', options: parentOptions,
    onChange: (picked) => { criteria.parents = new Set([...picked].slice(0, MAX_PARENTS)); rerender(); },
  });
  parentPick.setSelected(parentFilter());
  const btn = parentPick.el;
  btn.id = 'filter-parents';
  btn.dataset.searchKey = 'parents';
  const names = parentOptions().filter((o) => parentPick.selected.has(o.value)).map((o) => o.label);
  btn.title = names.length ? `Only these and their tasks: ${names.join(', ')}` : 'Show only the Ongoing and Project rows you pick here, and their tasks';
  return el('div', { class: 'search-field search-parents' }, el('span', { class: 'search-label' }, 'Tasks of'), btn);
}

function buildPanel() {
  const c = criteria;
  const userOpts = state.users.map((u) => [String(u.id), u.name]);
  const panel = el('div', { class: 'search-panel', id: 'search-panel', hidden: !panelOpen, role: 'group', 'aria-label': 'Filters' });
  panel.append(
    chipGroup('Type', TYPES.map(([v, text]) => toggleChip(text, `type:${v}`, c.types.has(v),
      () => { if (c.types.has(v)) c.types.delete(v); else c.types.add(v); }))),
    chipGroup('Status', [
      ...STATUSES.map((s) => toggleChip(STATUS_LABEL[s], `status:${s}`, c.statuses.has(s),
        () => { if (c.statuses.has(s)) c.statuses.delete(s); else c.statuses.add(s); })),
      el('label', { class: 'search-recent' }, 'or closed within',
        el('input', { type: 'number', min: 0, max: 365, value: recentDays(c) || '', placeholder: '0', dataset: { searchKey: 'recentDays' }, 'aria-label': 'Closed within days',
          title: c.recentAuto ? 'The number of days from Settings ("Keep done and cancelled items for"); it changes when the setting does. Type a number to use your own.'
            : historyOn() ? null : `While History is off, nothing closed more than ${closedDays()} days ago shows (Settings: "Keep done and cancelled items for"), whatever this says; a smaller number narrows further.`,
          // A typed number is the user's own, except the setting's value, which goes on following the setting.
          onChange: (e) => { const n = Math.max(0, Number(e.target.value) || 0); c.recentAuto = n > 0 && n === closedDays(); c.recentDays = c.recentAuto ? 0 : n; rerender(); } }),
        'days'),
    ]),
    parentField(),
    el('div', { class: 'search-row' },
      select('owner', 'Owner', c.owner, [['', 'Any'], ['none', 'No owner'], ...userOpts], (v) => { c.owner = v; }),
      select('assignee', 'Assignee', c.assignee, [['', 'Any'], ['none', 'Unassigned'], ...userOpts], (v) => { c.assignee = v; }),
      select('blocked', 'Blocked', c.blocked, [['', 'Any'], ['yes', 'Blocked'], ['no', 'Not blocked']], (v) => { c.blocked = v; }),
    ),
    el('div', { class: 'search-row' },
      dateInput('endAfter', 'End on/after', c.endAfter, (v) => { c.endAfter = v; }),
      dateInput('endBefore', 'End on/before', c.endBefore, (v) => { c.endBefore = v; }),
    ),
    el('label', { class: 'search-check' },
      el('input', { type: 'checkbox', checked: c.hideEmptyParents ? true : null, dataset: { searchKey: 'hideEmpty' },
        onChange: (e) => { c.hideEmptyParents = e.target.checked; rerender(); } }),
      ' Hide Ongoing and Project rows with no matching tasks'),
  );
  return panel;
}

export function renderSearch(slot, ctx) {
  currentCtx = ctx;
  installListeners();
  slot.classList.add('search-slot');

  const text = el('input', {
    type: 'search', id: 'search-text', class: 'search-text', placeholder: 'Search…', title: 'Search key, title and description',
    value: criteria.text, autocomplete: 'off', dataset: { searchKey: 'text' }, 'aria-label': 'Search',
    onInput: () => {
      criteria.text = text.value;
      clearTimeout(debounceTimer);
      debounceTimer = setTimeout(rerender, 150);
    },
    onKeydown: (e) => { if (e.key === 'Escape') { text.value = ''; criteria.text = ''; rerender(); } },
  });

  const nActive = activeFilterCount();
  const filtersBtn = el('button', {
    type: 'button', id: 'btn-filters', class: nActive ? 'active' : '', 'aria-expanded': panelOpen ? 'true' : 'false',
    'aria-controls': 'search-panel', dataset: { searchKey: 'filters' }, 'aria-label': 'Filters',
    title: nActive ? `Filters: ${nActive} in effect. Type, status, Ongoing / Project, owner, assignee, blocked and end date.` : 'Filters: type, status, Ongoing / Project, owner, assignee, blocked and end date',
    onClick: () => setPanel(!panelOpen),
  }, icon('filter'), nActive ? el('span', { class: 'badge search-badge' }, String(nActive)) : null);

  const clearBtn = el('button', {
    type: 'button', id: 'btn-search-clear', disabled: !isActive(), title: 'Clear the search and every filter (show everything)', 'aria-label': 'Clear',
    onClick: () => { clearTimeout(debounceTimer); criteria = emptyCriteria(); pinned.clear(); rerender(); },
  }, icon('clear'));

  // How many items match: beside the effort total (the page says where).
  countEl = el('span', { class: 'search-count', id: 'search-count', 'aria-live': 'polite', hidden: true });
  if (ctx.countSlot) ctx.countSlot.replaceChildren(countEl);
  panelEl = buildPanel();

  slot.replaceChildren(
    el('div', { class: 'search-controls' }, text, el('div', { class: 'menu-wrap search-filters-wrap' }, filtersBtn, panelEl), clearBtn),
  );
  restoreFocus(slot);

  return applyFilter;
}
