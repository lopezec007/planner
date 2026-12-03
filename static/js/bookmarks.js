// Bookmarked views: named snapshots of how the user has the page, kept on
// the server for the logged-in user (api/users/{id}/bookmarks), theirs alone.
//
// A bookmark holds the view that is up (Table, Timeline or Matrix), the
// filters and the search text, Nested or Flat, the sort with its "last"
// switches, the hidden columns, the width (Wide, Narrow, Columns and their
// number), History, and the Timeline's and the Matrix's own choices (bar
// colours, point colours, labels, dot size, Closed). Left out, and so kept
// as they are when one is applied: collapsed parents (they follow the work:
// a parent collapsed in March means nothing in May), the open detail rows,
// the Timeline's zoom and scroll (session state, as they always were), the
// Colours menu and the scratch pad (how the page looks whatever it shows).
//
// Applying one sets every one of those preferences as if the user had set
// them by hand (so the "last view" follows), and the search text; keys a
// bookmark lacks take their defaults. Each has an address, #/view/<id>,
// which applies it (app.js); the menu's entries are links to it, so they
// can be copied or kept among the browser's own bookmarks.
//
// A bookmark can be pinned (the pin in its row of the menu): it then shows
// in the title bar too, after the Bookmarks button, as a link to its
// address, one click away. Pinned ones are in the order of the list.
//
//   await loadBookmarks(userId)    fetch the user's list (and follow it live)
//   bookmarkById(id)               one of them, or null
//   applyBookmark(b)               set the view's preferences and filters; returns the view to show
//   matchingBookmark()             the first bookmark that is exactly the current view, or null
//   renderBookmarksMenu(slot)      the toolbar button and its menu, and the pinned bookmarks after it
//
// A change made in another tab arrives as a "bookmarks" event scoped to the
// user (realtime.js), which fetches the list again and redraws the page.

import { api, clientId } from './api.js';
import { prefs, PREF_DEFAULTS } from './prefs.js';
import { subscribe } from './realtime.js';
import { filtersValue, canonicalFilters, applyFilters, searchText } from './search.js';
import { normalizeSort } from './sort.js';
import { normalizeHidden } from './columns.js';
import { icon } from './icons.js';
import { el, toast } from './util.js';
import { rerender } from './core.js';
import { popover, closePopover, promptText, confirmDialog } from '../_ui/js/widgets.js';

/** The preferences a bookmark holds (the server's store.BookmarkKeys, but
 *  for "search"), in the order they are compared. */
export const BOOKMARK_PREFS = [
  'view', 'flat', 'narrow', 'multicol', 'multicol_count', 'sort', 'blocked_last', 'closed_last', 'hidden_cols', 'filters', 'history',
  'bar_color', 'point_color', 'matrix_labels', 'matrix_size', 'matrix_hide_closed',
];
const MAX_NAME = 60; // the server's store.MaxBookmarkName
const MAX_SEARCH = 200; // store.MaxBookmarkSearch

let account = null; // the user the list is loaded for (null: none, the preferences are this browser's)
let list = [];
let unsubscribe = null;
let applied = null; // the id of the bookmark applied last: the one named when several are alike

/** Load the user's bookmarks; null clears them (no server). */
export async function loadBookmarks(userId) {
  account = userId ?? null;
  list = account == null ? [] : await api.listBookmarks(account);
  unsubscribe?.();
  unsubscribe = account == null ? null : subscribe((ev) => {
    const ours = ev.kind === 'bookmarks' && ev.scope === `user:${account}` && ev.client !== clientId;
    if (ours || ev.kind === 'reconnect') refresh().then(rerender);
  });
}

async function refresh() {
  if (account == null) return;
  try { list = await api.listBookmarks(account); } catch (e) { if (e.status !== 401) toast(`Could not load your bookmarks: ${e.message}`); }
}

export const bookmarks = () => list;
export const bookmarkById = (id) => list.find((b) => String(b.id) === String(id)) || null;

// ---- snapshots ----

/** One preference's value in one spelling, so that equal views compare
 *  equal (a value a bookmark lacks is the default). */
function canonicalValue(key, value) {
  const v = value == null || value === '' ? PREF_DEFAULTS[key] : value;
  const json = (fallback) => { try { return JSON.parse(v); } catch { return fallback; } };
  switch (key) {
    case 'sort': return JSON.stringify(normalizeSort(json([])));
    case 'hidden_cols': return JSON.stringify([...normalizeHidden(json([]))].sort());
    case 'filters': return canonicalFilters(v);
    default: return v;
  }
}

/** A view ({key: value}) in canonical form, as JSON text to compare. */
function canonical(view) {
  const out = {};
  for (const k of BOOKMARK_PREFS) out[k] = canonicalValue(k, view[k]);
  out.search = String(view.search || '').trim();
  return JSON.stringify(out);
}

/** The view as it is now: what "Save" and "Update" store. */
export function currentView() {
  const out = {};
  for (const k of BOOKMARK_PREFS) out[k] = canonicalValue(k, k === 'filters' ? filtersValue() : prefs.get(k));
  out.search = searchText().slice(0, MAX_SEARCH);
  return out;
}

/** Whether a bookmark is exactly the view as it is now: a test to put to
 *  each of them. */
function inView() {
  const now = canonical(currentView());
  return (b) => canonical(b.view || {}) === now;
}

/** The bookmark that is exactly the view as it is now, or null: the one
 *  applied last when it is, else the first. */
export function matchingBookmark() {
  if (!list.length) return null;
  const same = inView();
  const last = list.find((b) => b.id === applied);
  return last && same(last) ? last : list.find(same) || null;
}

/** Make the bookmark's view the current one: its preferences are set (and
 *  saved) as if chosen by hand, its filters and search text replace the
 *  current ones. Returns the view to show (table, timeline or matrix). */
export function applyBookmark(b) {
  applied = b.id;
  const view = b.view || {};
  applyFilters(view.filters || '', view.search || '');
  const values = {};
  for (const k of BOOKMARK_PREFS) values[k] = k === 'filters' ? filtersValue() : canonicalValue(k, view[k]);
  prefs.setMany(values);
  return values.view;
}

// ---- changes ----

const report = (e) => { toast(e.message); return null; };

async function saveCurrent() {
  const name = await promptText({
    title: 'Save the current view', label: 'Name', maxLength: MAX_NAME, action: 'Save',
    hint: 'The view, its filters and search, Nested or Flat, the sort, the columns, the width and History.',
  });
  if (name == null) return;
  try {
    const b = await api.createBookmark(account, { name, view: currentView() });
    list = [...list, b];
    applied = b.id;
    toast(`Saved “${b.name}”`, { info: true });
  } catch (e) { report(e); }
  rerender();
}

async function updateToCurrent(b) {
  try {
    const next = await api.updateBookmark(account, b.id, { view: currentView() });
    list = list.map((x) => (x.id === next.id ? next : x));
    applied = next.id;
    toast(`“${next.name}” is now the current view`, { info: true });
  } catch (e) { report(e); }
}

async function rename(b) {
  const name = await promptText({ title: 'Rename the bookmark', label: 'Name', value: b.name, maxLength: MAX_NAME, action: 'Rename' });
  if (name == null || name === b.name) return;
  try {
    const next = await api.updateBookmark(account, b.id, { name });
    list = list.map((x) => (x.id === next.id ? next : x));
  } catch (e) { report(e); }
  rerender();
}

async function setPinned(b, pinned) {
  try {
    const next = await api.updateBookmark(account, b.id, { pinned });
    list = list.map((x) => (x.id === next.id ? next : x));
  } catch (e) { report(e); }
}

async function remove(b) {
  const ok = await confirmDialog({ title: `Delete the bookmark “${b.name}”?`, text: 'The view on screen stays as it is.', action: 'Delete', danger: true });
  if (!ok) return;
  try {
    await api.deleteBookmark(account, b.id);
    list = list.filter((x) => x.id !== b.id);
  } catch (e) { report(e); }
  rerender();
}

async function move(b, delta) {
  const ids = list.map((x) => x.id);
  const i = ids.indexOf(b.id), j = i + delta;
  if (i < 0 || j < 0 || j >= ids.length) return;
  [ids[i], ids[j]] = [ids[j], ids[i]];
  try { list = await api.reorderBookmarks(account, ids); } catch (e) { report(e); }
}

// ---- the toolbar menu ----

let closeMenu = null; // the open menu's popover, or null

const VIEW_NAME = { table: 'Table', timeline: 'Timeline', matrix: 'Matrix' };

/** What a bookmark shows, for its tooltip. */
function describe(b) {
  const v = b.view || {};
  const parts = [VIEW_NAME[v.view] || 'Table', v.flat === '1' ? 'Flat' : 'Nested'];
  if (v.history === '1') parts.push('History on');
  if (v.search) parts.push(`search “${v.search}”`);
  return parts.join(', ');
}

const ACTION_ICON = { pin: 'pin', up: 'arrow-up', down: 'arrow-down', update: 'refresh', rename: 'edit', trash: 'trash' };

/** The menu's content: a row per bookmark (a link that applies it, and
 *  buttons to pin it to the title bar, move it, make it the current view,
 *  rename and delete it), then "Save current view as…". */
function menuPanel(rebuild) {
  const match = matchingBookmark();
  const panel = el('div', { class: 'menu bookmarks-menu', role: 'menu', id: 'bookmarks-menu', 'aria-label': 'Bookmarks' });
  if (account == null) {
    panel.append(el('div', { class: 'menu-note' }, 'Bookmarks are kept on the server, which cannot be reached just now.'));
    return panel;
  }
  if (!list.length) panel.append(el('div', { class: 'menu-note' }, 'No bookmarks yet. Set the page up the way you want it and save it here.'));
  list.forEach((b, i) => {
    const current = match?.id === b.id;
    const act = (name, label, title, fn, disabled = false, pressed = null) => el('button', {
      type: 'button', class: `bare icon bm-${name}`, title, 'aria-label': `${label} “${b.name}”`, disabled: disabled ? true : null,
      'aria-pressed': pressed == null ? null : String(pressed),
      onClick: async (e) => { e.stopPropagation(); await fn(); rebuild(); },
    }, icon(ACTION_ICON[name]));
    panel.append(el('div', { class: `bm-row${current ? ' current' : ''}`, dataset: { bookmark: b.id } },
      el('a', {
        class: 'bm-apply', role: 'menuitem', href: `#/view/${b.id}`, 'aria-current': current ? 'true' : null,
        title: `${current ? 'In view now' : 'Show'}: ${describe(b)}. Its address is #/view/${b.id}.`,
        onClick: () => closeMenu?.(),
      }, el('span', { class: 'menu-icon' }, icon(VIEW_NAME[b.view?.view] ? b.view.view : 'table')), el('span', { class: 'menu-label' }, b.name)),
      el('span', { class: 'bm-actions' },
        act('pin', 'Pin', b.pinned ? 'Pinned to the title bar. Click to unpin' : 'Pin to the title bar, after the Bookmarks button', () => setPinned(b, !b.pinned), false, !!b.pinned),
        act('up', 'Move up', 'Move up', () => move(b, -1), i === 0),
        act('down', 'Move down', 'Move down', () => move(b, 1), i === list.length - 1),
        act('update', 'Update', current ? 'This is the view on screen' : 'Update: make this bookmark the view on screen', () => updateToCurrent(b), current),
        act('rename', 'Rename', 'Rename', () => { closePopover(); return rename(b); }),
        act('trash', 'Delete', 'Delete', () => { closePopover(); return remove(b); }))));
  });
  panel.append(el('div', { class: 'menu-sep', role: 'separator' }));
  panel.append(el('button', {
    type: 'button', role: 'menuitem', class: 'bm-save', id: 'bm-save',
    onClick: () => { closePopover(); saveCurrent(); },
  }, el('span', { class: 'menu-icon' }, icon('plus')), el('span', { class: 'menu-label' }, 'Save current view as…')));
  return panel;
}

/** The Bookmarks button: lit, and naming it in its tooltip, while the view
 *  on screen is exactly one of the bookmarks. One button for the life of
 *  the page, put into each new toolbar: the page is drawn anew often (a
 *  change from another browser, a preference saved, the Timeline settling)
 *  and an open menu stays open, and up to date, through that. Going to
 *  another page (or another view, or a bookmark) closes it. */
let button = null;
let rebuildOpen = null; // redraws the open menu's content, or null
// The pinned bookmarks, after the button: links to their addresses, drawn
// anew with every change (their own element, so the button, which may have
// the menu open under it, stays where it is).
const pins = el('div', { class: 'bm-pins', role: 'group', 'aria-label': 'Pinned bookmarks' });

function drawPins() {
  const same = inView();
  const pinned = list.filter((b) => b.pinned);
  pins.hidden = !pinned.length;
  pins.replaceChildren(...pinned.map((b) => {
    const current = same(b);
    return el('a', {
      class: `bm-pinned${current ? ' active' : ''}`, href: `#/view/${b.id}`, 'aria-current': current ? 'true' : null, dataset: { bookmark: b.id },
      title: `${current ? 'In view now' : 'Show'} “${b.name}”: ${describe(b)}`,
    }, icon(VIEW_NAME[b.view?.view] ? b.view.view : 'table'), el('span', { class: 'bm-pinned-name' }, b.name));
  }));
}

function markButton() {
  const match = matchingBookmark();
  button.classList.toggle('active', !!match);
  button.dataset.current = match ? String(match.id) : '';
  button.title = match ? `Bookmarks: “${match.name}” is the view on screen` : 'Bookmarks: save this view, or go back to one you saved';
}

function makeButton() {
  const btn = el('button', { type: 'button', id: 'btn-bookmarks', 'aria-haspopup': 'menu', 'aria-expanded': 'false', 'aria-label': 'Bookmarks' }, icon('bookmark'));
  btn.addEventListener('click', (e) => {
    if (closeMenu) { closeMenu(); return; }
    let panel = menuPanel(rebuild);
    function rebuild() {
      if (!closeMenu) return;
      const next = menuPanel(rebuild);
      panel.replaceWith(next);
      panel = next;
      closeMenu.reposition();
      markButton();
      drawPins();
    }
    const close = popover(btn, panel, {
      flush: true,
      onClose: () => {
        if (closeMenu === close) { closeMenu = null; rebuildOpen = null; }
        btn.setAttribute('aria-expanded', 'false');
      },
    });
    closeMenu = close;
    rebuildOpen = rebuild;
    btn.setAttribute('aria-expanded', 'true');
    // Opened from the keyboard: into the menu (it is at the end of the page).
    if (e.detail === 0) panel.querySelector('a, button:not(:disabled)')?.focus();
  });
  window.addEventListener('hashchange', () => closeMenu?.());
  return btn;
}

export function renderBookmarksMenu(slot) {
  button ??= makeButton();
  markButton();
  drawPins();
  slot.replaceChildren(button, pins);
  rebuildOpen?.();
}
