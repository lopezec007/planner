// Grouping of items for the table, the filter templates of earlier versions,
// and the rule that keeps old closed items out of view.
//
// allGroups() returns every live item as [{ parent, tasks }] in sort order.
// PRESETS are the criteria the Active, Backlog and Ideas buttons used to set
// (search.js): Active is still what a user who has never filtered starts
// with, and the old #/active, #/backlog and #/ideas addresses apply them.
// "No filters" shows all that the retention rule keeps.
//
// Retention: an item that is done or cancelled and was closed (closed_at,
// the newest entry of its status history) more than closedDays() days ago
// is not shown anywhere (Table, Timeline, Matrix, Flat, search results,
// parent rows' counts and effort sums, Timeline spans taken from tasks, the
// dependency and Move pickers) unless the user's History switch is on
// (the "history" preference). isRetained(item) is that rule; search.js
// applies it with the filters, and the rest ask it directly.

import { state, isClosed, withinLastDays } from './state.js';
import { prefs } from './prefs.js';

export function allGroups() {
  const groups = [];
  for (const it of state.items) {
    if (it.parent_id != null) continue;
    groups.push({ parent: it, tasks: (state.childrenOf.get(it.id) || []).slice() });
  }
  return groups;
}

/** How many days a done or cancelled item stays in view after it was
 *  closed, and the starting filters' window: the closed_days setting (0 =
 *  not at all; 14 until the settings have loaded). */
export function closedDays() {
  const v = state.settings?.closed_days;
  const n = v == null || v === '' ? NaN : Number(v);
  return Number.isInteger(n) && n >= 0 ? n : 14;
}

/** Whether History is on: closed items show however long ago they closed. */
export const historyOn = () => prefs.get('history') === '1';

/** False for an item the retention rule hides: done or cancelled, closed
 *  more than closedDays() days ago (or at a time not known), while History
 *  is off. Ongoing rows and open items are always kept. */
export function isRetained(it) {
  if (!isClosed(it.status) || historyOn()) return true;
  return withinLastDays(it.closed_at, closedDays());
}

/** A parent's live tasks that the retention rule keeps. */
export function retainedChildren(parentId) {
  return (state.childrenOf.get(parentId) || []).filter(isRetained);
}

// The filter templates of earlier versions (see the head of the file).
// `statuses` apply to each item's own status (Ongoing rows have none and are
// never excluded by it), `recentAuto` also admits items closed within the
// last closedDays() days, `types` restricts item types, and
// `hideEmptyParents` drops Ongoing/Project rows with no matching tasks.
export const PRESETS = {
  active: { statuses: ['todo', 'in-progress', 'validating'], recentAuto: true, types: [], hideEmptyParents: true },
  backlog: { statuses: ['backlog'], recentAuto: false, types: [], hideEmptyParents: false },
  ideas: { statuses: ['idea'], recentAuto: false, types: [], hideEmptyParents: false },
};
