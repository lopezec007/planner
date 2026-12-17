import { test, expect, prefsOf, resetPrefs, expectTemplate, expectStatuses, filterStatuses } from '../fixtures.js';

// "Keep done and cancelled items for N days" (Settings, General): how long a
// closed item stays in view. The filters a user starts with (the old Active
// template, which #/active still sets) follow the setting; a number typed
// into the Filters panel is the user's own. Whether the window follows the
// setting shows in the "or closed within" box's tooltip.
// Seed: "Fix fence post" (done) and "Choose backsplash" (cancelled) were
// closed moments ago.

const task = (page, title) => page.locator('.row.task', { hasText: title });
const FOLLOWS = /The number of days from Settings/;
const days = (page) => page.locator('[data-search-key="recentDays"]');
const setting = async (request) => (await (await request.get('/api/settings')).json()).closed_days;
const openFilters = async (page) => { if (!(await page.locator('#search-panel').isVisible())) await page.locator('#btn-filters').click(); };

test.afterEach(async ({ request }) => { await request.patch('/api/settings', { data: { closed_days: '14' } }); });

test('the setting is 14 days by default and is edited in Settings', async ({ page, request }) => {
  expect(await setting(request)).toBe('14');
  await page.goto('/#/settings');
  const inp = page.locator('#setting-closed-days');
  await expect(inp).toHaveValue('14');
  await inp.fill('30');
  await inp.press('Tab');
  await expect.poll(() => setting(request)).toBe('30');
  await page.reload();
  await expect(page.locator('#setting-closed-days')).toHaveValue('30');
  // Out of range, or not a whole number: refused, the old value stays.
  for (const bad of ['-1', '366', '2.5', '']) {
    await page.locator('#setting-closed-days').fill(bad);
    await page.locator('#setting-closed-days').press('Tab');
    await expect(page.locator('#toast')).toContainText('0 to 365');
    await expect(page.locator('#setting-closed-days')).toHaveValue('30');
  }
  expect(await setting(request)).toBe('30');
});

test('the Active view keeps closed items for the configured number of days', async ({ page, request }) => {
  await page.goto('/#/active');
  await expectTemplate(page, 'active');
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
  await expect(task(page, 'Fix fence post')).toBeVisible();
  await expect(task(page, 'Choose backsplash')).toBeVisible();
  await openFilters(page);
  await expect(days(page)).toHaveValue('14');
  await page.keyboard.press('Escape');

  // 0: closed items leave the view at once. This page hears of the change and redraws; the filters are the same.
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await expect(task(page, 'Fix fence post')).toHaveCount(0);
  await expect(task(page, 'Choose backsplash')).toHaveCount(0);
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await expectTemplate(page, 'active');
  await openFilters(page);
  await expect(days(page)).toHaveValue('');
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
  await page.keyboard.press('Escape');

  // Any other number brings them back, and the panel shows it; the stored filters follow after a reload too.
  await request.patch('/api/settings', { data: { closed_days: '3' } });
  await expect(task(page, 'Fix fence post')).toBeVisible();
  await expect(days(page)).toHaveValue('3');
  await page.goto('/#/');
  await page.reload();
  await expectTemplate(page, 'active');
  await openFilters(page);
  await expect(days(page)).toHaveValue('3');
});

test('a number typed into the Filters panel is kept when the setting changes; the setting\'s own value follows it', async ({ page, request }) => {
  await page.goto('/#/active');
  await openFilters(page);
  await days(page).fill('5');
  await days(page).press('Enter');
  await expect(days(page)).toHaveValue('5');
  await expect(days(page)).not.toHaveAttribute('title', FOLLOWS); // the user's own number now
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await page.goto('/#/');
  await page.reload();
  await openFilters(page);
  await expect(days(page)).toHaveValue('5');
  // While History is off the setting's window holds whatever was typed (it
  // can narrow it, never widen it); with History on the typed number applies.
  await expect(task(page, 'Fix fence post')).toHaveCount(0);
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await page.keyboard.press('Escape');
  await page.locator('#btn-history').click();
  await expect(task(page, 'Fix fence post')).toBeVisible();
  await page.locator('#btn-history').click();
  await expect(task(page, 'Fix fence post')).toHaveCount(0);

  // Typing the setting's value follows the setting again from then on.
  await request.patch('/api/settings', { data: { closed_days: '9' } });
  await page.reload();
  await openFilters(page);
  await days(page).fill('9');
  await days(page).press('Enter');
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await expect(task(page, 'Fix fence post')).toHaveCount(0);
  await expect(days(page)).toHaveValue('');
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
});

test('filters stored before the setting existed (Active with 14 days) follow it', async ({ page, request }) => {
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await resetPrefs(request, { filters: JSON.stringify({
    types: [], statuses: ['todo', 'in-progress', 'validating'], recent_days: 14, hide_empty_parents: true,
    owner: '', assignee: '', blocked: '', end_after: '', end_before: '',
  }) });
  await page.goto('/#/');
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await expectTemplate(page, 'active');
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
  await expect(task(page, 'Fix fence post')).toHaveCount(0);
});

test('the stored filters carry the flag and are accepted by the server', async ({ page, request }) => {
  await page.goto('/#/backlog');
  await expectTemplate(page, 'backlog');
  // Open work as well, with the setting's own number of days: the window follows the setting.
  await filterStatuses(page, ['backlog', 'todo', 'in-progress', 'validating'], { closedWithin: 14 });
  await expect.poll(async () => JSON.parse((await prefsOf(request)).filters || '{}').recent_auto).toBe(true);
  await expect(page.locator('#toast')).toBeHidden(); // the save was not refused
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await expect(task(page, 'Fix fence post')).toHaveCount(0);
  await expectStatuses(page, ['backlog', 'todo', 'in-progress', 'validating']);
  await expect(days(page)).toHaveAttribute('title', FOLLOWS);
});
