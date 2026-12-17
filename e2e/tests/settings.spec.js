import { test, expect, openView, expectTemplate, filterStatuses } from '../fixtures.js';

const weekday = (ymd) => { const [y, m, d] = ymd.split('-').map(Number); return new Date(y, m - 1, d).getDay(); };

test.afterEach(async ({ request }) => {
  await request.patch('/api/settings', { data: { week_start: '6', color_ongoing: '#2a9d8f', color_project: '#5b6cff', color_task: '', color_unassigned: '#9aa3ad', hl_warn_color: '#f5a524', hl_alert_color: '#e5484d', date_warn_days: '7', date_alert_days: '0', urgency_colors: '["","","","","","","#f5a524","#f5a524","#f5a524","#e5484d","#e5484d"]', importance_colors: '["","","","","","","#f5a524","#f5a524","#f5a524","#e5484d","#e5484d"]', default_status: 'todo', effort_options: '[15,30,60,120,240,480,960,1920,3840]' } });
});

test('settings page hosts the users list and the old #/users route still works', async ({ page }) => {
  await page.goto('/#/settings');
  await expect(page.locator('main.page-settings .settings-page')).toBeVisible();
  await expect(page.locator('#settings-users .chip', { hasText: 'Eva' })).toBeVisible();
  await expect(page.locator('#btn-settings')).toHaveAttribute('aria-current', 'page');
  await page.goto('/#/users');
  await expect(page.locator('main.page-settings .settings-page')).toBeVisible();
  // The views in the title bar are the way back; the gear opens Settings directly.
  await openView(page, 'table');
  await expect(page.locator('.row.parent').first()).toBeVisible();
  await expect(page.locator('#btn-back')).toHaveCount(0); // the old Back button is gone
  await page.locator('#btn-settings').click();
  await expect(page.locator('main.page-settings .settings-page')).toBeVisible();
  await page.goBack();
  await expect(page.locator('.row.parent').first()).toBeVisible();
  // The filters are the Filters panel's (the Active, Backlog and Ideas
  // buttons that stood beside it are gone): the backlog joins the open work
  // that shows by default.
  await expect(page.locator('.search-preset')).toHaveCount(0);
  await expectTemplate(page, 'active');
  await filterStatuses(page, ['backlog', 'todo', 'in-progress', 'validating'], { closedWithin: 14 });
  await expect(page.locator('.row.task', { hasText: 'Service lawnmower' })).toBeVisible();
  await expect(page.locator('#btn-filters .search-badge')).toHaveText('1'); // status
});

test('week start defaults to Saturday and can be changed', async ({ page }) => {
  await page.goto('/');
  await openView(page, 'timeline');
  const weekDates = async () => page.locator('.timeline-tick.minor.week').evaluateAll((els) => els.map((e) => e.dataset.date));
  let dates = await weekDates();
  expect(dates.length).toBeGreaterThan(5);
  for (const d of dates) expect(weekday(d)).toBe(6);

  await page.goto('/#/settings');
  await page.locator('#setting-week-start').selectOption('1');
  await expect(page.locator('#setting-week-start')).toHaveValue('1');
  await page.goto('/');
  await openView(page, 'timeline');
  dates = await weekDates();
  for (const d of dates) expect(weekday(d)).toBe(1);
});

test('row colours are applied from settings and can be reset', async ({ page }) => {
  await page.goto('/');
  const ongoing = page.locator('.row.parent[data-type=ongoing]').first();
  const project = page.locator('.row.parent[data-type=project]').first();
  const bg = (loc) => loc.evaluate((e) => getComputedStyle(e).backgroundColor);
  expect(await bg(ongoing)).not.toBe(await bg(project));
  const before = await bg(ongoing);

  await page.goto('/#/settings');
  await expect(page.locator('[data-reset=color_ongoing]')).toBeDisabled();
  await page.locator('#setting-color_ongoing').fill('#ff0000');
  await expect(page.locator('.settings-hex').first()).toHaveText('#ff0000');
  await expect(page.locator('[data-reset=color_ongoing]')).toBeEnabled();
  await page.goto('/');
  const after = await bg(page.locator('.row.parent[data-type=ongoing]').first());
  expect(after).not.toBe(before);
  expect(await page.evaluate(() => document.documentElement.style.getPropertyValue('--row-ongoing'))).toBe('#ff0000');

  await page.goto('/#/settings');
  await page.locator('[data-reset=color_ongoing]').click();
  await expect(page.locator('[data-reset=color_ongoing]')).toBeDisabled();
  await page.goto('/');
  expect(await bg(page.locator('.row.parent[data-type=ongoing]').first())).toBe(before);
});

test('ongoing keys use the N prefix and the matrix renders with no tasks', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('.row.parent[data-type=ongoing] .key-text').first()).toHaveText(/^N-\d+$/);
  await page.goto('/#/ideas');
  await openView(page, 'matrix');
  await expect(page.locator('#panel svg.matrix-plot')).toBeVisible();
});

test('unassigned items use the no-assignee colour in the matrix, and it is a setting', async ({ page, request }) => {
  await page.goto('/');
  await openView(page, 'matrix');
  const pt = page.locator('#panel svg g.pt[data-key="T-10"]'); // Electrical rough-in: open, unassigned
  await expect(pt).toHaveAttribute('style', /--pt: #9aa3ad/);
  await request.patch('/api/settings', { data: { color_unassigned: '#ff00ff' } });
  await page.reload();
  await openView(page, 'matrix');
  await expect(page.locator('#panel svg g.pt[data-key="T-10"]')).toHaveAttribute('style', /--pt: #ff00ff/);
});

test('highlight colours and date windows come from settings', async ({ page, request }) => {
  await page.goto('/');
  const gutters = page.locator('.row.task', { hasText: 'Clean gutters' }); // urgency 7, importance 4, ends in 3 days
  await expect(gutters.locator('.num .hl-level')).toHaveCount(1);
  await expect(gutters.locator('.date .hl-warn')).toHaveCount(1);
  await expect(gutters.locator('.hl-alert')).toHaveCount(0);

  // Widen the alert date window to 5 days and recolour it.
  await request.patch('/api/settings', { data: { date_alert_days: '5', hl_alert_color: '#112233' } });
  await page.reload();
  const g2 = page.locator('.row.task', { hasText: 'Clean gutters' });
  await expect(g2.locator('.date .hl-alert')).toHaveCount(1);
  expect(await page.evaluate(() => document.documentElement.style.getPropertyValue('--hl-alert'))).toBe('#112233');
  expect(await g2.locator('.date .hl-alert').evaluate((e) => getComputedStyle(e).backgroundColor)).toBe('rgb(17, 34, 51)');
});

test('urgency and importance have their own colour ramps, with presets', async ({ page, request }) => {
  await page.goto('/');
  const gutters = page.locator('.row.task', { hasText: 'Clean gutters' }); // urgency 7, importance 4
  await expect(gutters.locator('input[name=urgency].hl-level')).toHaveCount(1);
  await expect(gutters.locator('input[name=importance].hl-level')).toHaveCount(0);

  // Importance ramp: colour value 4; urgency ramp: clear value 7. They are independent.
  const imp = ['', '', '', '', '#123456', '', '', '', '#f5a524', '#e5484d', '#e5484d'];
  const urg = ['', '', '', '', '', '', '#f5a524', '', '#f5a524', '#e5484d', '#e5484d'];
  await request.patch('/api/settings', { data: { importance_colors: JSON.stringify(imp), urgency_colors: JSON.stringify(urg) } });
  await page.reload();
  const g2 = page.locator('.row.task', { hasText: 'Clean gutters' });
  await expect(g2.locator('input[name=urgency].hl-level')).toHaveCount(0);
  const impCell = g2.locator('input[name=importance].hl-level');
  await expect(impCell).toHaveCount(1);
  expect(await impCell.evaluate((e) => getComputedStyle(e).backgroundColor)).toBe('rgb(18, 52, 86)');

  // The settings page shows both ramps; a preset fills one of them.
  await page.goto('/#/settings');
  await expect(page.locator('.ramp')).toHaveCount(2);
  const urgRamp = page.locator('.ramp[data-ramp=urgency_colors]');
  const impRamp = page.locator('.ramp[data-ramp=importance_colors]');
  await expect(urgRamp.locator('.ramp-cell')).toHaveCount(11);
  await expect(impRamp.locator('.ramp-cell').nth(4)).not.toHaveClass(/unset/);
  await expect(urgRamp.locator('.ramp-cell').nth(7)).toHaveClass(/unset/);
  // Coloured and uncoloured samples share the same vertical position and size.
  const boxes = await urgRamp.locator('.ramp-sample').evaluateAll((els) => els.map((e) => { const r = e.getBoundingClientRect(); return { top: r.top, height: r.height }; }));
  expect(Math.max(...boxes.map((r) => r.top)) - Math.min(...boxes.map((r) => r.top))).toBeLessThan(1);
  expect(Math.max(...boxes.map((r) => r.height)) - Math.min(...boxes.map((r) => r.height))).toBeLessThan(1);
  await page.locator('#setting-urgency-preset').selectOption('traffic');
  await expect(page.locator('.ramp[data-ramp=urgency_colors] .ramp-cell.unset')).toHaveCount(0);
  let settings = await (await request.get('/api/settings')).json();
  expect(JSON.parse(settings.urgency_colors)[0]).toBe('#2e9e4f');
  expect(JSON.parse(settings.importance_colors)).toEqual(imp); // untouched
  // Clearing one value and changing one swatch persist, on the right ramp.
  await page.locator('.ramp[data-ramp=urgency_colors] [data-clear="0"]').click();
  await expect(page.locator('.ramp[data-ramp=urgency_colors] .ramp-cell').nth(0)).toHaveClass(/unset/);
  await page.locator('.ramp[data-ramp=importance_colors] input[data-level="10"]').fill('#000000');
  await expect.poll(async () => JSON.parse((await (await request.get('/api/settings')).json()).importance_colors)[10]).toBe('#000000');
  settings = await (await request.get('/api/settings')).json();
  expect(JSON.parse(settings.urgency_colors)[0]).toBe('');
  await page.goto('/');
  await expect(page.locator('.row.task', { hasText: 'Clean gutters' }).locator('.num .hl-level')).toHaveCount(2); // 7 (traffic) and 4 (importance ramp)
});

// ---- default status for new items ----
// A task is added under the seeded "Maintenance" parent and deleted again so
// the item counts other specs rely on are unchanged.

const newRow = (page) => page.locator('.row[data-editing="new"]:not(.description)');

/** Add a task titled `title` under Maintenance and return it from the API. */
async function addTask(page, request, title) {
  await page.locator('.row.parent', { hasText: 'Maintenance' }).locator('button[title="Add task"]').click();
  await expect(newRow(page)).toBeVisible();
  const draftStatus = await newRow(page).locator('select[name=status]').inputValue();
  await newRow(page).locator('input[name=title]').fill(title);
  await newRow(page).locator('input[name=title]').press('Enter');
  await expect(newRow(page)).toHaveCount(0);
  const it = (await (await request.get('/api/items')).json()).find((i) => i.title === title);
  expect(it).toBeTruthy();
  await request.delete(`/api/items/${it.id}`);
  return { ...it, draftStatus };
}

test('default status for new items is a setting that saves and reloads', async ({ page, request }) => {
  await page.goto('/#/settings');
  const sel = page.locator('#setting-default-status');
  await expect(sel).toHaveValue('todo');
  await expect(sel.locator('option')).toHaveCount(7);
  await expect(sel.locator('option[value=in-progress]')).toHaveText('In-Progress');
  await expect(sel.locator('option[value=validating]')).toHaveText('Validating');
  await sel.selectOption('backlog');
  await expect(sel).toHaveValue('backlog');
  await expect.poll(async () => (await (await request.get('/api/settings')).json()).default_status).toBe('backlog');
  await page.reload();
  await expect(page.locator('#setting-default-status')).toHaveValue('backlog');
});

test('a new task takes the default status when no status filter is on', async ({ page, request }) => {
  await request.patch('/api/settings', { data: { default_status: 'backlog' } });
  await page.goto('/#/all');
  const it = await addTask(page, request, 'E2E Default Backlog');
  expect(it.draftStatus).toBe('backlog'); // the draft row preselects it
  expect(it.status).toBe('backlog');
});

test('a default the filters do not show falls back to a status they do', async ({ page, request }) => {
  await request.patch('/api/settings', { data: { default_status: 'backlog' } });
  await page.goto('/#/active'); // To-Do and In-Progress: Backlog would vanish, so To-Do wins
  const it = await addTask(page, request, 'E2E Default Under Active');
  expect(it.draftStatus).toBe('todo');
  expect(it.status).toBe('todo');
});

test('a default the filters show is used under a template', async ({ page, request }) => {
  await request.patch('/api/settings', { data: { default_status: 'in-progress' } });
  await page.goto('/#/active');
  const it = await addTask(page, request, 'E2E Default In-Progress');
  expect(it.draftStatus).toBe('in-progress');
  expect(it.status).toBe('in-progress');
});
