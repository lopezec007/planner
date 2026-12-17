// Planner's entry point. The shell (the title bar, the hash router and page
// lifecycle, the current user, the way to the other apps) is Burrow's
// (../_ui/js/shell.js); this file says what Planner's pages are and what has
// to be loaded before the first of them shows.
//
// The pages are the three views of the same items (pages/items.js) and
// Settings behind the gear (pages/settings.js):
//
//   #/table      every column, editable in place
//   #/timeline   a Gantt chart beside the titles
//   #/matrix     tasks plotted by urgency and importance
//   #/settings   options, colours, what the levels mean, the users' chips
//
// In the title bar's navigation the three views are icons (viewIcons, below);
// their names are the links' labels and tooltips, and the browser tab's title.
//
// An address without a page opens the view shown last (the `view`
// preference). The addresses of earlier versions still work: #/active,
// #/backlog, #/ideas and #/all (or #/everything) set the filters those
// buttons once did (filters.js PRESETS; bookmarks do that job now) and show
// the items, #/users is the Users section of Settings. #/view/<id>
// applies one of the user's bookmarks (bookmarks.js) and shows its view.
//
// The account is whoever is logged in to Burrow (the portal tells the server,
// the server tells the page: GET api/me). The view, Flat, the table width,
// collapsed parents, the sort order, the filters, the colour choices and the
// scratch pad's shape are that user's preferences (prefs.js), kept on the
// server so they follow the user to any browser.
//
// An edit in progress (a new row, an open title/date/description editor) is
// protected: going to Settings shows a snack and stays put, and leaving the
// page asks first.

import { startApp } from '../_ui/js/shell.js';
import { undo } from './api.js';
import { state, load } from './state.js';
import { applyPreset, restoreFilters, persistFilters } from './search.js';
import { svg, toast } from './util.js';
import { icon } from './icons.js';
import { discardNew } from './cells.js';
import { prefs } from './prefs.js';
import { startRealtime } from './realtime.js';
import { initScratch } from './scratch.js';
import { loadBookmarks, bookmarkById, applyBookmark } from './bookmarks.js';
import { reload, rerender, isEditing, applySettings, VIEWS } from './core.js';

const VIEW_LABEL = { table: 'Table', timeline: 'Timeline', matrix: 'Matrix' };
const VIEW_HINT = {
  table: 'Table: every column, editable in place',
  timeline: 'Timeline: the items as bars over time, beside their titles',
  matrix: 'Matrix: tasks plotted by urgency and importance',
};
const LEGACY_FILTER_ROUTES = { active: 'active', backlog: 'backlog', ideas: 'ideas', all: 'all', everything: 'all', home: 'active' };

/** The tick beside the name: white on the app's blue, as the favicon. */
function tick() {
  return svg('svg', { class: 'brand-tick', viewBox: '0 0 16 16', width: 20, height: 20, 'aria-hidden': 'true', focusable: 'false' },
    svg('rect', { width: '16', height: '16', rx: '3', fill: '#4e79a7' }),
    svg('path', { d: 'M4 8.5l2.5 2.5L12 5.5', stroke: '#fff', 'stroke-width': '2', fill: 'none' }));
}

/** The view the page opens on: the one shown last. */
const lastView = () => (VIEWS.includes(prefs.get('view')) ? prefs.get('view') : 'table');

const routeOf = (hash) => hash.replace(/^#\/?/, '').split('?')[0];

/** A bookmark's address: #/view/<id>. Its id, or null. */
const bookmarkRoute = (path) => /^view\/(\d+)$/.exec(path)?.[1] ?? null;

/** Apply the bookmark the address names and return the view to show; one
 *  that is not the user's (deleted, or another's) says so and leaves things
 *  as they are. */
function openBookmark(id) {
  const b = bookmarkById(id);
  if (!b) {
    toast('That bookmark is not one of yours, or it has been deleted', { info: true });
    return lastView();
  }
  return applyBookmark(b);
}

// In-app navigation away from the items (the gear, an old filter address)
// waits for an edit in progress: the hash is put back and a snack says how to
// finish. Putting it back fires a second hashchange, which is swallowed too.
// (Registered before the shell's own listener, which it keeps from running.)
// Going from one view to another keeps the new row being typed, as it always
// did.
const EDIT_IN_PROGRESS = 'Finish (Enter) or discard (Escape) the edit first';
let restoringHash = null;
window.addEventListener('hashchange', (e) => {
  if (restoringHash != null && location.hash === restoringHash) { restoringHash = null; e.stopImmediatePropagation(); return; }
  restoringHash = null;
  const from = routeOf(new URL(e.oldURL).hash), to = routeOf(location.hash);
  if (VIEWS.includes(from) && VIEWS.includes(to)) return;
  if (isEditing()) {
    toast(EDIT_IN_PROGRESS, { info: true });
    restoringHash = new URL(e.oldURL).hash;
    location.hash = restoringHash;
    e.stopImmediatePropagation();
    return;
  }
  discardNew();
  // A bookmark opened while a view is on screen: applied here, and when it
  // is of the view on screen that view is drawn again where it stands (as
  // below); another view is the shell's to show, at its own address.
  const bookmark = bookmarkRoute(to);
  if (ready && bookmark != null) {
    const view = openBookmark(bookmark);
    history.replaceState(null, '', `#/${view}`);
    if (view === from) { rerender(); e.stopImmediatePropagation(); }
    return;
  }
  // An old filter address (or the bare #/) typed while a view is on screen
  // changes the filters of that view where it stands: the page is not shown
  // anew, so nothing blinks and the scroll position stays.
  const legacy = Object.prototype.hasOwnProperty.call(LEGACY_FILTER_ROUTES, to);
  if (ready && VIEWS.includes(from) && (to === '' || legacy)) {
    if (legacy) { applyPreset(LEGACY_FILTER_ROUTES[to]); persistFilters(); }
    history.replaceState(null, '', `#/${from}`);
    rerender();
    e.stopImmediatePropagation();
  }
});
// Leaving the page (reload, close, another site) asks first while editing.
window.addEventListener('beforeunload', (e) => {
  if (!isEditing()) return;
  e.preventDefault();
  e.returnValue = EDIT_IN_PROGRESS; // older browsers want a string; the text itself is not shown
});

// Ctrl+Z / Cmd+Z undoes the last change made in this browser session, unless
// the focus is in a text field (where the browser's own undo applies).
document.addEventListener('keydown', async (e) => {
  if (!(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== 'z') return;
  const a = document.activeElement;
  const textual = a && (a.tagName === 'TEXTAREA' || a.isContentEditable
    || (a.tagName === 'INPUT' && ['text', 'search', 'number', 'date', 'color'].includes(a.type)));
  if (textual) return;
  e.preventDefault();
  try {
    const label = await undo();
    if (!label) { toast('Nothing to undo', { info: true }); return; }
    toast(`Undid ${label}`, { info: true });
    await reload();
  } catch (err) {
    toast(`Undo failed: ${err.message}`);
    await reload();
  }
});

let ready = false; // the data and the preferences are loaded (init is done)

const viewPage = (view) => ({
  route: view, label: VIEW_LABEL[view],
  load: () => import('./pages/items.js').then((m) => ({ mount: (ctx) => m.mount(ctx, view) })),
});

startApp({
  name: 'planner',
  title: 'Planner',
  tagline: 'Ongoing work, projects and their tasks',
  icon: tick,
  pages: [
    ...VIEWS.map(viewPage),
    { route: 'settings', label: 'Settings', load: () => import('./pages/settings.js'), gear: true },
  ],
  defaultRoute: 'table',
  // The addresses of earlier versions. (Before the preferences are loaded
  // nothing is rewritten: a filter template applied then would be lost.)
  rewriteHash(raw) {
    if (!ready) return raw;
    const path = raw.split('?')[0];
    if (path === '') return lastView();
    if (path === 'users') return 'settings?section=users';
    if (bookmarkRoute(path) != null) return openBookmark(bookmarkRoute(path));
    if (Object.prototype.hasOwnProperty.call(LEGACY_FILTER_ROUTES, path)) {
      applyPreset(LEGACY_FILTER_ROUTES[path]);
      persistFilters();
      return lastView();
    }
    return raw;
  },
  async init({ user }) {
    await load(); // the users, the items, the settings and the version, into `state`
    try {
      await prefs.load(user.id);
    } catch (e) {
      // The items are there; fall back to this browser's preferences.
      toast(`Could not load your preferences: ${e.message}`);
      await prefs.load(null);
    }
    restoreFilters();
    try {
      await loadBookmarks(prefs.account);
    } catch (e) {
      toast(`Could not load your bookmarks: ${e.message}`);
      await loadBookmarks(null);
    }
    applySettings();
    initScratch(user);
    ready = true;
    // No page named: the view shown last (the shell would go to the Table).
    if (routeOf(location.hash) === '') history.replaceState(null, '', `#/${lastView()}`);
    // Changes made elsewhere (another browser, the Android app) arrive as
    // server events; the page reloads itself once no edit is in progress here.
    startRealtime({ reload, busy: isEditing });
  },
  version: () => state.version,
  // A person's colour everywhere in Planner: the one the users list gives (never empty).
  userColor: (user) => state.usersById.get(user.id)?.color || null,
});

// The views in the navigation are icons, the same ones the bookmarks show
// their view with. The shell writes each link as its page's label, anew for
// every page shown (the label is also the tab's title, so it stays a word);
// the word is swapped for the icon here each time, and kept as the link's
// name for assistive technology and as its tooltip.
function viewIcons(nav) {
  for (const a of nav.querySelectorAll('a')) {
    const view = routeOf(a.getAttribute('href') || '');
    if (!VIEWS.includes(view) || a.classList.contains('nav-icon')) continue;
    a.classList.add('nav-icon');
    a.setAttribute('aria-label', VIEW_LABEL[view]);
    a.title = VIEW_HINT[view];
    a.dataset.view = view;
    a.replaceChildren(icon(view));
  }
}
const nav = document.getElementById('nav'); // there once startApp has been called
if (nav) {
  new MutationObserver(() => viewIcons(nav)).observe(nav, { childList: true });
  viewIcons(nav);
}
