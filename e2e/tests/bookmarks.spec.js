import { test, expect, become, asSam, prefsOf, clearBookmarks, openView } from '../fixtures.js';

// Bookmarked views (bookmarks.js): the toolbar's Bookmarks menu saves the
// view as it is (view, filters, search, Nested or Flat, sort, columns,
// width, History) under a name, and puts it back when chosen, or when its
// address (#/view/<id>) is opened. They are the user's own, kept on the
// server. Evan's are deleted before each test (fixtures.js); Sam's here.

const button = (page) => page.locator('#btn-bookmarks');
const menu = (page) => page.locator('#bookmarks-menu');
const entry = (page, name) => menu(page).locator('.bm-row', { hasText: name });
const preset = (page, name) => page.locator(`.search-preset[data-preset=${name}]`);
const mine = async (api) => {
  const me = (await (await api.get('/api/me')).json()).user;
  return (await api.get(`/api/users/${me.id}/bookmarks`)).json();
};

async function save(page, name) {
  await button(page).click();
  await menu(page).locator('#bm-save').click();
  await page.locator('.modal input[type=text]').fill(name);
  await page.locator('.modal input[type=text]').press('Enter');
  await expect(page.locator('.modal')).toHaveCount(0);
}

test.afterEach(async ({ request }) => { await clearBookmarks(asSam(request)); });

test('save the view as it is, change everything, and get it back from the menu', async ({ page, request }) => {
  await page.goto('/#/backlog');
  await expect(preset(page, 'backlog')).toHaveAttribute('aria-pressed', 'true');
  await page.locator('#btn-flat').click();
  await page.locator('#btn-history').click();
  await page.locator('#btn-narrow').click();
  await page.locator('#search-text').fill('mower');
  await openView(page, 'timeline');
  await expect(button(page)).not.toHaveClass(/active/);
  await save(page, 'Backlog on the timeline');
  // The view on screen is the bookmark now: the button says so.
  await expect(button(page)).toHaveClass(/active/);
  await expect(button(page)).toHaveAttribute('title', /“Backlog on the timeline” is the view on screen/);
  const [b] = await mine(request);
  expect(b.name).toBe('Backlog on the timeline');
  expect(b.view).toMatchObject({ view: 'timeline', flat: '1', history: '1', narrow: '1', search: 'mower' });
  expect(JSON.parse(b.view.filters).statuses).toEqual(['backlog']);

  // Change all of it.
  await openView(page, 'table');
  await page.goto('/#/active');
  await page.locator('#btn-nested').click();
  await page.locator('#btn-history').click();
  await page.locator('#btn-wide').click();
  await page.locator('#search-text').fill('');
  await expect(button(page)).not.toHaveClass(/active/);

  // Back again.
  await button(page).click();
  await expect(entry(page, 'Backlog on the timeline').locator('a')).toHaveAttribute('href', `#/view/${b.id}`);
  await entry(page, 'Backlog on the timeline').locator('a').click();
  await expect(page.locator('#main > [data-view="timeline"]')).toBeVisible();
  await expect(page).toHaveURL(/#\/timeline$/);
  await expect(page.locator('#search-text')).toHaveValue('mower');
  await expect(preset(page, 'backlog')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#btn-history')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#btn-flat')).toHaveClass(/active/);
  await expect(button(page)).toHaveClass(/active/);
  // The "last view" preferences follow, as if set by hand.
  await expect.poll(async () => prefsOf(request)).toMatchObject({ view: 'timeline', flat: '1', history: '1', narrow: '1' });
  await page.reload();
  await expect(page.locator('#main > [data-view="timeline"]')).toBeVisible();
  await expect(page.locator('#btn-flat')).toHaveClass(/active/);
});

test('update, rename, reorder and delete from the menu; names are unique', async ({ page, request }) => {
  await page.goto('/#/active');
  await save(page, 'First');
  await page.goto('/#/backlog');
  await save(page, 'Second');
  await button(page).click();
  await expect(menu(page).locator('.bm-row')).toHaveText(['First', 'Second']);
  await expect(entry(page, 'Second')).toHaveClass(/current/);

  // Move "Second" up.
  await entry(page, 'Second').locator('.bm-up').click();
  await expect(menu(page).locator('.bm-row')).toHaveText(['Second', 'First']);
  expect((await mine(request)).map((b) => b.name)).toEqual(['Second', 'First']);

  // Make "First" the view on screen (Backlog).
  await entry(page, 'First').locator('.bm-update').click();
  await expect.poll(async () => JSON.parse((await mine(request)).find((b) => b.name === 'First').view.filters).statuses).toEqual(['backlog']);

  // Rename: a name already taken is refused.
  await entry(page, 'First').locator('.bm-rename').click();
  await page.locator('.modal input[type=text]').fill('second');
  await page.locator('.modal input[type=text]').press('Enter');
  await expect(page.locator('#toast')).toContainText('already have a bookmark called');
  await button(page).click();
  await entry(page, 'First').locator('.bm-rename').click();
  await page.locator('.modal input[type=text]').fill('Backlog again');
  await page.locator('.modal input[type=text]').press('Enter');
  await button(page).click();
  await expect(menu(page).locator('.bm-row')).toHaveText(['Second', 'Backlog again']);

  // Delete.
  await entry(page, 'Second').locator('.bm-trash').click();
  await page.locator('.modal-foot button', { hasText: 'Delete' }).click();
  await expect.poll(async () => (await mine(request)).map((b) => b.name)).toEqual(['Backlog again']);

  // Escape closes the menu and gives the focus back to the button.
  await button(page).click();
  await expect(menu(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu(page)).toHaveCount(0);
  await expect(button(page)).toBeFocused();
});

test('a bookmark\'s address applies it on loading; one that is not yours says so', async ({ page, request }) => {
  const me = (await (await request.get('/api/me')).json()).user;
  const res = await request.post(`/api/users/${me.id}/bookmarks`, { data: { name: 'Matrix of the backlog', view: {
    view: 'matrix', filters: JSON.stringify({ types: [], statuses: ['backlog'], recent_days: 0, recent_auto: false, hide_empty_parents: false, owner: '', assignee: '', blocked: '', end_after: '', end_before: '' }),
  } } });
  expect(res.status()).toBe(201);
  const b = await res.json();
  await page.goto(`/#/view/${b.id}`);
  await expect(page.locator('#main > [data-view="matrix"]')).toBeVisible();
  await expect(page).toHaveURL(/#\/matrix$/);
  await expect(preset(page, 'backlog')).toHaveAttribute('aria-pressed', 'true');
  await expect(button(page)).toHaveClass(/active/);

  // From the table, typed into the address bar.
  await openView(page, 'table');
  await page.evaluate((id) => { location.hash = `#/view/${id}`; }, b.id);
  await expect(page.locator('#main > [data-view="matrix"]')).toBeVisible();

  // Not one of Evan's.
  await page.goto('/#/view/999999');
  await expect(page.locator('#toast')).toContainText('not one of yours');
  await expect(page.locator('#main > [data-view="matrix"]')).toBeVisible(); // the last view, as it was
});

test('bookmarks are private: Sam neither sees nor reaches Evan\'s', async ({ page, request }) => {
  await page.goto('/#/backlog');
  await save(page, 'Evan only');
  await expect.poll(async () => (await mine(request)).length).toBe(1);
  const [b] = await mine(request);
  const evan = (await (await request.get('/api/me')).json()).user;
  const sam = asSam(request);
  expect(await mine(sam)).toEqual([]);
  expect((await sam.get(`/api/users/${evan.id}/bookmarks`)).status()).toBe(403);
  expect((await sam.delete(`/api/users/${evan.id}/bookmarks/${b.id}`)).status()).toBe(403);

  await become(page, 'Sam');
  await page.goto('/#/active');
  await page.reload();
  await button(page).click();
  await expect(menu(page)).toContainText('No bookmarks yet');
  await expect(entry(page, 'Evan only')).toHaveCount(0);
  await page.keyboard.press('Escape');
  // Typed into the address bar (set here, not with goto: Firefox drops the
  // fragment when the request is routed to Sam's instance).
  await page.evaluate((id) => { location.hash = `#/view/${id}`; }, b.id);
  await expect(page.locator('#toast')).toContainText('not one of yours');
  await become(page, 'Evan');
});

test('a bookmark saved in one tab shows in another\'s menu at once', async ({ page, context }) => {
  const other = await context.newPage();
  await other.goto('/#/active');
  await expect(other.locator('#btn-bookmarks')).toBeVisible();
  await page.goto('/#/backlog');
  await save(page, 'From the other tab');
  await expect(other.locator('#btn-bookmarks')).not.toHaveClass(/active/); // Active, not Backlog
  await other.locator('#btn-bookmarks').click();
  await expect(other.locator('#bookmarks-menu .bm-row', { hasText: 'From the other tab' })).toBeVisible();
  await other.close();
});
