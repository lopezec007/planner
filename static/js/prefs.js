// Per-user preferences (view, Flat, Narrow, collapsed parents, sort, bar
// colours, colour-coding by Ongoing/Project, the filters, the scratch pad's
// shape...).
//
// They belong to whoever is logged in to Burrow (the shell's current user)
// and live on the server (GET/PATCH api/users/{id}/prefs), so they follow the
// user to any browser. Only when they cannot be loaded does the page fall
// back to values kept in this browser's localStorage, so it stays usable.
//
//   await prefs.load(userId)       load the user's values (null = this browser's)
//   prefs.get(key)                 current value (string; defaults applied)
//   prefs.getJSON(key)             parsed JSON value (defaults applied)
//   await prefs.set(key, value)    persist one value (string or JSON-able)
//   await prefs.setMany({key: value})  persist several at once, in one request
//   prefs.account                  the user they are loaded for, or null
//
// Values are strings on the wire, like app settings. Saving never blocks the
// UI: the in-memory value changes at once and the write happens afterwards;
// a failed server write is reported with a toast.

import { api } from './api.js';
import { toast } from './util.js';

export const PREF_DEFAULTS = {
  view: 'table',          // table | timeline | matrix: the view the page opens on (the last one shown)
  narrow: '0',            // 0 | 1: constrain the table width on wide screens
  multicol: '0',          // 0 | 1: the table continues in further columns beside the first when the window has room
  multicol_count: 'auto', // how many: auto (as many as fit) | 2..6 (as far as the window has room for them)
  flat: '0',              // 0 | 1: tasks only, parent key/title as columns
  collapsed: '[]',        // JSON array of parent ids whose tasks are hidden
  sort: '[]',             // JSON array of { key, dir } (empty = user-defined order)
  blocked_last: '0',      // 0 | 1: blocked items sink to the bottom regardless of sort
  closed_last: '0',       // 0 | 1: done/cancelled items sink to the bottom (below blocked ones)
  bar_color: 'assignee',  // assignee | owner | importance | urgency | combo | parent
  hidden_cols: '[]',      // JSON array of hidden table columns (columns.js)
  // Colour-coding by Ongoing/Project (colors.js): the items' own colours are
  // shared by everyone; whether and where they show is per user.
  parent_colors: 'custom', // custom: a parent row shows its own colour when set | type: always the type colour
  task_colors: 'type',     // type: the Task tint from Settings | parent: the task's Ongoing/Project colour
  point_color: 'assignee', // Matrix points: assignee | owner | parent
  filters: '',             // JSON of the Filters panel criteria (search.js), '' = the Active template
  matrix_labels: 'key',    // Matrix point labels: key | title
  matrix_size: 'effort',   // Matrix dot size: effort (shows the task's effort) | same (every dot alike)
  matrix_hide_closed: '0', // Matrix: 1 leaves done/cancelled tasks out of the plot (they are drawn faintly otherwise)
  history: '0',            // 1: done/cancelled items show however long ago they were closed (filters.js isRetained)
  // The scratch pad panel (scratch.js): open, width in px, the global pane's
  // share of the height in percent, and line wrapping.
  scratch_open: '0',
  scratch_width: '320',
  scratch_split: '50',
  scratch_wrap: '1',
};

const LOCAL_PREFIX = 'planner.pref.';

const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch {} },
};

function localValues() {
  const out = {};
  for (const key of Object.keys(PREF_DEFAULTS)) {
    const v = store.get(LOCAL_PREFIX + key);
    if (v != null) out[key] = v;
  }
  return out;
}

export const prefs = {
  account: null,
  values: {},

  /** Load the preferences of user `userId` (null: this browser's own). */
  async load(userId) {
    this.account = userId ?? null;
    this.values = this.account == null ? localValues() : await api.getUserPrefs(this.account);
  },

  get(key) {
    const v = this.values[key];
    return v == null || v === '' ? PREF_DEFAULTS[key] : v;
  },

  getJSON(key) {
    try { return JSON.parse(this.get(key)); } catch { return JSON.parse(PREF_DEFAULTS[key]); }
  },

  /** Set one preference; the value is applied at once and saved in the background. */
  set(key, value) {
    const v = typeof value === 'string' ? value : JSON.stringify(value);
    if (this.values[key] === v) return Promise.resolve();
    this.values[key] = v;
    if (this.account == null) { store.set(LOCAL_PREFIX + key, v); return Promise.resolve(); }
    // The local value is kept as the truth: two quick saves answer in order
    // with maps that may each lack the other's change, so the responses are
    // not copied back.
    return api.updateUserPrefs(this.account, { [key]: v })
      .then(() => {})
      .catch((e) => toast(`Could not save your preference: ${e.message}`));
  },

  /** Set several preferences (a bookmark applied): applied at once, saved
   *  in the background together. */
  setMany(values) {
    const changed = {};
    for (const [key, value] of Object.entries(values)) {
      const v = typeof value === 'string' ? value : JSON.stringify(value);
      if (this.values[key] === v) continue;
      this.values[key] = v;
      changed[key] = v;
    }
    if (!Object.keys(changed).length) return Promise.resolve();
    if (this.account == null) { for (const [k, v] of Object.entries(changed)) store.set(LOCAL_PREFIX + k, v); return Promise.resolve(); }
    return api.updateUserPrefs(this.account, changed)
      .then(() => {})
      .catch((e) => toast(`Could not save your preferences: ${e.message}`));
  },
};
