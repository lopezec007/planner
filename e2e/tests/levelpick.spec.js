import { test, expect, pickView } from '../fixtures.js';

// The Importance and Urgency cells open a dropdown of every value with its
// description from Settings (cells.js levelList), by mouse or keyboard,
// while the single keys (0-9, ~ for 10, - for -1 in importance) go on
// setting the value at once, with the list open or not.

const settings = async (request) => (await request.get('/api/settings')).json();
const LONG = `Must be done before anything else this week, whatever else is planned, ${'and then some more words '.repeat(5)}`.trim().slice(0, 200);

let before, project, task;
test.beforeAll(async ({ request }) => {
  before = await settings(request);
  await request.patch('/api/settings', { data: {
    urgency_descriptions: JSON.stringify({ 10: LONG, 7: 'This week', 3: 'Some day' }),
    importance_descriptions: JSON.stringify({ '-1': 'Not important at all', 8: 'Matters a lot' }),
  } });
});
test.afterAll(async ({ request }) => {
  await request.patch('/api/settings', { data: { urgency_descriptions: before.urgency_descriptions, importance_descriptions: before.importance_descriptions } });
});
test.beforeEach(async ({ request }) => {
  project = await (await request.post('/api/items', { data: { type: 'project', title: 'L Project', status: 'todo' } })).json();
  task = await (await request.post('/api/items', { data: { type: 'task', parent_id: project.id, title: 'L Task', status: 'todo', urgency: 5, importance: 5 } })).json();
});
test.afterEach(async ({ request }) => { await request.delete(`/api/items/${project.id}`); });

const stored = async (request, field) => (await (await request.get(`/api/items/${task.id}`)).json())[field];
const cell = (page, field) => page.locator(`.row[data-id="${task.id}"] input[name=${field}]`);
const list = (page) => page.locator('.level-pick');
const option = (page, v) => page.locator(`.level-pick .level-opt[data-value="${v}"]`);

test('a click opens the list of every value with its description; a click on one sets it', async ({ page, request }) => {
  await page.goto('/#/all');
  await cell(page, 'urgency').click();
  await expect(list(page)).toBeVisible();
  await expect(cell(page, 'urgency')).toHaveAttribute('aria-expanded', 'true');
  // Highest first, every value, described or not.
  expect(await page.locator('.level-pick .level-opt').evaluateAll((os) => os.map((o) => o.dataset.value))).toEqual(['10', '9', '8', '7', '6', '5', '4', '3', '2', '1', '0']);
  await expect(option(page, 7).locator('.level-text')).toHaveText('This week');
  await expect(option(page, 6).locator('.level-text')).toHaveText('No description');
  await expect(option(page, 10).locator('.level-text')).toHaveText(LONG);
  // The current one is ticked and highlighted; the numbers wear their ramp colours.
  await expect(option(page, 5)).toHaveClass(/current/);
  await expect(option(page, 5)).toHaveAttribute('aria-selected', 'true');
  await expect(option(page, 5)).toHaveClass(/active/);
  await expect(option(page, 7).locator('.level-num')).toHaveClass(/hl-level/);
  // A long description wraps inside the list, which stays within the window.
  const box = await list(page).boundingBox();
  expect(box.width).toBeLessThanOrEqual(362);
  expect(box.x + box.width).toBeLessThanOrEqual(1500);
  const longBox = await option(page, 10).boundingBox();
  const shortBox = await option(page, 7).boundingBox();
  expect(longBox.height).toBeGreaterThan(shortBox.height * 2);
  expect(longBox.width).toBeLessThanOrEqual(box.width);

  await option(page, 7).click();
  await expect(list(page)).toHaveCount(0);
  await expect.poll(() => stored(request, 'urgency')).toBe(7);
  await redrawn(page, 'urgency');
  await expect(cell(page, 'urgency')).toHaveValue('7');
  await expect(cell(page, 'urgency')).toBeFocused(); // the cell keeps the focus
  await expect(cell(page, 'urgency')).toHaveAttribute('title', 'Urgency 7: This week');

  // Importance lists -1 too; a click on the box again, or elsewhere, closes it.
  await cell(page, 'importance').click();
  await expect(page.locator('.level-pick .level-opt')).toHaveCount(12);
  await expect(option(page, -1).locator('.level-text')).toHaveText('Not important at all');
  await cell(page, 'importance').click();
  await expect(list(page)).toHaveCount(0);
  await cell(page, 'importance').click();
  await expect(list(page)).toBeVisible();
  await page.locator('body').click({ position: { x: 5, y: 600 } });
  await expect(list(page)).toHaveCount(0);
  expect(await stored(request, 'importance')).toBe(5);
});

// A value picked from the list is saved and the table drawn again, a moment
// later; the box that was picked in carries a mark until then. A key pressed
// before the redraw can lose the focus to it, so the tests wait for it.
const redrawn = (page, field) => expect(cell(page, field)).not.toHaveAttribute('data-level-picked');

test('from the keyboard: Space or Alt+Down opens it, the arrows move, Enter picks, Escape closes; Tab goes on as before', async ({ page, request }) => {
  await page.goto('/#/all');
  await cell(page, 'importance').focus();
  await expect(list(page)).toHaveCount(0); // reaching the cell does not open it
  await page.keyboard.press('Space');
  await expect(list(page)).toBeVisible();
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('ArrowUp');
  await expect(option(page, 7)).toHaveClass(/active/);
  await expect(cell(page, 'importance')).toHaveAttribute('aria-activedescendant', 'level-opt-importance-7');
  await expect(cell(page, 'importance')).toHaveValue('5'); // the arrows move the highlight, not the value
  await page.keyboard.press('Enter');
  await expect(list(page)).toHaveCount(0);
  await expect.poll(() => stored(request, 'importance')).toBe(7);
  await redrawn(page, 'importance');
  await expect(cell(page, 'importance')).toBeFocused();

  // Alt+Down opens; End goes to the lowest; Escape closes without a change.
  await page.keyboard.press('Alt+ArrowDown');
  await expect(list(page)).toBeVisible();
  await expect(option(page, 7)).toHaveClass(/active/);
  await page.keyboard.press('End');
  await expect(option(page, -1)).toHaveClass(/active/);
  await page.keyboard.press('Escape');
  await expect(list(page)).toHaveCount(0);
  await expect(cell(page, 'importance')).toBeFocused();
  expect(await stored(request, 'importance')).toBe(7);

  // Home, then Enter: 10.
  await page.keyboard.press('Space');
  await page.keyboard.press('Home');
  await page.keyboard.press('Enter');
  await expect.poll(() => stored(request, 'importance')).toBe(10);
  await redrawn(page, 'importance');

  // Tab with the list open closes it and moves on to the next cell, as without it.
  await expect(cell(page, 'importance')).toBeFocused();
  await page.keyboard.press('Space');
  await expect(list(page)).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(list(page)).toHaveCount(0);
  await expect(cell(page, 'urgency')).toBeFocused();
  await page.keyboard.press('Shift+Tab');
  await expect(cell(page, 'importance')).toBeFocused();
  await expect(list(page)).toHaveCount(0);
  expect(await stored(request, 'importance')).toBe(10);
});

test('the single keys set the value at once, with the list closed or open', async ({ page, request }) => {
  await page.goto('/#/all');
  // Closed: as always, and no list comes up. (The save redraws the row and,
  // as before, the focus does not survive it: the cell is focused again.)
  await cell(page, 'urgency').focus();
  await page.keyboard.press('3');
  await expect.poll(() => stored(request, 'urgency')).toBe(3);
  await redrawn(page, 'urgency');
  await expect(cell(page, 'urgency')).toHaveValue('3');
  await expect(list(page)).toHaveCount(0);
  await cell(page, 'urgency').focus();
  await page.keyboard.press('~');
  await expect.poll(() => stored(request, 'urgency')).toBe(10);
  await redrawn(page, 'urgency');
  await expect(list(page)).toHaveCount(0);

  // Open: the key sets the value and closes the list.
  await cell(page, 'urgency').click();
  await expect(list(page)).toBeVisible();
  await page.keyboard.press('8');
  await expect(list(page)).toHaveCount(0);
  await expect.poll(() => stored(request, 'urgency')).toBe(8);
  await redrawn(page, 'urgency');
  await expect(cell(page, 'urgency')).toHaveValue('8');
  await cell(page, 'importance').click();
  await expect(list(page)).toBeVisible();
  await page.keyboard.press('-');
  await expect(list(page)).toHaveCount(0);
  await expect.poll(() => stored(request, 'importance')).toBe(-1);
  await redrawn(page, 'importance');
  await expect(cell(page, 'importance')).toHaveValue('-1');
  // Anything else typed with the list open is refused, as without it.
  await cell(page, 'importance').click();
  await expect(list(page)).toBeVisible();
  for (const key of ['e', 'x', '+', '.']) await page.keyboard.press(key);
  await expect(cell(page, 'importance')).toHaveValue('-1');
  await page.keyboard.press('`'); // 10, the ~ key unshifted
  await expect.poll(() => stored(request, 'importance')).toBe(10);
  await redrawn(page, 'importance');
  // Urgency has no -1, with the list open or not.
  await cell(page, 'urgency').click();
  await page.keyboard.press('-');
  await expect(list(page)).toBeVisible();
  await expect(cell(page, 'urgency')).toHaveValue('8');
  await page.keyboard.press('Escape');
});

test('the new-row editor, Flat and the multi-column table have it too', async ({ page, request }) => {
  await page.goto('/#/all');
  // A new task: the pick goes into the draft, saved with the row.
  await page.locator(`.row.parent[data-id="${project.id}"] button[aria-label^="Add a task"]`).click();
  const draft = page.locator('.row[data-editing="new"]').first();
  await draft.locator('input[name=title]').fill('L Draft');
  await draft.locator('input[name=urgency]').click();
  await expect(list(page)).toBeVisible();
  await option(page, 9).click();
  await expect(page.locator('.row[data-editing="new"] input[name=urgency]')).toHaveValue('9');
  await page.locator('.row[data-editing="new"] input[name=importance]').focus();
  await page.keyboard.press('2');
  await expect(page.locator('.row[data-editing="new"] input[name=importance]')).toHaveValue('2');
  await page.locator('.row[data-editing="new"] input[name=title]').press('Enter');
  await expect.poll(async () => {
    const it = (await (await request.get('/api/items')).json()).find((i) => i.title === 'L Draft');
    return it && [it.urgency, it.importance];
  }).toEqual([9, 2]);

  // Flat.
  await pickView(page, '#btn-flat');
  await expect(page.locator('.table')).toHaveClass(/flat/);
  await cell(page, 'urgency').click();
  await option(page, 3).click();
  await expect.poll(() => stored(request, 'urgency')).toBe(3);
  await redrawn(page, 'urgency');
  await pickView(page, '#btn-nested');

  // Several columns side by side.
  await page.setViewportSize({ width: 3400, height: 900 });
  await pickView(page, '#btn-multicol');
  await expect(page.locator('.table')).toHaveClass(/multicol/);
  await cell(page, 'importance').click();
  await expect(list(page)).toBeVisible();
  await option(page, 8).click();
  await expect.poll(() => stored(request, 'importance')).toBe(8);
  await redrawn(page, 'importance');
  await expect(page.locator('.table')).toHaveClass(/multicol/);
});
