import { test, expect, openView, pickView, viewClick } from '../fixtures.js';

// Icon toolbar with tooltips, tiny sort-position badges, hidable columns,
// the firm-date pin, attachments beside the dependencies, key-only
// dependency chips with a tooltip, and the Move dropdown closing on an
// outside click.

const byTitle = async (request, title) => (await (await request.get('/api/items')).json()).find((i) => i.title === title);

test('toolbar buttons are icons with mouseover descriptions and accessible names', async ({ page }) => {
  await page.goto('/#/all');
  for (const [id, name] of [['btn-expand-all', 'Expand all'], ['btn-collapse-all', 'Collapse all'],
    ['btn-filters', 'Filters'], ['btn-search-clear', 'Clear'], ['btn-sort', 'Sort'], ['btn-columns', 'Columns'], ['btn-colors', 'Colours'], ['btn-view', 'View'],
    ['btn-nested', 'Nested'], ['btn-flat', 'Flat'], ['btn-wide', 'Wide'], ['btn-narrow', 'Narrow']]) {
    const b = page.locator(`#${id}`);
    await expect(b).toHaveAttribute('aria-label', name);
    expect((await b.getAttribute('title') || '').length).toBeGreaterThan(5);
    expect((await b.textContent()).trim().length).toBeLessThan(3); // no words (at most a count)
  }
  // New is the one button in words: a menu of the two kinds of row to add.
  await expect(page.locator('#btn-new')).toHaveAttribute('aria-label', 'New');
  await expect(page.locator('#btn-new')).toHaveText('');
  await expect(page.locator('#btn-new')).toHaveAttribute('aria-haspopup', 'menu');
  expect((await page.locator('#btn-new').getAttribute('title')).length).toBeGreaterThan(5);
  await page.locator('#btn-new').click();
  await expect(page.locator('.menu [role=menuitem]')).toHaveText([/^Ongoing/, /^Project/]);
  await expect(page.locator('#btn-new-ongoing')).toHaveAttribute('title', /New Ongoing/);
  await expect(page.locator('#btn-new-project')).toHaveAttribute('title', /New Project/);
  await page.keyboard.press('Escape');
  await expect(page.locator('.menu')).toHaveCount(0);
  // The views are the title bar's navigation: icons too, named in their labels and tooltips.
  expect(await page.locator('#nav a').evaluateAll((as) => as.map((a) => a.getAttribute('aria-label')))).toEqual(['Table', 'Timeline', 'Matrix']);
  expect(await page.locator('#nav a svg.icon').count()).toBe(3);
  await expect(page.locator('#nav a[aria-current="page"]')).toHaveAttribute('aria-label', 'Table');
  // The filter templates of earlier versions are not there.
  await expect(page.locator('.search-preset')).toHaveCount(0);
  // The items' controls fit beside the navigation at 1500px: one line.
  const lines = async () => new Set(await page.locator('.topbar').evaluate((bar) => [...bar.querySelectorAll('button, a, input, select')]
    .filter((n) => n.offsetParent).map((n) => Math.round((n.getBoundingClientRect().top + n.getBoundingClientRect().bottom) / 20)))).size;
  expect(await lines()).toBe(1);
  expect(await page.locator('.topbar').evaluate((e) => e.getBoundingClientRect().height)).toBeLessThan(60);
  // A narrower window gives them the line under it: two lines, no more.
  await page.setViewportSize({ width: 900, height: 900 });
  await expect(page.locator('.topbar')).toHaveClass(/stacked/);
  expect(await lines()).toBe(2);
  expect(await page.locator('.topbar').evaluate((e) => e.getBoundingClientRect().height)).toBeLessThan(100);
  await page.setViewportSize({ width: 1500, height: 900 });
  // Settings has only the scratch pad button there: one line.
  await page.goto('/#/settings');
  await expect(page.locator('#toolbar #btn-scratch')).toBeVisible();
  await expect(page.locator('#toolbar button')).toHaveCount(1);
  expect(await page.locator('.topbar').evaluate((e) => e.getBoundingClientRect().height)).toBeLessThan(60);
});

test('sort-position badges sit under the arrow, whole, and the Urg/Imp labels stay visible', async ({ page }) => {
  await page.goto('/#/all');
  await page.locator('.row.header [data-sort="urgency"]').click();
  await page.locator('.row.header [data-sort="importance"]').click();
  for (const [key, n] of [['urgency', '1'], ['importance', '2']]) {
    const h = page.locator(`.row.header [data-sort="${key}"]`);
    await expect(h.locator('.sort-index')).toHaveText(n);
    const cell = await h.boundingBox();
    const label = await h.locator('.sort-label').boundingBox();
    const glyph = await h.locator('.sort-glyph').boundingBox();
    const badge = await h.locator('.sort-index').boundingBox();
    const header = await page.locator('.row.header').boundingBox();
    expect(label.x + label.width).toBeLessThanOrEqual(cell.x + cell.width + 0.5);   // label not clipped
    expect(badge.x + badge.width).toBeLessThanOrEqual(cell.x + cell.width + 0.5);   // badge whole, inside the cell
    expect(badge.x).toBeGreaterThanOrEqual(cell.x - 0.5);
    expect(badge.height).toBeLessThan(11);
    expect(badge.y).toBeGreaterThanOrEqual(glyph.y + glyph.height - 1);             // right under the arrow glyph
    expect(Math.abs((badge.x + badge.width / 2) - (glyph.x + glyph.width / 2))).toBeLessThan(3); // centred on it
    expect(badge.y + badge.height).toBeLessThanOrEqual(header.y + header.height + 0.5); // within the header row
    expect(header.height).toBe(36);
  }
  const urg = page.locator('.row.header [data-sort="urgency"]');
  for (let i = 0; i < 2; i++) { await urg.click(); } // off
  await page.locator('.row.header [data-sort="importance"]').click();
  await page.locator('.row.header [data-sort="importance"]').click();
  await expect(page.locator('#sort-badge')).toHaveCount(0);
});

test('columns can be hidden and shown from the Columns menu, per user, and the detail row follows', async ({ page }) => {
  await page.goto('/#/all');
  await expect(page.locator('.row.header [data-sort="owner"]')).toBeVisible();
  const row = page.locator('.row.task', { hasText: 'Clean gutters' });
  await expect(row.locator('.chip-pick[data-name=owner]')).toBeVisible();
  await viewClick(page, '#btn-columns');
  await expect(page.locator('#columns-panel')).toBeVisible();
  await page.locator('#columns-panel input[data-column=owner]').uncheck();
  await expect(page.locator('.row.header [data-sort="owner"]')).toHaveCount(0);
  await expect(page.locator('.row.task', { hasText: 'Clean gutters' }).locator('.chip-pick[data-name=owner]')).toHaveCount(0);
  await expect(page.locator('#columns-badge')).toHaveText('1');
  await page.locator('#columns-panel input[data-column=key]').uncheck();
  await expect(page.locator('.row.header [data-sort="key"]')).toHaveCount(0);
  await expect(page.locator('.key-text')).toHaveCount(0);
  await expect(page.locator('.row.task .actions .drag-handle').first()).toBeAttached(); // the handle lives in the actions, so it stays
  // The description still sits under the title column.
  await page.locator('.row.task', { hasText: 'Clean gutters' }).locator('.toggle button').click();
  const title = await page.locator('.row.task', { hasText: 'Clean gutters' }).locator('.title').boundingBox();
  const desc = await page.locator('.row.description[data-desc-for] > .title').boundingBox();
  expect(Math.abs(title.x - desc.x)).toBeLessThan(1);
  await expect(page.locator('.table')).toHaveAttribute('data-columns', /^collapse title status assignee/);
  await page.reload();
  await expect(page.locator('.row.header [data-sort="owner"]')).toHaveCount(0); // a preference
  await viewClick(page, '#btn-columns');
  await page.locator('#columns-panel .columns-all').click();
  await expect(page.locator('.row.header [data-sort="owner"]')).toBeVisible();
  await expect(page.locator('.row.header [data-sort="key"]')).toBeVisible();
  // Flat adds the Ongoing / Project columns to the menu.
  await pickView(page, '#btn-flat');
  await viewClick(page, '#btn-columns');
  await page.locator('#columns-panel input[data-column=parent]').uncheck();
  await expect(page.locator('.row.header [data-sort="parent"]')).toHaveCount(0);
  await expect(page.locator('.row.task .parent-ref')).toHaveCount(0);
  await page.locator('#columns-panel input[data-column=parent]').check();
  await pickView(page, '#btn-nested');
  await openView(page, 'timeline');
  await expect(page.locator('#btn-columns')).toBeDisabled();
  await openView(page, 'table');
});

test('the firm toggle shows ~ for approximate and a pin for firm', async ({ page, request }) => {
  const gutters = await byTitle(request, 'Clean gutters'); // end date, not firm
  try {
    await page.goto('/#/all');
    const t = page.locator('.row.task', { hasText: 'Clean gutters' }).locator('button[name=end_firm]');
    await expect(t).toHaveText('~');
    await expect(t).toHaveAttribute('aria-pressed', 'false');
    await t.click();
    await expect(page.locator('.row.task', { hasText: 'Clean gutters' }).locator('button[name=end_firm]')).toHaveText('📌');
    await expect(page.locator('.row.task', { hasText: 'Clean gutters' }).locator('button[name=end_firm]')).toHaveClass(/firm/);
    await expect.poll(async () => (await byTitle(request, 'Clean gutters')).end_firm).toBe(true);
    await page.locator('.row.task', { hasText: 'Clean gutters' }).locator('button[name=end_firm]').click();
    await expect(page.locator('.row.task', { hasText: 'Clean gutters' }).locator('button[name=end_firm]')).toHaveText('~');
  } finally {
    await request.patch(`/api/items/${gutters.id}`, { data: { end_firm: gutters.end_firm } });
  }
});

test('dependency chips show the key only with the item in a tooltip; attachments sit to the right of them', async ({ page, request }) => {
  const insurance = await byTitle(request, 'Pay insurance'); // blocked by Review budget
  const budget = await byTitle(request, 'Review budget');
  await page.goto('/#/all');
  await page.locator('.row.task', { hasText: 'Pay insurance' }).locator('.toggle button').click();
  const chip = page.locator(`.row.description[data-desc-for="${insurance.id}"] .dep-chip[data-id="${budget.id}"]`);
  await expect(chip.locator('.dep-key')).toHaveText(budget.key);
  await expect(chip.locator('.dep-title')).toHaveCount(0);
  await chip.hover();
  const tip = page.locator('.item-tip');
  await expect(tip).toBeVisible();
  await expect(tip.locator('.tip-key')).toHaveText(budget.key);
  await expect(tip.locator('.tip-title')).toHaveText('Review budget');
  await expect(tip).toContainText('In-Progress');
  await page.mouse.move(5, 600);
  await expect(tip).toBeHidden();
  const deps = await page.locator(`.row.description[data-desc-for="${insurance.id}"] .deps`).boundingBox();
  const files = await page.locator(`.attachments[data-attachments="${insurance.id}"]`).boundingBox();
  const desc = await page.locator(`.row.description[data-desc-for="${insurance.id}"] > .title`).boundingBox();
  expect(files.x).toBeGreaterThan(deps.x + deps.width - 1);          // right of the dependencies
  expect(Math.abs(files.y - deps.y)).toBeLessThan(8);                 // on the same line
  expect(desc.x + desc.width).toBeLessThanOrEqual(deps.x + 1);        // not squeezing the description
});

test('the Move search box closes on a click elsewhere', async ({ page }) => {
  await page.goto('/#/all');
  const row = page.locator('.row.task', { hasText: 'Clean gutters' });
  await row.locator('button.reparent').click();
  await expect(row.locator('input[name=reparent]')).toBeVisible();
  await page.mouse.click(5, 600); // one click, anywhere
  await expect(row.locator('button.reparent')).toBeVisible();
  await expect(row.locator('input[name=reparent]')).toHaveCount(0);
});
