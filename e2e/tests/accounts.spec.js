import { test, expect, become, asSam, users, prefsOf, resetPrefs, openView } from '../fixtures.js';

// Who is using Planner: whoever is logged in to the portal (here, whoever the
// instance was started as: Evan, and Sam on the second one). There is no
// account to pick. The view, layout, sort and the other preferences belong to
// that user and are stored on the server, so they follow the user to any
// browser, and nobody can read or change another user's.

test('the page is the logged-in user\'s; preferences follow the user across reloads and browsers, and are not shared', async ({ page, browser, request }) => {
  try {
    await page.goto('/#/all');
    await expect(page.locator('#user-menu')).toHaveText('Evan');
    await expect(page.locator('#account-select')).toHaveCount(0); // no account picker
    await expect(page.locator('.table.items')).not.toHaveClass(/flat/);

    // Evan picks Timeline and Flat: both go to the server.
    await openView(page, 'timeline');
    await expect(page.locator('.timeline-canvas')).toBeVisible();
    await page.locator('#btn-flat').click();
    await expect(page.locator('.table.items')).toHaveClass(/flat/);
    await expect.poll(() => prefsOf(request)).toMatchObject({ view: 'timeline', flat: '1' });
    // Nothing about them is kept in the browser.
    expect(await page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('planner.')))).toEqual([]);

    // Reload: opening Planner goes to the view used last, still Flat.
    await page.goto('/');
    await expect(page).toHaveURL(/#\/timeline$/);
    await expect(page.locator('.timeline-canvas')).toBeVisible();
    await expect(page.locator('.table.items')).toHaveClass(/flat/);

    // A different browser, same user: the same preferences.
    const other = await browser.newContext({ baseURL: process.env.PLANNER_E2E_BASE });
    const otherPage = await other.newPage();
    await otherPage.goto('/');
    await expect(otherPage.locator('.timeline-canvas')).toBeVisible();
    await expect(otherPage.locator('.table.items')).toHaveClass(/flat/);
    await other.close();

    // Sam has Sam's own: the defaults, whatever Evan chose.
    await become(page, 'Sam');
    await page.goto('/');
    await expect(page.locator('#user-menu')).toHaveText('Sam');
    await expect(page).toHaveURL(/#\/table$/);
    await expect(page.locator('.table.items')).not.toHaveClass(/flat/);
    await page.locator('#btn-narrow').click();
    await expect.poll(() => prefsOf(asSam(request))).toMatchObject({ view: 'table', flat: '0', narrow: '1' });
    expect((await prefsOf(request)).narrow).toBe('0'); // Evan untouched

    // And back: Evan's are as Evan left them.
    await become(page, 'Evan');
    await page.goto('/');
    await expect(page.locator('#user-menu')).toHaveText('Evan');
    await expect(page.locator('.timeline-canvas')).toBeVisible();
    await expect(page.locator('.table.items')).toHaveClass(/flat/);
  } finally {
    await resetPrefs(asSam(request));
  }
});

test('the user menu carries the user\'s colour and name; api/me says who is asking', async ({ page, request }) => {
  const me = (await (await request.get('/api/me')).json()).user;
  expect(me).toMatchObject({ name: 'Evan', is_admin: true });
  expect((await (await asSam(request).get('/api/me')).json()).user).toMatchObject({ name: 'Sam', is_admin: false });

  await page.goto('/#/table');
  const menu = page.locator('#user-menu');
  await expect(menu).toHaveText('Evan');
  // Evan's colour in Planner (the seed's blue), as on Evan's chips.
  const evan = (await users(request)).Evan;
  const rgb = evan.color.match(/[0-9a-f]{2}/g).map((h) => parseInt(h, 16)).join(', ');
  await expect(menu).toHaveCSS('background-color', `rgb(${rgb})`);
  await menu.click();
  await expect(page.locator('.popover .menu')).toBeVisible();
});

test('the preferences API validates keys and values and is each user\'s own', async ({ request }) => {
  const all = await users(request);
  const mine = `/api/users/${all.Evan.id}/prefs`;
  const def = await (await request.get(mine)).json();
  expect(def).toMatchObject({ view: 'table', flat: '0', sort: '[]', bar_color: 'assignee' });
  const r = await request.patch(mine, { data: { sort: JSON.stringify([{ key: 'end', dir: 'desc' }]), bar_color: 'combo' } });
  expect(r.status()).toBe(200);
  expect((await r.json()).bar_color).toBe('combo');
  expect((await prefsOf(asSam(request))).bar_color).toBe('assignee'); // Sam's are Sam's
  expect((await request.patch(mine, { data: { view: 'sideways' } })).status()).toBe(400);
  expect((await request.patch(mine, { data: { nonsense: '1' } })).status()).toBe(400);

  // Another user's preferences cannot be read or written, whoever asks.
  for (const other of [all.Sam, all.Alex]) {
    expect((await request.get(`/api/users/${other.id}/prefs`)).status()).toBe(403);
    expect((await request.patch(`/api/users/${other.id}/prefs`, { data: { flat: '1' } })).status()).toBe(403);
  }
  expect((await asSam(request).get(mine)).status()).toBe(403);
  expect((await request.get('/api/users/99999/prefs')).status()).toBe(403);
  expect((await prefsOf(asSam(request))).flat).toBe('0');
});
