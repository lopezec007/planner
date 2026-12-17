import { test, expect, openFilters, filterStatuses, startingFilters, expectStatuses, expectTemplate, prefsOf, openView } from '../fixtures.js';

// Local-date helper matching the seed script's `today N` (server and browser share a clock here).
function ymd(offset) {
  const d = new Date();
  d.setDate(d.getDate() + offset);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

const parents = (page) => page.locator('.row.parent:not(.header)');
const tasks = (page) => page.locator('.row.task:not(.header)');
const parent = (page, t) => page.locator('.row.parent:not(.header)', { hasText: t });
const task = (page, t) => page.locator('.row.task:not(.header)', { hasText: t });

test.beforeEach(async ({ page }) => {
  await page.goto('/#/everything');
  await expect(parents(page)).toHaveCount(7);
});

test('text search narrows rows and keeps the parent for context', async ({ page }) => {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  const baselineTasks = await tasks(page).count();
  expect(baselineTasks).toBeGreaterThanOrEqual(17);
  await expect(page.locator('#search-count')).toBeHidden();

  // Title match, case-insensitive. Only the matching task and its parent remain.
  await page.locator('#search-text').fill('CLEAN GUTTERS');
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await expect(tasks(page)).toHaveCount(1);
  await expect(parent(page, 'Maintenance')).toBeVisible();
  await expect(parents(page)).toHaveCount(1);
  await expect(page.locator('#search-count')).toHaveText('1 item matches');
  // Typing does not lose focus across the debounced re-render.
  await expect(page.locator('#search-text')).toBeFocused();
  await expect(page.locator('#search-text')).toHaveValue('CLEAN GUTTERS');

  // Description match.
  await page.locator('#search-text').fill('quartz');
  await expect(task(page, 'Order countertops')).toBeVisible();
  await expect(tasks(page)).toHaveCount(1);
  await expect(parent(page, 'Kitchen remodel')).toBeVisible();

  // Key match: a parent matching itself is shown even when none of its tasks match.
  await page.locator('#search-text').fill('P-2');
  await expect(parent(page, 'Spring garden')).toBeVisible();
  await expect(parents(page)).toHaveCount(1);
  await expect(tasks(page)).toHaveCount(0);

  // No match at all.
  await page.locator('#search-text').fill('zzzz-no-such-thing');
  await expect(page.locator('.table .empty')).toHaveText('Nothing to show.');
  await expect(page.locator('#search-count')).toHaveText('0 items match');

  // Clear restores everything.
  await expect(page.locator('#btn-search-clear')).toBeEnabled();
  await page.locator('#btn-search-clear').click();
  await expect(parents(page)).toHaveCount(7);
  await expect(tasks(page)).toHaveCount(baselineTasks);
  await expect(page.locator('#search-text')).toHaveValue('');
  await expect(page.locator('#search-count')).toBeHidden();
  await expect(page.locator('#btn-search-clear')).toBeDisabled();
  expect(errors).toEqual([]);
});

test('type and status filters', async ({ page }) => {
  await openFilters(page);
  await page.locator('[data-search-key="type:ongoing"]').click();
  await expect(page.locator('#search-panel')).toBeVisible(); // stays open across re-render
  await expect(page.locator('[data-search-key="type:ongoing"]')).toHaveClass(/active/);
  await expect(parents(page)).toHaveCount(2);
  await expect(parent(page, 'Maintenance')).toBeVisible();
  await expect(parent(page, 'Finance')).toBeVisible();
  await expect(tasks(page)).toHaveCount(0);
  await expect(page.locator('#btn-filters .search-badge')).toHaveText('1');

  // Multi-select: add Task type. Tasks appear under their (context) parents.
  await page.locator('[data-search-key="type:task"]').click();
  expect(await tasks(page).count()).toBeGreaterThanOrEqual(17);
  await expect(parents(page)).toHaveCount(7);
  await page.locator('[data-search-key="type:ongoing"]').click();
  await page.locator('[data-search-key="type:task"]').click();
  await expect(page.locator('#btn-filters .search-badge')).toHaveCount(0);

  // Status applies to each item's own status; Ongoing rows are never excluded by it.
  await page.locator('[data-search-key="status:backlog"]').click();
  await expect(parent(page, 'File taxes')).toBeVisible();
  await expect(task(page, 'Gather W-2s')).toHaveCount(0);     // todo task under a backlog project
  await expect(task(page, 'Paint walls')).toBeVisible();      // backlog task under an in-progress project (context parent)
  await expect(task(page, 'Service lawnmower')).toBeVisible(); // backlog task under an Ongoing
  await expect(tasks(page)).toHaveCount(2);
  await expect(parents(page)).toHaveCount(4); // Maintenance, Finance, File taxes, Kitchen remodel (context)
  await expect(page.locator('#search-count')).toHaveText('5 items match');

  // Combine with text search.
  await page.locator('#search-text').fill('lawn');
  await expect(tasks(page)).toHaveCount(1);
  await expect(task(page, 'Service lawnmower')).toBeVisible();
  await expect(parents(page)).toHaveCount(1);

  await page.locator('#btn-search-clear').click();
  await expect(parents(page)).toHaveCount(7);
  await expect(page.locator('[data-search-key="status:backlog"]')).not.toHaveClass(/active/);
});

test('owner, assignee and blocked filters', async ({ page }) => {
  await openFilters(page);
  await page.locator('[data-search-key="owner"]').selectOption({ label: 'Sam' });
  await expect(task(page, 'Pay insurance')).toBeVisible();
  await expect(task(page, 'Fix fence post')).toBeVisible();
  await expect(task(page, 'Clean gutters')).toHaveCount(0);
  await expect(parent(page, 'Finance')).toBeVisible();
  await expect(parent(page, 'File taxes')).toBeVisible();
  await expect(parent(page, 'Kitchen remodel')).toHaveCount(0);
  await expect(tasks(page)).toHaveCount(3);
  await expect(page.locator('[data-search-key="owner"]')).toHaveValue(/\d+/); // selection survives re-render
  await page.locator('[data-search-key="owner"]').selectOption({ label: 'Any' });

  await page.locator('[data-search-key="assignee"]').selectOption({ label: 'Unassigned' });
  await expect(task(page, 'Service lawnmower')).toBeVisible();
  await expect(task(page, 'Buy seeds')).toHaveCount(0);
  await expect(task(page, 'Replace HVAC filter')).toBeVisible(); // no assignee
  await expect(parent(page, 'Solar panels')).toBeVisible();

  await page.locator('[data-search-key="assignee"]').selectOption({ label: 'Alex' });
  await expect(tasks(page)).toHaveCount(1);
  await expect(task(page, 'Buy seeds')).toBeVisible();
  await expect(parents(page)).toHaveCount(1);
  await page.locator('[data-search-key="assignee"]').selectOption({ label: 'Any' });

  // Blocked = the stored flag or an open blocking dependency: Pay insurance
  // (flag, and blocked by Review budget), Electrical rough-in (by Order
  // countertops), Paint walls (by Electrical rough-in); Spring garden is a
  // project blocked by Kitchen remodel.
  await page.locator('[data-search-key="blocked"]').selectOption({ label: 'Blocked' });
  await expect(tasks(page)).toHaveCount(3);
  await expect(task(page, 'Pay insurance')).toBeVisible();
  await expect(task(page, 'Paint walls')).toBeVisible();
  await expect(parents(page)).toHaveCount(3);
  await expect(parent(page, 'Finance')).toBeVisible();
  await expect(parent(page, 'Spring garden')).toBeVisible();

  await page.locator('[data-search-key="blocked"]').selectOption({ label: 'Not blocked' });
  await expect(task(page, 'Pay insurance')).toHaveCount(0);
  await expect(parents(page)).toHaveCount(7);

  await page.locator('#btn-search-clear').click();
  await expect(task(page, 'Pay insurance')).toBeVisible();
  await expect(page.locator('[data-search-key="blocked"]')).toHaveValue('');
});

test('end date before/after filters', async ({ page }) => {
  await openFilters(page);
  // End on/before today+5: Clean gutters (+3), HVAC (0), Pay insurance (-2), Demo cabinets (-15), Repaint shed (-3).
  await page.locator('[data-search-key="endBefore"]').fill(ymd(5));
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await expect(task(page, 'Order countertops')).toHaveCount(0); // +6
  await expect(task(page, 'Service lawnmower')).toHaveCount(0); // no end date
  await expect(parent(page, 'Repaint shed')).toBeVisible();
  await expect(tasks(page)).toHaveCount(4);
  await expect(page.locator('#search-count')).toHaveText('5 items match');

  // Add a lower bound: today-1 .. today+5 leaves Clean gutters and HVAC.
  await page.locator('[data-search-key="endAfter"]').fill(ymd(-1));
  await expect(tasks(page)).toHaveCount(2);
  await expect(task(page, 'Pay insurance')).toHaveCount(0);
  await expect(parents(page)).toHaveCount(1);

  // Only a lower bound far in the future: just the taxes project.
  await page.locator('[data-search-key="endBefore"]').fill('');
  await page.locator('[data-search-key="endAfter"]').fill(ymd(100));
  await expect(parent(page, 'File taxes')).toBeVisible();
  await expect(parent(page, 'Kitchen remodel')).toHaveCount(0); // +45
  await expect(parents(page)).toHaveCount(1);
  await expect(tasks(page)).toHaveCount(0);

  await page.locator('#btn-search-clear').click();
  await expect(parents(page)).toHaveCount(7);
  await expect(page.locator('[data-search-key="endAfter"]')).toHaveValue('');
});

test('there are no filter templates: the Filters panel sets them, and other criteria stack on top', async ({ page }) => {
  // The Active, Backlog and Ideas buttons of earlier versions are gone (bookmarks do that job).
  await expect(page.locator('.search-preset')).toHaveCount(0);
  await expect(page.locator('.search-controls > *')).toHaveCount(3); // the search box, Filters and Clear
  await page.locator('#search-text').fill('gutters');
  await expect(tasks(page)).toHaveCount(1);
  // What a user starts with: To-Do, In-Progress and Validating (+ recently closed), no empty parents; the search still applies.
  await startingFilters(page);
  await expect(page.locator('#search-text')).toHaveValue('gutters');
  await expect(tasks(page)).toHaveCount(1);
  await expect(task(page, 'Clean gutters')).toBeVisible();
  await page.locator('#search-text').fill('');
  await expect(parents(page)).toHaveCount(6); // Maintenance, Finance, Kitchen remodel, Spring garden, File taxes (context for its To-Do task), Repaint shed
  await expect(task(page, 'Paint walls')).toHaveCount(0);       // backlog task, even under an in-progress project
  await expect(task(page, 'Service lawnmower')).toHaveCount(0); // backlog task under an Ongoing
  await expect(parent(page, 'File taxes')).toBeVisible();      // context for its To-Do task
  await expect(task(page, 'Gather W-2s')).toBeVisible();
  await expect(parent(page, 'Solar panels')).toHaveCount(0);    // no active tasks
  await expect(page.locator('#btn-filters .search-badge')).toHaveText('1'); // the statuses count as one filter
  // One more status in the panel.
  await openFilters(page);
  await expect(page.locator('[data-search-key="recentDays"]')).toHaveValue('14');
  await page.locator('[data-search-key="status:backlog"]').click();
  await expect(task(page, 'Service lawnmower')).toBeVisible();
  await page.keyboard.press('Escape');
  // The backlog alone, empty parents kept: Ongoing rows stay so backlog items can be added to them.
  await filterStatuses(page, ['backlog']);
  await expect(parent(page, 'File taxes')).toBeVisible();
  await expect(task(page, 'Gather W-2s')).toHaveCount(0);       // todo task of a backlog project
  await expect(task(page, 'Service lawnmower')).toBeVisible();  // backlog task under an Ongoing
  await expect(parent(page, 'Finance')).toBeVisible();          // Ongoing without backlog tasks, still listed
  await expect(task(page, 'Paint walls')).toBeVisible();        // backlog task under an in-progress project
  // The filters survive a reload (from #/, since a filter address would apply itself afresh).
  await page.goto('/#/');
  await page.reload();
  await expectStatuses(page, ['backlog']);
  await expect(task(page, 'Service lawnmower')).toBeVisible();
  await expect(task(page, 'Clean gutters')).toHaveCount(0);
  // Clear = no filters at all.
  await page.locator('#btn-search-clear').click();
  await expect(parents(page)).toHaveCount(7);
  await expectStatuses(page, []);
  await expect(page.locator('#btn-filters .search-badge')).toHaveCount(0);
  await expect(page.locator('#btn-search-clear')).toBeDisabled();
});

test('the old filter addresses still set exactly that filter, and keep the other criteria', async ({ page }) => {
  await page.locator('#search-text').fill('lawn');
  await page.goto('/#/backlog');
  await expectTemplate(page, 'backlog');
  await expect(page.locator('#search-text')).toHaveValue('lawn');
  await expect(tasks(page)).toHaveCount(1);
  await page.locator('#search-text').fill('');
  await page.goto('/#/ideas');
  await expectTemplate(page, 'ideas');
  await expect(parent(page, 'Solar panels')).toBeVisible();
  await page.goto('/#/active');
  await expectTemplate(page, 'active');
  await expect(page.locator('[data-search-key="hideEmpty"]')).toBeChecked();
  await expect(page.locator('[data-search-key="recentDays"]')).toHaveValue('14');
  await page.goto('/#/all');
  await expectStatuses(page, []);
  await expect(parents(page)).toHaveCount(7);
});

test('Filters narrow to the Ongoing and Project rows picked, any number of them, and their tasks', async ({ page, request }) => {
  const all = await (await request.get('/api/items')).json();
  const id = (title) => all.find((i) => i.title === title).id;
  const picked = [id('Finance'), id('Kitchen remodel')].sort((a, b) => a - b);
  const parentsOfTasks = () => tasks(page).evaluateAll((rows) => [...new Set(rows.map((r) => Number(r.dataset.parent)))].sort((a, b) => a - b));

  await openFilters(page);
  const pick = page.locator('#filter-parents');
  await expect(pick).toHaveText('Ongoing / Project');
  await expect(page.locator('.search-parents .search-label')).toHaveText('Tasks of');
  await pick.click();
  const list = page.locator('.multi-panel');
  await expect(list.locator('.multi-opt')).toHaveCount(7); // every Ongoing and Project, grouped
  await expect(list.locator('.multi-group')).toHaveText(['Ongoing', 'Projects']);
  // One, then another: the list and the panel stay open while boxes are ticked.
  await list.locator('.multi-opt', { hasText: 'Finance' }).click();
  await expect(parents(page)).toHaveCount(1);
  await expect(parent(page, 'Finance')).toBeVisible();
  await expect(list).toBeVisible();
  await expect(page.locator('#search-panel')).toBeVisible();
  await list.locator('.multi-opt', { hasText: 'Kitchen remodel' }).click();
  await expect(parents(page)).toHaveCount(2);
  await expect(parent(page, 'Kitchen remodel')).toBeVisible();
  expect(await parentsOfTasks()).toEqual(picked);
  const shown = 2 + await tasks(page).count();
  await expect(page.locator('#search-count')).toHaveText(`${shown} items match`);
  await expect(pick.locator('.badge')).toHaveText('2');
  await expect(pick).toHaveAttribute('title', /Finance.*Kitchen remodel/);
  await expect(page.locator('#btn-filters .search-badge')).toHaveText('1');
  await expect.poll(async () => JSON.parse((await prefsOf(request)).filters).parents).toEqual(picked);
  await expect(page.locator('#toast')).toBeHidden(); // the server took them
  // The list's own search box narrows the list, not the page.
  await list.locator('.multi-search').fill('garden');
  await expect(list.locator('.multi-opt')).toHaveCount(1);
  await expect(parents(page)).toHaveCount(2);
  // Escape shuts the list, then the panel.
  await page.keyboard.press('Escape');
  await expect(list).toHaveCount(0);
  await expect(page.locator('#search-panel')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#search-panel')).toBeHidden();

  // The other filters and the search stack on top.
  await page.locator('#search-text').fill('budget');
  await expect(tasks(page)).toHaveCount(1);
  await expect(task(page, 'Review budget')).toBeVisible();
  await page.locator('#search-text').fill('');
  await expect(parents(page)).toHaveCount(2);
  // Flat: the tasks of those two and no others; the Timeline and the Matrix list the same.
  await page.locator('#btn-flat').click();
  await expect(page.locator('.table.items.flat')).toBeVisible();
  expect(await tasks(page).count()).toBe(shown - 2);
  expect(await parentsOfTasks()).toEqual(picked);
  await openView(page, 'matrix');
  expect(await parentsOfTasks()).toEqual(picked);
  await openView(page, 'table');
  await page.locator('#btn-nested').click();
  // Remembered across a reload.
  await page.goto('/#/');
  await page.reload();
  await expect(parents(page)).toHaveCount(2);
  await expect(page.locator('#filter-parents .badge')).toHaveText('2');
  // A parent that is no longer there picks nothing; when none of them is, the filter is off.
  const me = (await (await request.get('/api/me')).json()).user;
  const stored = JSON.parse((await prefsOf(request)).filters);
  await request.patch(`/api/users/${me.id}/prefs`, { data: { filters: JSON.stringify({ ...stored, parents: [picked[0], 999999] }) } });
  await page.reload();
  await expect(parents(page)).toHaveCount(1);
  await request.patch(`/api/users/${me.id}/prefs`, { data: { filters: JSON.stringify({ ...stored, parents: [999999] }) } });
  await page.reload();
  await expect(parents(page)).toHaveCount(7);
  await expect(page.locator('#btn-filters .search-badge')).toHaveCount(0);
  await expect(page.locator('#btn-search-clear')).toBeDisabled();
  // Clear takes the choice away with the rest.
  await openFilters(page);
  await page.locator('#filter-parents').click();
  await page.locator('.multi-panel .multi-opt', { hasText: 'Maintenance' }).click();
  await expect(parents(page)).toHaveCount(1);
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await page.locator('#btn-search-clear').click();
  await expect(parents(page)).toHaveCount(7);
  await expect(page.locator('#filter-parents .badge')).toBeHidden();
});

test('typing in the search box keeps the caret where it is across the re-renders it triggers', async ({ page }) => {
  await page.goto('/#/all');
  const box = page.locator('#search-text');
  await box.click();
  await box.pressSequentially('gut', { delay: 80 }); // slower than the 150 ms debounce: each keystroke re-renders
  await page.waitForTimeout(300);
  await expect(box).toBeFocused();
  await expect(box).toHaveValue('gut');
  expect(await box.evaluate((e) => [e.selectionStart, e.selectionEnd])).toEqual([3, 3]);
  // A caret moved into the middle stays there too, including over a re-render caused elsewhere (a save).
  await box.press('Home');
  await box.press('ArrowRight');
  await page.waitForTimeout(300);
  expect(await box.evaluate((e) => e.selectionStart)).toBe(1);
  await page.evaluate(() => document.querySelector('.row.task .status select').dispatchEvent(new Event('change', { bubbles: true })));
  await page.waitForTimeout(400);
  await expect(box).toBeFocused();
  expect(await box.evaluate((e) => e.selectionStart)).toBe(1);
  await box.fill('');
});
