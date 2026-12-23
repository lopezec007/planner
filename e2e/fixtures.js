// What every spec starts from: `test` and `expect` (import them from here,
// not from @playwright/test), who is using the app, and their preferences.
//
// Nobody logs in to Planner itself (the Burrow portal does that, and its own
// tests cover it): here the binary is told who every request is from. The
// tests' pages and `request` talk to an instance running as Evan; a second
// instance on the same database runs as Sam (playwright.config.js).
//
// The preferences (view, Flat, sort, filters, the scratch pad's shape...)
// and the bookmarked views belong to the user and live on the server, so a
// test would inherit what the one before it left behind: `test` here puts
// Evan's preferences back to the defaults, and deletes his bookmarks,
// before each test.
//
// become(page, 'Sam') makes a page Sam's: from then on everything the page's
// browser asks Evan's instance for is answered by Sam's instead (the address
// bar, and so every relative goto, stays the same), which is what picking
// another account used to do. become(page, 'Evan') undoes it. Reload or
// navigate afterwards for the app to follow. The `request` fixture is not
// affected: it is always Evan; asSam(request) asks as Sam.
import { test as base, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';

export { expect };

const EVAN = () => new URL(process.env.PLANNER_E2E_BASE).origin;
const SAM = () => new URL(process.env.PLANNER_E2E_SAM_BASE).origin;

const isEvan = (url) => url.origin === EVAN();
const toSam = (route) => route.continue({ url: route.request().url().replace(EVAN(), SAM()) });

export async function become(page, name) {
  const context = page.context();
  await context.unroute(isEvan, toSam);
  if (name === 'Sam') await context.route(isEvan, toSam);
  else if (name !== 'Evan') throw new Error(`become: no instance runs as ${name} (Evan and Sam do)`);
}

/** The API as Sam: asSam(request).get('/api/me'). */
export function asSam(request) {
  const url = (path) => SAM() + path;
  return {
    get: (path, opts) => request.get(url(path), opts),
    put: (path, opts) => request.put(url(path), opts),
    patch: (path, opts) => request.patch(url(path), opts),
    post: (path, opts) => request.post(url(path), opts),
    delete: (path, opts) => request.delete(url(path), opts),
  };
}

/** The preferences every user starts with (static/js/prefs.js PREF_DEFAULTS). */
export const PREF_DEFAULTS = {
  view: 'table', narrow: '0', multicol: '0', multicol_count: 'auto', flat: '0', collapsed: '[]', sort: '[]',
  blocked_last: '0', closed_last: '0', bar_color: 'assignee', hidden_cols: '[]', parent_colors: 'custom',
  task_colors: 'type', point_color: 'assignee', filters: '', matrix_labels: 'key', matrix_size: 'effort',
  matrix_hide_closed: '0', history: '0', scratch_open: '0', scratch_width: '320', scratch_split: '50', scratch_wrap: '1',
};

/** Users by name: {Evan: {id, name, color, short, hotkey, ...}, Sam: ..., Alex: ...}. */
export async function users(request) {
  const out = {};
  for (const u of await (await request.get('/api/users')).json()) out[u.name] = u;
  return out;
}

/** Put the preferences of the user an API speaks for (request: Evan; asSam(request): Sam) back to the defaults. */
export async function resetPrefs(api, patch = {}) {
  const me = (await (await api.get('/api/me')).json()).user;
  const res = await api.patch(`/api/users/${me.id}/prefs`, { data: { ...PREF_DEFAULTS, ...patch } });
  if (!res.ok()) throw new Error(`reset preferences of ${me.name}: ${res.status()} ${await res.text()}`);
  return me;
}

/** Delete every bookmark of the user an API speaks for. */
export async function clearBookmarks(api) {
  const me = (await (await api.get('/api/me')).json()).user;
  for (const b of await (await api.get(`/api/users/${me.id}/bookmarks`)).json()) {
    const res = await api.delete(`/api/users/${me.id}/bookmarks/${b.id}`);
    if (!res.ok()) throw new Error(`delete bookmark ${b.id} of ${me.name}: ${res.status()}`);
  }
  return me;
}

/** The preferences of the user an API speaks for. */
export async function prefsOf(api) {
  const me = (await (await api.get('/api/me')).json()).user;
  return (await api.get(`/api/users/${me.id}/prefs`)).json();
}

/** Go to a view by the title bar's navigation ('table', 'timeline' or
 *  'matrix') and wait until it is drawn: a view is a page of its own, shown
 *  a moment after the click, not in it. */
export async function openView(page, name) {
  await page.locator(`#nav a[href="#/${name}"]`).click();
  await page.locator(`#main > [data-view="${name}"]`).waitFor();
}

/** Add a blank Ongoing or Project row: the New button's menu ('ongoing' or 'project'). */
export async function addRow(page, type) {
  await page.locator('#btn-new').click();
  await page.locator(`#btn-new-${type}`).click();
}

// The View menu at the end of the title bar (static/js/viewmenu.js) holds
// Nested | Flat, Wide | Narrow | Columns, the number of columns and History.
// Its controls are in the page while it is shut (their state can be read),
// but have to be shown to be clicked; a choice shuts it again.

export async function openViewMenu(page) {
  const panel = page.locator('#view-panel');
  if (!(await panel.isVisible())) await page.locator('#btn-view').click();
  await expect(panel).toBeVisible();
}

/** Click one of the View menu's buttons ('#btn-flat', '#btn-history', ...). */
export async function pickView(page, selector) {
  await openViewMenu(page);
  await page.locator(selector).click();
  await expect(page.locator('#view-panel')).toBeHidden();
}

/** Click something in the View menu that leaves it open: the heading of its
 *  Sort, Columns or Colours section ('#btn-sort', ...), which opens or shuts
 *  that section. */
export async function viewClick(page, selector) {
  await openViewMenu(page);
  await page.locator(selector).click();
}

// The Filters panel. There are no filter buttons beside it any more (the
// Active, Backlog and Ideas templates of earlier versions): a test that
// wants those filters sets them here, as a user would.

export async function openFilters(page) {
  const panel = page.locator('#search-panel');
  if (!(await panel.isVisible())) await page.locator('#btn-filters').click();
  await expect(panel).toBeVisible();
}

export const STATUSES = ['idea', 'backlog', 'todo', 'in-progress', 'validating', 'done', 'cancelled'];

/** A status chip of the Filters panel (attached also while the panel is shut). */
export const statusChip = (page, status) => page.locator(`#search-panel [data-search-key="status:${status}"]`);

/** Expect the status filter to be exactly these statuses. */
export async function expectStatuses(page, statuses) {
  for (const s of STATUSES) await expect(statusChip(page, s), s).toHaveAttribute('aria-pressed', statuses.includes(s) ? 'true' : 'false');
}

/** Set the status filter to exactly these statuses in the Filters panel,
 *  with "or closed within" (a number of days, '' for none) and "Hide
 *  Ongoing and Project rows with no matching tasks"; the panel is shut
 *  again afterwards. The other filters and the search text stay. */
export async function filterStatuses(page, statuses, { closedWithin = '', hideEmpty = false } = {}) {
  await openFilters(page);
  for (const s of STATUSES) {
    const chip = statusChip(page, s);
    const want = statuses.includes(s) ? 'true' : 'false';
    if ((await chip.getAttribute('aria-pressed')) !== want) await chip.click();
    await expect(chip).toHaveAttribute('aria-pressed', want);
  }
  const days = page.locator('#search-panel [data-search-key="recentDays"]');
  if ((await days.inputValue()) !== String(closedWithin)) {
    await days.fill(String(closedWithin));
    await days.press('Enter');
    await expect(page.locator('#search-panel [data-search-key="recentDays"]')).toHaveValue(String(closedWithin));
  }
  const hide = page.locator('#search-panel [data-search-key="hideEmpty"]');
  if ((await hide.isChecked()) !== hideEmpty) await hide.click();
  await expect(page.locator('#search-panel [data-search-key="hideEmpty"]')).toBeChecked({ checked: hideEmpty });
  await page.keyboard.press('Escape');
  await expect(page.locator('#search-panel')).toBeHidden();
}

/** The statuses of the filter templates of earlier versions (static/js/filters.js
 *  PRESETS): what the old #/active, #/backlog and #/ideas addresses still set. */
export const TEMPLATE = { active: ['todo', 'in-progress', 'validating'], backlog: ['backlog'], ideas: ['idea'] };

/** Expect the status filter to be exactly that of these templates together. */
export const expectTemplate = (page, ...names) => expectStatuses(page, names.flatMap((n) => TEMPLATE[n]));

/** The filters a user starts with (once the Active template): open work,
 *  what was closed within the closed_days setting (`days`), no empty parents. */
export const startingFilters = (page, days = 14) => filterStatuses(page, ['todo', 'in-progress', 'validating'], { closedWithin: days || '', hideEmpty: true });

/** Answer the dialog that is asking (Delete…): click its action. */
export const confirm = (page, label = 'Delete') => page.locator('.modal-foot button', { hasText: label }).click();

export const test = base.extend({
  // Evan's preferences are the defaults, and he has no bookmarks, when a test starts.
  cleanPrefs: [async ({ request }, use) => { await resetPrefs(request); await clearBookmarks(request); await use(); }, { auto: true }],
});

// Users are the portal's, so Planner's API cannot add one (405): a test that
// needs a fourth user, or a virtual one, writes it where the portal would,
// into the database's core schema, with psql.

const sql = (text) => execFileSync('psql', [process.env.PLANNER_E2E_DATABASE_URL, '-v', 'ON_ERROR_STOP=1', '-qAt', '-c', text], { encoding: 'utf8' }).trim();
const quote = (s) => `'${String(s).replace(/'/g, "''")}'`;

export const coreUsers = {
  /** Add a user as the portal would; {virtual: true} for one that cannot log in. Returns its id. */
  add: (name, { virtual = false, color = null } = {}) => Number(sql(
    `INSERT INTO core.Users (Name, Color, Is_Virtual) VALUES (${quote(name)}, ${color ? quote(color) : 'NULL'}, ${virtual}) RETURNING ID`)),
  /** Change a user's name or colour as the portal would. */
  update: (id, { name, color }) => {
    if (name != null) sql(`UPDATE core.Users SET Name = ${quote(name)} WHERE ID = ${Number(id)}`);
    if (color != null) sql(`UPDATE core.Users SET Color = ${quote(color)} WHERE ID = ${Number(id)}`);
  },
  /** Remove a user (and the items' references to it). */
  remove: (name) => {
    sql(`UPDATE planner.Items SET Owner_ID = NULL WHERE Owner_ID IN (SELECT ID FROM core.Users WHERE Name = ${quote(name)});
         UPDATE planner.Items SET Assignee_ID = NULL WHERE Assignee_ID IN (SELECT ID FROM core.Users WHERE Name = ${quote(name)});
         DELETE FROM core.Users WHERE Name = ${quote(name)}`);
  },
};

// An item closed long ago: the status history is written where the server
// would, also with psql.

/** Make an item's closing (the newest entry of its status history, which is
 *  what closed_at is) `days` days old, as if it had been closed then. */
export function closedDaysAgo(itemId, days) {
  sql(`UPDATE planner.Status_History SET Changed_UTC = (now() AT TIME ZONE 'UTC')::timestamp(0) - make_interval(days => ${Number(days)})
       WHERE ID = (SELECT MAX(ID) FROM planner.Status_History WHERE Item_ID = ${Number(itemId)})`);
}
