// The View menu: one button at the end of the title bar for how the items
// are shown, so the bar stays on one line on a smaller window. In its
// panel: Nested | Flat, Wide | Narrow | Columns (with the number of columns
// while Columns is on), History, and the Sort, Columns and Colours menus as
// sections (ctx.sections: the slots sort.js, columns.js and colors.js drew
// their button and panel into; here the button is the section's heading and
// the panel opens beneath it). The choices are the user's preferences;
// pages/items.js reads and writes them.
//
// ctx = { flat, width ('wide' | 'narrow' | 'multicol'), tableView, columnCount,
//         history, historyHint, sections,
//         setFlat(on), setWidth(width), setColumnCount(value), setHistory(on) }
//
// A choice of layout, width or History shuts the panel: it is over the table
// the choice has just redrawn. The sections stay open while they are used
// (several columns ticked, a sort put together).

import { el } from './util.js';
import { icon } from './icons.js';

let open = false;
let listeners = false;

const WIDTH_NAME = { wide: 'Wide', narrow: 'Narrow', multicol: 'Columns' };

export function renderViewMenu(slot, ctx) {
  const pick = (fn) => { open = false; fn(); };
  const summary = [
    ctx.flat ? 'Flat' : 'Nested',
    ctx.tableView ? WIDTH_NAME[ctx.width] : null,
    ctx.history ? 'History on' : 'History off',
  ].filter(Boolean).join(', ');
  const btn = el('button', {
    type: 'button', id: 'btn-view', class: ctx.history ? 'active' : '', 'aria-expanded': open ? 'true' : 'false',
    'aria-controls': 'view-panel', 'aria-label': 'View',
    title: `View: ${summary}. Layout, table width, History, sort, columns and colours.`,
    onClick: () => setOpen(!open),
  }, icon('view'));
  const panel = el('div', { class: 'sort-panel view-panel', id: 'view-panel', hidden: !open, role: 'group', 'aria-label': 'View' });

  // Choices as icon groups: Nested | Flat and Wide | Narrow | Columns (the
  // width only applies to the Table view).
  const group = (label, choices, current, enabled, onPick) => {
    const g = el('div', { class: 'group', role: 'group', 'aria-label': label });
    for (const [value, id, name, hint] of choices) {
      const on = current === value;
      g.append(el('button', {
        type: 'button', id, class: on && enabled ? 'active' : '', disabled: enabled ? null : true,
        'aria-pressed': on ? 'true' : 'false', 'aria-label': name, title: hint, dataset: { [label.toLowerCase()]: value },
        onClick: () => { if (on) setOpen(false); else pick(() => onPick(value)); },
      }, icon(value)));
    }
    return g;
  };
  const row = (label, current, ...controls) => el('div', { class: 'view-row' },
    el('div', { class: 'search-label' }, label, current ? el('span', { class: 'view-current' }, current) : null),
    el('div', { class: 'view-controls' }, controls));

  const tableView = ctx.tableView;
  const layout = group('Layout', [
    ['nested', 'btn-nested', 'Nested', 'Nested: Ongoing and Project rows with their tasks beneath them'],
    ['flat', 'btn-flat', 'Flat', 'Flat: tasks only, with their Ongoing/Project as columns'],
  ], ctx.flat ? 'flat' : 'nested', true, (v) => ctx.setFlat(v === 'flat'));
  const width = group('Width', [
    ['wide', 'btn-wide', 'Wide', tableView ? 'Wide: the table uses the full width of the window' : 'Width applies to the Table view'],
    ['narrow', 'btn-narrow', 'Narrow', tableView ? 'Narrow: constrain the table width on wide screens' : 'Width applies to the Table view'],
    ['multicol', 'btn-multicol', 'Columns', tableView ? 'Columns: on a very wide window the table continues in a second (third, ...) column beside the first, as many as fit' : 'Width applies to the Table view'],
  ], ctx.width, tableView, ctx.setWidth);
  // How many columns (a preference), beside the Width group while Columns is on.
  let count = null;
  if (ctx.width === 'multicol' && tableView) {
    count = el('select', {
      id: 'multicol-count', class: 'multicol-count', 'aria-label': 'Number of columns',
      title: 'Number of columns: as many as fit the window comfortably, or a fixed number (the columns are squeezed to make room, down to about 60% of their width; past that, as many as fit)',
      onChange: () => pick(() => ctx.setColumnCount(count.value)),
    }, el('option', { value: 'auto', selected: ctx.columnCount === 'auto' ? true : null }, 'Auto'));
    for (let n = 2; n <= 6; n++) count.append(el('option', { value: String(n), selected: ctx.columnCount === String(n) ? true : null }, `${n} columns`));
  }
  // History: done and cancelled items closed longer ago than Settings keeps
  // them are left out of every view (filters.js isRetained) until this is on.
  const history = el('button', {
    type: 'button', id: 'btn-history', class: ctx.history ? 'active' : '', 'aria-pressed': ctx.history ? 'true' : 'false', 'aria-label': 'History',
    title: ctx.historyHint,
    onClick: () => pick(() => ctx.setHistory(!ctx.history)),
  }, icon('clock'));

  panel.append(
    row('Layout', ctx.flat ? 'Flat' : 'Nested', layout),
    row('Width', tableView ? WIDTH_NAME[ctx.width] : 'Table view only', width, count),
    row('History', ctx.history ? 'On' : 'Off', history),
    el('p', { class: 'colors-note' }, ctx.historyHint),
    // Sort, Columns and Colours: each a heading that opens its choices
    // beneath it (one at a time), drawn by sort.js, columns.js and colors.js.
    el('div', { class: 'view-sections' }, ctx.sections),
  );
  // Lit while anything is other than as it comes: History, a sort, a hidden column, the colours.
  if (ctx.sections.some((s) => s.querySelector('.menu-wrap > button.active'))) btn.classList.add('active');
  slot.replaceChildren(el('div', { class: 'menu-wrap' }, btn, panel));
  installListeners();
  if (open) place();

  function setOpen(v) {
    open = v;
    panel.hidden = !v;
    btn.setAttribute('aria-expanded', v ? 'true' : 'false');
    if (v) place();
  }
  // The panel ends at its button's right edge; on a narrow window, where the
  // bar wraps and the button can be near the left edge, it is moved right
  // far enough to stay inside the window.
  function place() {
    panel.style.right = '';
    const left = panel.getBoundingClientRect().left;
    if (left < 8) panel.style.right = `${left - 8}px`;
  }
}

function installListeners() {
  if (listeners) return;
  listeners = true;
  const close = () => {
    open = false;
    const p = document.getElementById('view-panel'); if (p) p.hidden = true;
    const b = document.getElementById('btn-view'); if (b) b.setAttribute('aria-expanded', 'false');
  };
  document.addEventListener('click', (e) => { if (open && !e.target.closest('.view-slot')) close(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && open) close(); });
}
