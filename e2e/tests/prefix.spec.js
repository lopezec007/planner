// Under a prefix. Behind the Burrow portal Planner is not at / but at
// /planner/, and it does not know: every link, script, stylesheet, API
// request, the event stream and the attachment links are relative
// (static/index.html, static/js/api.js, realtime.js, cells.js).
// prefix-proxy.js mounts the app at /planner/ the way the portal does (the
// prefix stripped, nothing rewritten), answers the two portal addresses the
// title bar uses, and answers 404 to anything else outside the prefix, so a
// single address written with a leading slash shows up here as a failed
// request.
import { test, expect } from '../fixtures.js';

const BASE = () => process.env.PLANNER_E2E_PREFIX_BASE;
const PREFIX = '/planner/';

// Each page, and something on it that only shows once its data has arrived.
const PAGES = [
  ['table', '.table.items .row.task'],
  ['timeline', '.timeline-canvas .timeline-barwrap'],
  ['matrix', '#panel svg circle'],
  ['settings', '#settings-general'],
  ['settings?section=users', '.user-table .user-row[data-name="Evan"]'],
];

test('served under /planner/, every request stays under it and nothing fails: pages, the event stream, an attachment there and back', async ({ page, request }) => {
  const requests = [], failed = [], errors = [];
  // The one address above the prefix is the title bar's question to the portal ("../api/session").
  const portalProbe = (url) => new URL(url).pathname === '/api/session';
  page.on('request', (r) => { if (!r.url().startsWith('data:') && !r.url().startsWith('blob:')) requests.push(r.url()); });
  // (A request cut short by going on to the next page is not a failure.)
  const aborted = ['net::ERR_ABORTED', 'NS_BINDING_ABORTED'];
  page.on('requestfailed', (r) => { if (!aborted.includes(r.failure()?.errorText)) failed.push(`${r.method()} ${r.url()}: ${r.failure()?.errorText}`); });
  page.on('response', (r) => { if (r.status() >= 400) failed.push(`${r.status()} ${r.request().method()} ${r.url()}`); });
  page.on('pageerror', (e) => errors.push(String(e.stack || e)));
  page.on('console', (m) => { if (m.type() === 'error') errors.push(`console: ${m.text()} (${m.location().url})`); });

  // Without the trailing slash the proxy (like the portal) redirects to it.
  await page.goto(`${BASE()}/planner`);
  await expect(page).toHaveURL(`${BASE()}${PREFIX}#/table`);
  await expect(page.locator('#user-menu')).toHaveText('Evan');
  await expect(page.locator('#app-version')).toHaveText(/^v\d+\.\d+\.\d+$/);

  for (const [route, ready] of PAGES) {
    await page.goto(`${BASE()}${PREFIX}#/${route}`);
    await expect(page.locator(ready).first(), route).toBeVisible();
    expect(new URL(page.url()).pathname, route).toBe(PREFIX);
  }
  // Moving between pages by the title bar's own links stays inside too, and
  // so do the addresses of earlier versions.
  await page.locator('#nav a', { hasText: 'Timeline' }).click();
  await expect(page.locator('.timeline-canvas')).toBeVisible();
  await page.locator('#btn-settings').click();
  await expect(page.locator('.settings-page')).toBeVisible();
  await page.locator('.brand').click();
  await expect(page.locator('.table.items')).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(PREFIX);
  await page.goto(`${BASE()}${PREFIX}#/all`);
  await expect(page).toHaveURL(`${BASE()}${PREFIX}#/table`);
  await expect(page.locator('.row.task', { hasText: 'Clean gutters' })).toBeVisible();

  // The event stream comes through the prefix: a change made elsewhere (the
  // API, straight at the app) shows here without a reload.
  expect(requests.some((u) => new URL(u).pathname === `${PREFIX}api/events`), 'the event stream is asked for under the prefix').toBe(true);
  const gutters = (await (await request.get('/api/items')).json()).find((i) => i.title === 'Clean gutters');
  try {
    await request.patch(`/api/items/${gutters.id}`, { data: { title: 'Clean gutters (live)' } });
    await expect(page.locator(`.row[data-id="${gutters.id}"] .title-text`)).toHaveText('Clean gutters (live)');
  } finally {
    await request.patch(`/api/items/${gutters.id}`, { data: { title: 'Clean gutters' } });
  }
  await expect(page.locator(`.row[data-id="${gutters.id}"] .title-text`)).toHaveText('Clean gutters');

  // A change made through the page: the API is reached under the prefix as well.
  const row = page.locator(`.row[data-id="${gutters.id}"]`);
  const patched = page.waitForResponse((r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname === `${PREFIX}api/items/${gutters.id}`);
  await row.locator('.title-text').click();
  await row.locator('.title-input').fill('Clean the gutters');
  await row.locator('.title-input').press('Enter');
  expect((await patched).status()).toBe(200);
  await expect(row.locator('.title-text')).toHaveText('Clean the gutters');
  await request.patch(`/api/items/${gutters.id}`, { data: { title: 'Clean gutters' } });

  // An attachment goes up through the prefix, its link points under it, and
  // the file comes back the same; then it is removed.
  const text = 'gutter notes, through the portal\n';
  try {
    await row.locator('.toggle button').click();
    const panel = page.locator(`.attachments[data-attachments="${gutters.id}"]`);
    const uploaded = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === `${PREFIX}api/items/${gutters.id}/attachments`);
    await panel.locator('input.attach-input').setInputFiles([{ name: 'prefix-notes.txt', mimeType: 'text/plain', buffer: Buffer.from(text) }]);
    expect((await uploaded).status()).toBeLessThan(300);
    const chip = page.locator(`.attachments[data-attachments="${gutters.id}"] .attach-chip`, { hasText: 'prefix-notes.txt' });
    await expect(chip).toBeVisible();
    const href = await chip.evaluate((a) => a.href);
    expect(new URL(href).origin).toBe(BASE());
    expect(new URL(href).pathname).toMatch(/^\/planner\/api\/attachments\/\d+$/);
    // Opened as the link opens it: a new tab, at an address under the prefix.
    const [tab] = await Promise.all([page.context().waitForEvent('page'), chip.click()]);
    await tab.waitForLoadState();
    expect(new URL(tab.url()).pathname).toMatch(/^\/planner\/api\/attachments\/\d+$/);
    await expect(tab.locator('body')).toContainText('gutter notes, through the portal');
    await tab.close();
    const back = await page.request.get(href);
    expect(back.status()).toBe(200);
    expect(await back.text()).toBe(text);
    const removed = page.waitForResponse((r) => r.request().method() === 'DELETE' && new URL(r.url()).pathname.startsWith(`${PREFIX}api/attachments/`));
    await page.locator(`.attachments[data-attachments="${gutters.id}"] .attach-item`, { hasText: 'prefix-notes.txt' }).locator('.attach-remove').click();
    expect((await removed).status()).toBeLessThan(300);
    await expect(page.locator(`.attachments[data-attachments="${gutters.id}"] .attach-chip`)).toHaveCount(0);
  } finally {
    const it = await (await request.get(`/api/items/${gutters.id}`)).json();
    for (const a of it.attachments || []) await request.delete(`/api/attachments/${a.id}`);
  }

  // The portal is there: the Burrow button lists the apps (this one marked) and leads home,
  // the user menu leads to the portal's account page and logs out there, and
  // Settings > Users links to where users are managed.
  await page.locator('#btn-burrow').click();
  await expect(page.getByRole('menuitem')).toHaveText(['Burrow home', 'Squirrel', /^Packrat/, 'Planner']);
  await expect(page.locator('.menu [aria-current="true"]')).toHaveText('Planner');
  await expect(page.getByRole('menuitem', { name: 'Burrow home' })).toHaveAttribute('href', `${BASE()}/`);
  await page.keyboard.press('Escape');
  await page.locator('#user-menu').click();
  await expect(page.getByRole('menuitem')).toHaveText(['Account…', 'Log out']);
  await expect(page.getByRole('menuitem', { name: 'Account…' })).toHaveAttribute('href', `${BASE()}/#/account`);
  await page.keyboard.press('Escape');
  await page.goto(`${BASE()}${PREFIX}#/users`);
  await expect(page).toHaveURL(`${BASE()}${PREFIX}#/settings?section=users`);
  await expect(page.locator('.manage-note .manage-link')).toBeVisible();
  await expect(page.locator('.manage-note .manage-link')).toHaveAttribute('href', `${BASE()}/#/users`);

  // (the test's own first address, /planner without the slash, is the redirect checked above)
  const outside = requests.filter((u) => !new URL(u).pathname.startsWith(PREFIX) && new URL(u).pathname !== '/planner' && !portalProbe(u));
  expect(outside, 'requests outside /planner/').toEqual([]);
  expect(requests.filter((u) => new URL(u).pathname.startsWith(`${PREFIX}_ui/`)).length, 'the shared front end comes from under the prefix').toBeGreaterThan(5);
  expect(requests.some((u) => new URL(u).pathname === `${PREFIX}api/me`)).toBe(true);
  expect(failed).toEqual([]);
  expect(errors).toEqual([]);

  // Logging out is the portal's: the title bar asks it to, and goes there.
  await page.locator('#user-menu').click();
  const loggedOut = page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/auth/logout');
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  expect((await loggedOut).status()).toBe(204);
  await expect(page.locator('#portal')).toBeVisible();
  expect(new URL(page.url()).pathname).toBe('/');
});
