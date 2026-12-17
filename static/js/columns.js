// Table columns: which can be hidden, their widths, and the Columns menu.
//
//   COLUMNS                      ordered column definitions
//   visibleColumns(mode, flat, hidden) -> [name...] of the columns to render
//   gridTemplate(cols, mode, flat, narrow, squeeze)  the grid-template-columns value for them
//   minTableWidth(cols, mode, flat)  the least width (px) they can be drawn in
//   scaleTemplate(cols, mode, flat, k)  the template with every px width scaled by k
//   renderColumnsMenu(slot, ctx) ctx = { hidden (Set), flat, enabled, setHidden(names) }
//
// The title (and, in Flat, the task title) and the action buttons always
// show; everything else can be hidden from the menu. Hidden columns are a
// preference (prefs.js "hidden_cols").
//
// The first column ("collapse") holds the caret that shows or hides a
// parent's tasks; Flat has no parent rows, so it has no such column. The
// details caret, the drag handle and the buttons live in "actions", which is
// also the last column of the title-only table (inside the title cell there,
// see table.js).

import { el } from './util.js';
import { icon } from './icons.js';

// name -> { label, width, flat (width in Flat), title-only presence, hidable }
// min (flatMin in Flat): the least the column can do with, in px. Its width
// is what it gets when there is room; a table short of room (a 1440px
// window shows Nested with nothing to spare, and not all of Flat) takes the
// difference back, the titles first and then every column with a `min`
// alike, before it grows wider than the window and its right edge is out of
// sight (gridTemplate's `squeeze`).
// narrowWidth: the width under the Narrow width choice, where the table is
// capped and the room is better spent on the titles: Owner and Assignee
// shrink to little more than their header and a chip (the open picker lies
// over the next cell when it needs more, see edit.css .user-pick).
export const COLUMNS = [
  { name: 'collapse', width: '28px', titleOnly: true, nestedOnly: true },
  { name: 'pkey', label: 'Ongoing / Project key', width: '72px', flatOnly: true, titleOnly: true, group: 'parent' },
  { name: 'key', label: 'Key', width: '92px', flatWidth: '72px', titleOnly: true, hidable: true },
  { name: 'ptitle', label: 'Ongoing / Project', width: 'minmax(150px, 0.8fr)', min: 130, titleOnlyWidth: 'minmax(140px, 0.8fr)', flatOnly: true, titleOnly: true, group: 'parent' },
  { name: 'title', label: 'Title', width: 'minmax(220px, 1fr)', min: 180, flatWidth: 'minmax(200px, 1.2fr)', flatMin: 170, titleOnlyWidth: 'minmax(200px, 1fr)', flatTitleOnlyWidth: 'minmax(180px, 1.2fr)', titleOnly: true },
  { name: 'status', label: 'Status', width: '110px', min: 96, hidable: true },
  { name: 'owner', label: 'Owner', width: '136px', min: 96, narrowWidth: '96px', hidable: true },
  { name: 'assignee', label: 'Assignee', width: '136px', min: 96, narrowWidth: '96px', hidable: true },
  { name: 'start', label: 'Start', width: '150px', min: 122, hidable: true },
  { name: 'end', label: 'End', width: '150px', min: 122, hidable: true },
  { name: 'importance', label: 'Importance', width: '44px', hidable: true },
  { name: 'urgency', label: 'Urgency', width: '44px', hidable: true },
  // Tasks only: a dropdown of the configured durations; parents show the sum
  // of their open tasks (see table.js) and the toolbar the total (app.js).
  { name: 'effort', label: 'Effort', width: '76px', min: 68, hidable: true },
  { name: 'blocked', label: 'Blocked', width: '80px', hidable: true },
  { name: 'actions', width: '124px' },
];

/** The hidable entries as shown in the menu: Flat adds the parent columns
 *  (hidden together under the name "parent"). */
export function hidableColumns(flat) {
  const out = [];
  if (flat) out.push({ name: 'parent', label: 'Ongoing / Project' });
  for (const c of COLUMNS) if (c.hidable) out.push({ name: c.name, label: c.label });
  return out;
}

export function normalizeHidden(list) {
  const valid = new Set(['parent', ...COLUMNS.filter((c) => c.hidable).map((c) => c.name)]);
  return new Set((Array.isArray(list) ? list : []).filter((n) => valid.has(n)));
}

/** Names of the columns to render, in order. */
export function visibleColumns(mode, flat, hidden) {
  return COLUMNS.filter((c) => {
    if (mode === 'title-only' && !c.titleOnly) return false;
    if (c.flatOnly && !flat) return false;
    if (c.nestedOnly && flat) return false;
    if (hidden.has(c.name) || (c.group && hidden.has(c.group))) return false;
    return true;
  }).map((c) => c.name);
}

/** `squeeze`: the columns may give up their slack (each down to its `min`)
 *  when the table has less room than their widths add up to: a fixed width
 *  becomes minmax(min, width), and a flexible one starts from its `min`.
 *  The grid then takes room from the flexible columns first, then from the
 *  others alike. For the full table on its own; several side by side are
 *  counted and scaled by the widths as they stand (minTableWidth). */
export function gridTemplate(names, mode, flat, narrow = false, squeeze = false) {
  return names.map((n) => {
    const c = COLUMNS.find((x) => x.name === n);
    const width = (() => {
      if (narrow && c.narrowWidth) return c.narrowWidth;
      if (mode === 'title-only' && flat && c.flatTitleOnlyWidth) return c.flatTitleOnlyWidth;
      if (mode === 'title-only' && c.titleOnlyWidth) return c.titleOnlyWidth;
      if (flat && c.flatWidth) return c.flatWidth;
      return c.width;
    })();
    return squeeze ? squeezed(width, (flat && c.flatMin) || c.min) : width;
  }).join(' ');
}

function squeezed(width, min) {
  if (!min) return width;
  const fixed = /^(\d+(?:\.\d+)?)px$/.exec(width);
  if (fixed) return Number(fixed[1]) > min ? `minmax(${min}px, ${width})` : width;
  return width.replace(/^minmax\(\s*\d+(?:\.\d+)?px/, `minmax(${min}px`);
}

/** The narrowest these columns can be drawn, in px: the fixed widths plus
 *  the minimum of each flexible one. Decides how many copies of the table
 *  fit side by side (table.js tableColumnCount). */
export function minTableWidth(names, mode, flat) {
  let total = 0;
  for (const part of gridTemplate(names, mode, flat).match(/minmax\([^)]*\)|\S+/g) || []) {
    const m = /^(?:minmax\(\s*)?(\d+(?:\.\d+)?)px/.exec(part);
    if (m) total += Number(m[1]);
  }
  return total;
}

/** The grid template with every px width (fixed widths and the minimums of
 *  flexible columns) multiplied by `k` (0 < k <= 1): the same proportions in
 *  less room, for a table squeezed into a column narrower than its minimum
 *  (table.js, a fixed number of columns). */
export function scaleTemplate(names, mode, flat, k) {
  return gridTemplate(names, mode, flat).replace(/(\d+(?:\.\d+)?)px/g, (_, n) => `${Math.round(Number(n) * k * 10) / 10}px`);
}

// ---- toolbar menu ----

let open = false;
let listeners = false;

export function renderColumnsMenu(slot, ctx) {
  const options = hidableColumns(ctx.flat);
  const hiddenHere = options.filter((o) => ctx.hidden.has(o.name)).length;
  const btn = el('button', {
    type: 'button', id: 'btn-columns', class: hiddenHere ? 'active' : '', 'aria-expanded': open ? 'true' : 'false',
    'aria-controls': 'columns-panel', 'aria-label': 'Columns', disabled: ctx.enabled ? null : true,
    title: ctx.enabled ? (hiddenHere ? `Columns: ${hiddenHere} hidden` : 'Columns: choose which to show') : 'Columns apply to the Table view',
    onClick: () => setOpen(!open),
  }, icon('columns'), hiddenHere ? el('span', { class: 'badge search-badge', id: 'columns-badge' }, String(hiddenHere)) : null);
  const panel = el('div', { class: 'sort-panel columns-panel', id: 'columns-panel', hidden: !open || !ctx.enabled, role: 'group', 'aria-label': 'Columns' });
  for (const o of options) {
    panel.append(el('label', { class: 'sort-choice' },
      el('input', { type: 'checkbox', dataset: { column: o.name }, checked: ctx.hidden.has(o.name) ? null : true,
        onChange: (e) => {
          const next = new Set(ctx.hidden);
          if (e.target.checked) next.delete(o.name); else next.add(o.name);
          ctx.setHidden([...next]);
        } }),
      ` ${o.label}`));
  }
  if (hiddenHere) {
    panel.append(el('button', { type: 'button', class: 'columns-all', onClick: () => ctx.setHidden([...ctx.hidden].filter((n) => !options.some((o) => o.name === n))) }, 'Show all'));
  }
  slot.replaceChildren(el('div', { class: 'menu-wrap' }, btn, panel));
  installListeners();

  function setOpen(v) {
    open = v;
    panel.hidden = !v;
    btn.setAttribute('aria-expanded', v ? 'true' : 'false');
  }
}

function installListeners() {
  if (listeners) return;
  listeners = true;
  const close = () => {
    open = false;
    const p = document.getElementById('columns-panel'); if (p) p.hidden = true;
    const b = document.getElementById('btn-columns'); if (b) b.setAttribute('aria-expanded', 'false');
  };
  document.addEventListener('click', (e) => { if (open && !e.target.closest('.columns-slot')) close(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && open) close(); });
}
