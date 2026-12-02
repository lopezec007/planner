import { test, expect, become, asSam, users, prefsOf, resetPrefs } from '../fixtures.js';

// The scratch pad: a panel at the left with a Shared pane and the user's
// own pane, toggled from the title bar. Its state is a preference; the text
// is saved as you type and shared live between browsers.

const textOf = async (api, path) => (await (await api.get(path)).json()).text;

test.afterEach(async ({ request }) => {
  const all = await users(request);
  await request.put('/api/scratch', { data: { text: '' } });
  await request.put(`/api/users/${all.Evan.id}/scratch`, { data: { text: '' } });
  await asSam(request).put(`/api/users/${all.Sam.id}/scratch`, { data: { text: '' } });
  await resetPrefs(asSam(request));
});

test('the toggle opens the panel, which stays open across a reload', async ({ page }) => {
  await page.goto('/#/all');
  const btn = page.locator('#btn-scratch');
  const panel = page.locator('#scratch');
  await expect(btn).toHaveAttribute('aria-pressed', 'false');
  await expect(panel).toBeHidden();
  await btn.click();
  await expect(panel).toBeVisible();
  await expect(btn).toHaveAttribute('aria-pressed', 'true');
  await expect(panel.locator('.scratch-name').first()).toHaveText('Shared');
  await expect(panel.locator('#scratch-global')).toBeVisible();
  // The lower pane is the logged-in user's own.
  await expect(panel.locator('.scratch-name').nth(1)).toHaveText('Evan');
  await expect(panel.locator('#scratch-user')).toBeVisible();
  await expect(panel.locator('#scratch-user-note')).toHaveCount(0);
  // Left of the items, under the title bar, as tall as the window.
  const [p, m, top] = await Promise.all([panel.boundingBox(), page.locator('#main').boundingBox(), page.locator('.topbar').boundingBox()]);
  expect(p.x + p.width).toBeLessThanOrEqual(m.x + 1);
  expect(Math.round(p.y)).toBe(Math.round(top.y + top.height));
  expect(Math.round(p.height)).toBe(900 - Math.round(top.height));
  expect(Math.round(p.width)).toBe(320);

  await page.reload();
  await expect(page.locator('#scratch')).toBeVisible();
  await expect(page.locator('#btn-scratch')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#btn-scratch').click();
  await expect(page.locator('#scratch')).toBeHidden();
  await page.reload();
  await expect(page.locator('#scratch')).toBeHidden();
});

test('typing is saved and survives a reload; the lower pane is the user\'s own, the upper one everybody\'s', async ({ page, request }) => {
  const { Evan: evan, Sam: sam } = await users(request);
  await page.goto('/#/all');
  await page.locator('#btn-scratch').click();
  const shared = page.locator('#scratch-global');
  await shared.fill('shared line 1\nshared line 2');
  await expect(page.locator('.scratch-pane').first().locator('.scratch-status')).toHaveText('Saved');
  await expect.poll(() => textOf(request, '/api/scratch')).toBe('shared line 1\nshared line 2');
  await page.locator('#scratch-user').fill("Evan's notes");
  await expect.poll(() => textOf(request, `/api/users/${evan.id}/scratch`)).toBe("Evan's notes");

  await page.reload();
  await expect(page.locator('#scratch-global')).toHaveValue('shared line 1\nshared line 2');
  await expect(page.locator('#scratch-user')).toHaveValue("Evan's notes");

  // Sam's browser: the panel follows Sam's own preferences (closed, so far),
  // the lower pane is Sam's pad, and the shared text is the same.
  await become(page, 'Sam');
  await page.reload();
  await expect(page.locator('#scratch')).toBeHidden();
  await page.locator('#btn-scratch').click();
  await expect(page.locator('#scratch')).toBeVisible();
  await expect(page.locator('.scratch-pane').nth(1).locator('.scratch-name')).toHaveText('Sam');
  await expect(page.locator('#scratch-global')).toHaveValue('shared line 1\nshared line 2');
  const own = page.locator('#scratch-user');
  await expect(own).toHaveValue('');
  await own.fill("Sam's notes");
  await expect.poll(() => textOf(asSam(request), `/api/users/${sam.id}/scratch`)).toBe("Sam's notes");
  expect(await textOf(request, `/api/users/${evan.id}/scratch`)).toBe("Evan's notes");

  await page.reload();
  await expect(page.locator('#scratch-global')).toHaveValue('shared line 1\nshared line 2');
  await expect(page.locator('#scratch-user')).toHaveValue("Sam's notes");
  expect(await textOf(request, '/api/scratch')).toBe('shared line 1\nshared line 2');
});

test('two browsers see each other\'s text as it is typed, but not while editing the same pane', async ({ page, browser, request }) => {
  const other = await browser.newContext({ baseURL: process.env.PLANNER_E2E_BASE });
  const pageB = await other.newPage();
  try {
    await page.goto('/#/all');
    await pageB.goto('/#/all');
    await page.locator('#btn-scratch').click();
    await pageB.locator('#btn-scratch').click();
    await page.locator('#scratch-global').fill('from A');
    await expect(pageB.locator('#scratch-global')).toHaveValue('from A');
    // The pane in B is being edited: A's next change waits until B is done.
    await pageB.locator('#scratch-global').focus();
    await page.locator('#scratch-global').fill('from A, again');
    await expect.poll(() => textOf(request, '/api/scratch')).toBe('from A, again');
    await page.waitForTimeout(500);
    await expect(pageB.locator('#scratch-global')).toHaveValue('from A');
    await pageB.locator('#scratch-global').blur();
    await expect(pageB.locator('#scratch-global')).toHaveValue('from A, again');
    // And the other way, by B (A's pane is no longer focused after the fill).
    await page.locator('#scratch-global').blur();
    await pageB.locator('#scratch-global').fill('from B');
    await expect(page.locator('#scratch-global')).toHaveValue('from B');
  } finally {
    await other.close();
  }
});

test('the splitters resize the panel and the panes and persist; Wrap toggles line wrapping', async ({ page, request }) => {
  await page.goto('/#/all');
  await page.locator('#btn-scratch').click();
  const panel = page.locator('#scratch');
  await expect(panel).toBeVisible();

  // Width: drag the right edge.
  // (Whole pixels: the browsers round a pointer position between two differently.)
  const v = await panel.locator('.scratch-vsplit').boundingBox();
  const vx = Math.round(v.x + v.width / 2);
  await page.mouse.move(vx, v.y + 200);
  await page.mouse.down();
  await page.mouse.move(vx + 130, v.y + 200, { steps: 5 });
  await page.mouse.up();
  expect(Math.round((await panel.boundingBox()).width)).toBe(450);
  await expect.poll(async () => (await prefsOf(request)).scratch_width).toBe('450');

  // Split: drag the rule between the panes down.
  const before = await page.locator('.scratch-pane').first().boundingBox();
  const h = await panel.locator('.scratch-hsplit').boundingBox();
  await page.mouse.move(h.x + 100, h.y + h.height / 2);
  await page.mouse.down();
  await page.mouse.move(h.x + 100, h.y + h.height / 2 + 150, { steps: 5 });
  await page.mouse.up();
  const after = await page.locator('.scratch-pane').first().boundingBox();
  expect(after.height).toBeGreaterThan(before.height + 100);
  await expect.poll(async () => Number((await prefsOf(request)).scratch_split)).toBeGreaterThan(55); // saved in the background

  // Wrap: on by default; off makes long lines scroll sideways.
  const ta = page.locator('#scratch-global');
  await expect(ta).toHaveCSS('white-space', 'pre-wrap');
  await page.locator('#scratch-wrap').uncheck();
  await expect(ta).toHaveCSS('white-space', 'pre');
  await expect.poll(async () => (await prefsOf(request)).scratch_wrap).toBe('0');

  await page.reload();
  await expect(page.locator('#scratch')).toBeVisible();
  expect(Math.round((await page.locator('#scratch').boundingBox()).width)).toBe(450);
  const reloaded = await page.locator('.scratch-pane').first().boundingBox();
  expect(Math.abs(reloaded.height - after.height)).toBeLessThan(12);
  await expect(page.locator('#scratch-global')).toHaveCSS('white-space', 'pre');
  await expect(page.locator('#scratch-wrap')).not.toBeChecked();
});

test('the scratch API caps the text at 1 MiB; a user\'s own pad is nobody else\'s', async ({ request }) => {
  const { Evan: evan, Sam: sam } = await users(request);
  const r = await request.put('/api/scratch', { data: { text: 'x'.repeat(1024 * 1024 + 1) } });
  expect(r.status()).toBe(400);
  expect((await r.json()).error).toContain('1 MiB');
  expect((await request.get(`/api/users/${evan.id}/scratch`)).status()).toBe(200);
  expect((await request.get(`/api/users/${sam.id}/scratch`)).status()).toBe(403);
  expect((await request.put(`/api/users/${sam.id}/scratch`, { data: { text: 'not mine' } })).status()).toBe(403);
  expect((await asSam(request).get(`/api/users/${evan.id}/scratch`)).status()).toBe(403);
  expect((await request.get('/api/users/99999/scratch')).status()).toBe(403);
});
