// The Users section of Settings: everyone work can be given to, and how each
// shows in the Owner and Assignee columns.
//
// renderUsers(box, ctx)   ctx = { reload() } reloads state and re-renders.
//
// The users are Burrow's: who exists, their names and colours, and who is
// virtual (an owner that is not a person, such as a household: it cannot log
// in, but can own work or have it assigned like anyone else) are shown here
// and changed in the portal, which the note links to when there is one.
// Planner's own are the two things beside each name: the chip's label (1 to 3
// characters; Enter or blur saves) and a letter key (or none: pressing it in
// an Owner or Assignee cell sets that user, see cells.js userControl).

import { portalReady, portalURL } from '../_ui/js/shell.js';
import { api } from './api.js';
import { state } from './state.js';
import { el, toast, contrastText } from './util.js';

function chip(label, name, color) {
  return el('span', { class: 'chip colored', style: { background: color, color: contrastText(color) }, title: name }, label);
}

export const SHORT_MAX = 3;

const COLS = '148px minmax(140px, 1fr) 56px 124px';

function userRow(u, ctx) {
  const preview = chip(u.short || u.name, u.name, u.color);

  // The chip label: up to SHORT_MAX characters; Enter or blur saves.
  const short = el('input', {
    type: 'text', class: 'cell-input user-short', value: u.short || '', maxlength: String(SHORT_MAX), 'aria-label': `Chip label of ${u.name}`,
    title: `The label on ${u.name}'s chip (1 to ${SHORT_MAX} characters)`, autocomplete: 'off', spellcheck: 'false',
    onInput: () => { preview.textContent = short.value.trim() || u.short; },
    onChange: async () => {
      const next = short.value.trim();
      if (!next || [...next].length > SHORT_MAX) { short.value = u.short; preview.textContent = u.short; toast(`The chip label must be 1 to ${SHORT_MAX} characters.`); return; }
      if (next === u.short) { short.value = u.short; return; }
      try {
        await api.updateUser(u.id, { short: next });
        await ctx.reload();
      } catch (err) {
        short.value = u.short;
        preview.textContent = u.short;
        toast(err.message);
      }
    },
    onKeydown: (e) => { if (e.key === 'Escape') { short.value = u.short; preview.textContent = u.short; short.blur(); } if (e.key === 'Enter') short.blur(); },
  });

  // The hotkey: one letter (shown upper-case, stored lower-case) or empty for
  // none; Enter or blur saves. The server refuses a letter another user has.
  const shown = (u.hotkey || '').toUpperCase();
  const hotkey = el('input', {
    type: 'text', class: 'cell-input user-hotkey', value: shown, maxlength: '1', placeholder: '–', 'aria-label': `Hotkey of ${u.name}`,
    title: `A letter key that sets ${u.name} as Owner or Assignee when pressed in that cell (empty for none)`, autocomplete: 'off', spellcheck: 'false',
    onFocus: () => hotkey.select(), // so the next key replaces the letter
    onChange: async () => {
      const next = hotkey.value.trim().toLowerCase();
      if (next === (u.hotkey || '')) { hotkey.value = shown; return; }
      if (next && !/^\p{L}$/u.test(next)) { hotkey.value = shown; toast('The key must be a single letter.'); return; }
      try {
        await api.updateUser(u.id, { hotkey: next });
        await ctx.reload();
      } catch (err) {
        hotkey.value = shown;
        toast(err.message);
      }
    },
    onKeydown: (e) => { if (e.key === 'Escape') { hotkey.value = shown; hotkey.blur(); } if (e.key === 'Enter') hotkey.blur(); },
  });

  return el('div', { class: 'row user-row', dataset: { userId: u.id, name: u.name } },
    el('div', { class: 'user-preview' }, preview, short),
    el('div', { class: 'user-name-cell' },
      el('span', { class: 'user-name' }, u.name),
      u.is_virtual ? el('span', { class: 'chip small user-virtual', title: 'A virtual user: an owner that is not a person. It cannot log in, but can own work or have it assigned.' }, 'virtual') : null),
    el('div', { class: 'user-key' }, hotkey),
    el('div', { class: 'user-color' }, el('span', { class: 'dot', style: { background: u.color } }), el('span', { class: 'mono user-hex' }, u.color)),
  );
}

export function renderUsers(box, ctx) {
  // Where the users themselves are changed: shown once the portal is known to be there.
  const link = el('a', { class: 'manage-link', href: portalURL('#/users'), hidden: true }, 'Manage users in Burrow');
  portalReady().then((there) => { link.hidden = !there; });

  const table = el('div', { class: 'table static-header user-table' },
    el('div', { class: 'row header' },
      el('div', { title: 'How the user shows in the Owner and Assignee columns: click the label to change it' }, 'Chip'),
      el('div', {}, 'Name'),
      el('div', { title: 'The letter key that sets this user as Owner or Assignee' }, 'Key'),
      el('div', {}, 'Colour')),
    state.users.map((u) => userRow(u, ctx)));
  table.style.setProperty('--cols', COLS);

  box.replaceChildren(
    el('p', { class: 'hint' }, 'Everyone work can be given to. A user shows in the Owner and Assignee columns as a chip in their colour: click its label here to change it (1 to 3 characters). A user can also be given a letter key: in the table, press it in an Owner or Assignee cell (click the cell or Tab to it) to set that user; Backspace clears the cell. A virtual user is an owner that is not a person: it cannot log in, but work can be given to it like to anyone else.'),
    el('p', { class: 'hint notice manage-note' }, 'Users are managed in Burrow, for every app at once: names, colours, who is virtual, passwords.', ' ', link),
    el('div', { class: 'table-wrap user-list' }, table),
  );
}
