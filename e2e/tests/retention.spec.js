import { test, expect, openView, prefsOf, closedDaysAgo, pickView } from '../fixtures.js';

// Done and cancelled items closed longer ago than Settings keeps them
// ("Keep done and cancelled items for N days", 14 by default) are left out
// of every view, whatever the filters, until the History button is on.
//
// Each test makes its own project: "R Old project" (done, closed 30 days
// ago) with an open task, a task closed just now and two closed 30 days ago
// (one with an effort), and "R Ancient" (done 40 days ago) whose only task
// was closed then too.

const row = (page, title) => page.locator('.row', { hasText: title });
const byId = (page, id) => page.locator(`.row[data-id="${id}"]`);
const history = (page) => page.locator('#btn-history');
let made = [];

async function create(request, body) {
  const res = await request.post('/api/items', { data: body });
  expect(res.ok()).toBeTruthy();
  const it = await res.json();
  made.push(it.id);
  return it;
}

let ids = {};
test.beforeEach(async ({ request }) => {
  made = [];
  const old = await create(request, { type: 'project', title: 'R Old project', status: 'done' });
  const open = await create(request, { type: 'task', parent_id: old.id, title: 'R Open task', status: 'todo', effort: 60 });
  const recent = await create(request, { type: 'task', parent_id: old.id, title: 'R Recent task', status: 'done' });
  const oldTask = await create(request, { type: 'task', parent_id: old.id, title: 'R Old task', status: 'cancelled' });
  const oldEffort = await create(request, { type: 'task', parent_id: old.id, title: 'R Old effort', status: 'done', effort: 120 });
  const ancient = await create(request, { type: 'project', title: 'R Ancient', status: 'done' });
  const ancientTask = await create(request, { type: 'task', parent_id: ancient.id, title: 'R Ancient task', status: 'done' });
  for (const id of [old.id, oldTask.id, oldEffort.id]) closedDaysAgo(id, 30);
  for (const id of [ancient.id, ancientTask.id]) closedDaysAgo(id, 40);
  ids = { old: old.id, open: open.id, recent: recent.id, oldTask: oldTask.id, oldEffort: oldEffort.id, ancient: ancient.id, ancientTask: ancientTask.id };
});
test.afterEach(async ({ request }) => {
  await request.patch('/api/settings', { data: { closed_days: '14' } });
  for (const id of made.reverse()) await request.delete(`/api/items/${id}`);
});

test('History is off by default; with the filters cleared old closed items are left out of the table, Flat and the search', async ({ page, request }) => {
  expect((await prefsOf(request)).history).toBe('0');
  await page.goto('/#/all'); // no filters at all
  await expect(page.locator('#btn-search-clear')).toBeDisabled();
  await expect(history(page)).toHaveAttribute('aria-pressed', 'false');
  await expect(history(page)).toHaveAttribute('title', /History is off: done and cancelled items closed more than 14 days ago are left out/);
  await expect(row(page, 'R Recent task')).toBeVisible();
  await expect(row(page, 'R Open task')).toBeVisible();
  // The parent closed long ago still stands above its tasks that show.
  await expect(page.locator(`.row.parent[data-id="${ids.old}"]`)).toBeVisible();
  for (const id of [ids.oldTask, ids.oldEffort, ids.ancient, ids.ancientTask]) await expect(byId(page, id)).toHaveCount(0);
  // Older seed items closed just now are still there.
  await expect(row(page, 'Fix fence post')).toBeVisible();

  // The parent's effort and its count of tasks leave them out too.
  const sum = page.locator(`.row.parent[data-id="${ids.old}"] .effort-sum`);
  await expect(sum).toHaveAttribute('data-open', '60');
  await expect(sum).toHaveAttribute('data-closed', '0');
  await expect(sum).not.toHaveAttribute('title', /over all its tasks/);
  await page.locator(`.row.parent[data-id="${ids.old}"] .caret`).click();
  await expect(page.locator(`.row.parent[data-id="${ids.old}"] .task-count`)).toHaveText('(2)');
  await expect(page.locator(`.row.parent[data-id="${ids.old}"] .task-count`)).toHaveAttribute('title', '2 hidden task(s)');
  await page.locator(`.row.parent[data-id="${ids.old}"] .caret`).click();

  // Flat.
  await pickView(page, '#btn-flat');
  await expect(page.locator('.table')).toHaveClass(/flat/);
  await expect(row(page, 'R Recent task')).toBeVisible();
  await expect(row(page, 'R Old task')).toHaveCount(0);
  await pickView(page, '#btn-nested');

  // Search results.
  await page.locator('#search-text').fill('R Old');
  await expect(page.locator('#search-count')).toHaveText('0 items match');
  for (const id of [ids.old, ids.oldTask, ids.oldEffort]) await expect(byId(page, id)).toHaveCount(0);
  await page.locator('#search-text').fill('R Recent');
  await expect(byId(page, ids.recent)).toBeVisible();
  await expect(byId(page, ids.old)).toBeVisible(); // its parent, above it
  await page.locator('#search-text').fill('');
  await expect(row(page, 'R Open task')).toBeVisible(); // the search box's redraw is done (a click during it is lost)

  // Other filters too: the Done status alone.
  await page.locator('#btn-filters').click();
  await page.locator('[data-search-key="status:done"]').click();
  await page.locator('[data-search-key="status:cancelled"]').click();
  await page.keyboard.press('Escape');
  await expect(row(page, 'R Recent task')).toBeVisible();
  await expect(byId(page, ids.oldTask)).toHaveCount(0);
  await expect(byId(page, ids.ancientTask)).toHaveCount(0);
});

test('the Timeline, the Matrix and the dependency picker leave them out as well', async ({ page }) => {
  await page.goto('/#/all');
  await openView(page, 'timeline');
  await expect(page.locator(`.timeline-row[data-id="${ids.recent}"]`)).toHaveCount(1);
  await expect(page.locator(`.timeline-row[data-id="${ids.oldTask}"]`)).toHaveCount(0);
  await expect(page.locator(`.timeline-row[data-id="${ids.ancient}"]`)).toHaveCount(0);
  await openView(page, 'matrix');
  await expect(page.locator(`.matrix-plot .pt[data-id="${ids.recent}"]`)).toHaveCount(1);
  await expect(page.locator(`.matrix-plot .pt[data-id="${ids.oldTask}"]`)).toHaveCount(0);
  await expect(page.locator(`.matrix-plot .pt[data-id="${ids.ancientTask}"]`)).toHaveCount(0);
  await openView(page, 'table');
  // "Blocked by" offers items to add: not those.
  await row(page, 'R Open task').locator('.toggle button').click();
  await page.locator(`.row[data-desc-for="${ids.open}"] [data-deps=blocked_by] .dep-add-btn`).click();
  await page.locator('.dep-pick-input').fill('R ');
  await expect(page.locator('.dep-pick-opt', { hasText: 'R Recent task' })).toHaveCount(1);
  await expect(page.locator('.dep-pick-opt', { hasText: 'R Old task' })).toHaveCount(0);
  await expect(page.locator('.dep-pick-opt', { hasText: 'R Ancient' })).toHaveCount(0);
  await page.keyboard.press('Escape');
});

test('History shows everything, in every view, and is remembered', async ({ page, request }) => {
  await page.goto('/#/all');
  await pickView(page, '#btn-history');
  await expect(history(page)).toHaveAttribute('aria-pressed', 'true');
  await expect(history(page)).toHaveClass(/active/);
  for (const id of [ids.oldTask, ids.oldEffort, ids.ancient, ids.ancientTask]) await expect(byId(page, id)).toBeVisible();
  await expect(page.locator(`.row.parent[data-id="${ids.old}"] .effort-sum`)).toHaveAttribute('data-closed', '120');
  await expect.poll(async () => (await prefsOf(request)).history).toBe('1');
  await page.reload();
  await expect(history(page)).toHaveAttribute('aria-pressed', 'true');
  await expect(row(page, 'R Old task')).toBeVisible();
  await openView(page, 'timeline');
  await expect(page.locator(`.timeline-row[data-id="${ids.oldTask}"]`)).toHaveCount(1);
  await openView(page, 'matrix');
  await expect(page.locator(`.matrix-plot .pt[data-id="${ids.ancientTask}"]`)).toHaveCount(1);
  // The Active template still keeps its own window with History on.
  await page.goto('/#/active');
  await expect(row(page, 'R Open task')).toBeVisible();
  await expect(row(page, 'R Recent task')).toBeVisible();
  await expect(row(page, 'R Old task')).toHaveCount(0);
  // Off again.
  await pickView(page, '#btn-history');
  await expect(history(page)).toHaveAttribute('aria-pressed', 'false');
  await expect.poll(async () => (await prefsOf(request)).history).toBe('0');
});

test('the window is the setting: a longer one brings them back, 0 leaves every closed item out', async ({ page, request }) => {
  // The change below arrives live, so the page has to be listening first:
  // its event stream opens after its first load, later than goto returns.
  const listening = page.waitForResponse((r) => r.url().endsWith('/api/events'));
  await page.goto('/#/all');
  await listening;
  await expect(row(page, 'R Open task')).toBeVisible();
  await expect(row(page, 'R Old task')).toHaveCount(0);
  await request.patch('/api/settings', { data: { closed_days: '35' } }); // arrives live
  await expect(byId(page, ids.oldTask)).toBeVisible();
  await expect(byId(page, ids.ancient)).toHaveCount(0);
  await expect(history(page)).toHaveAttribute('title', /closed more than 35 days ago/);
  await request.patch('/api/settings', { data: { closed_days: '0' } });
  await expect(row(page, 'R Recent task')).toHaveCount(0);
  await expect(row(page, 'Fix fence post')).toHaveCount(0);
  await expect(row(page, 'R Open task')).toBeVisible();
  await expect(history(page)).toHaveAttribute('title', /History is off: done and cancelled items are left out/);
  await pickView(page, '#btn-history');
  await expect(row(page, 'R Recent task')).toBeVisible();
  await expect(byId(page, ids.ancientTask)).toBeVisible();
});
