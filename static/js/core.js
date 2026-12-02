// What the pages share: loading the data, drawing the page that is showing
// again when it changed, and knowing whether an edit is in progress.
//
// The shell (../_ui/js/shell.js) mounts one page at a time; the page hands
// its render function to setRenderer() while it is mounted. reload() fetches
// everything again (users, items, settings) and calls it, which is what a
// save, an undo and a change made elsewhere (realtime.js) all end in.

import { updateUser, currentUser } from '../_ui/js/shell.js';
import { state, load } from './state.js';
import { draft } from './cells.js';
import { toast, contrastText } from './util.js';

/** The views of the items: each is a page (app.js). */
export const VIEWS = ['table', 'timeline', 'matrix'];

let renderer = null;

/** The mounted page's render function (null when it is unmounted). */
export function setRenderer(fn) { renderer = fn; }

/** Draw the page that is showing again from the state in memory. */
export function rerender() { if (renderer) renderer(); }

/** True while an edit is in progress on a planner page: an unsaved new
 *  row, or an open text editor (title, date, description) on a saved row.
 *  Pickers (owner, assignee, status) do not count: closing them loses
 *  nothing. Navigation and remote refreshes wait for it to finish. */
export function isEditing() {
  if (draft.item) return true;
  return !!document.querySelector('#main .row[data-id] .title-input, #main .row[data-id] .date-input, #main .row[data-desc-for] .desc-textarea');
}

// Row tint colours come from Settings; an empty colour means no tint.
export function applySettings() {
  const root = document.documentElement.style;
  const s = state.settings || {};
  root.setProperty('--row-ongoing', s.color_ongoing || 'transparent');
  root.setProperty('--row-project', s.color_project || 'transparent');
  root.setProperty('--row-task', s.color_task || 'transparent');
  for (const [key, v] of [['warn', s.hl_warn_color], ['alert', s.hl_alert_color]]) {
    if (!v) continue;
    root.setProperty(`--hl-${key}`, v);
    root.setProperty(`--hl-${key}-fg`, contrastText(v));
  }
}

/** The users are Burrow's: when the logged-in one was renamed or recoloured
 *  there, the title bar's user menu follows. */
function syncUser() {
  const me = currentUser();
  const u = me && state.usersById.get(me.id);
  if (u && (u.name !== me.name || u.color !== me.color)) updateUser({ name: u.name, color: u.color });
}

/** Fetch everything again and draw the page that is showing. */
export async function reload() {
  try {
    await load();
  } catch (e) {
    if (e.status !== 401) toast(`Failed to load: ${e.message}`);
    return;
  }
  applySettings();
  syncUser();
  rerender();
}
