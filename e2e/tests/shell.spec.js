// The title bar and the page around it are Burrow's (the shared front end
// under _ui/): the same in every app. These tests are about how Planner sits
// in it: who the user is, what the bar holds, the views as its navigation,
// and that the pages keep their shape under it at a desk and on a phone.
import { test, expect, openView, expectTemplate, resetPrefs } from '../fixtures.js';

test('the title bar is Burrow\'s: the way home, the tick, the views, the version, the gear and the user', async ({ page, request }) => {
  const me = await (await request.get('/api/me')).json();
  expect(me).toEqual({ user: { id: expect.any(Number), name: 'Evan', color: null, is_admin: true } });

  await page.goto('/');
  await expect(page).toHaveURL(/#\/table$/);
  await expect(page).toHaveTitle('Table · Planner');
  for (const id of ['#btn-burrow', '.brand', '#nav', '#toolbar', '#app-version', '#btn-settings', '#user-menu']) await expect(page.locator(`.topbar ${id}`), id).toBeAttached();
  // Left to right on one line: the views' own controls fit beside the
  // navigation at this width (1500px).
  const first = ['#btn-burrow', '.brand', '#nav', '#app-version', '#btn-settings', '#user-menu'];
  const boxes = [];
  for (const id of first) {
    await expect(page.locator(`.topbar ${id}`), id).toBeVisible();
    boxes.push(await page.locator(`.topbar ${id}`).boundingBox());
  }
  for (let i = 1; i < boxes.length; i++) {
    expect(boxes[i].x, first[i]).toBeGreaterThanOrEqual(boxes[i - 1].x + boxes[i - 1].width - 1);
    expect(Math.abs((boxes[i].y + boxes[i].height / 2) - (boxes[0].y + boxes[0].height / 2)), first[i]).toBeLessThan(6);
  }
  const tools = await page.locator('#toolbar #btn-new').boundingBox();
  expect(tools.x).toBeGreaterThan(boxes[2].x + boxes[2].width - 1); // after the navigation
  expect(tools.x + tools.width).toBeLessThan(boxes[3].x);           // before the version
  expect(Math.abs((tools.y + tools.height / 2) - (boxes[0].y + boxes[0].height / 2))).toBeLessThan(6);
  await expect(page.locator('.topbar')).not.toHaveClass(/stacked|nav-below/);
  expect((await page.locator('.topbar').boundingBox()).height).toBeLessThan(60);
  await expect(page.locator('.brand')).toHaveText('Planner');
  await expect(page.locator('.brand')).toHaveAttribute('title', /Ongoing work, projects and their tasks/);
  await expect(page.locator('.brand svg.brand-tick')).toBeVisible();
  // The views are icons in the navigation; their names are the links' labels and tooltips.
  expect(await page.locator('#nav a').evaluateAll((as) => as.map((a) => a.getAttribute('aria-label')))).toEqual(['Table', 'Timeline', 'Matrix']);
  for (const view of ['table', 'timeline', 'matrix']) {
    const a = page.locator(`#nav a[href="#/${view}"]`);
    await expect(a.locator(`svg.icon-${view}`)).toBeVisible();
    await expect(a).toHaveText('');
    await expect(a).toHaveAttribute('title', new RegExp(`^${view[0].toUpperCase()}${view.slice(1)}: `));
  }
  await expect(page.locator('#nav a[aria-current="page"]')).toHaveAttribute('aria-label', 'Table');
  await expect(page.locator('#app-version')).toHaveText(/^v\d+\.\d+\.\d+$/);
  await expect(page.locator('#app-version')).toHaveAttribute('title', /^Planner \d+\.\d+\.\d+, released \d{4}-\d\d-\d\d/);
  await expect(page.locator('#user-menu')).toHaveText('Evan');
  await expect(page.locator('body')).toHaveAttribute('data-app', 'planner');
  await expect(page.locator('body')).toHaveAttribute('data-page', 'table');

  // The same stylesheets as every Burrow app, before Planner's own (the server stamps each address with its version).
  const sheets = await page.locator('link[rel="stylesheet"]').evaluateAll((ls) => ls.map((l) => l.getAttribute('href').replace(/\?v=\w+$/, '')));
  expect(sheets).toEqual(['_ui/css/tokens.css', '_ui/css/base.css', 'css/app.css', 'css/edit.css', 'css/timeline.css', 'css/matrix.css', 'css/settings.css', 'css/search.css', 'css/scratch.css', 'css/bookmarks.css']);
  // The shared look is the shared files': Planner sets none of their tokens.
  const fonts = await page.evaluate(() => [getComputedStyle(document.body).fontFamily, getComputedStyle(document.querySelector('.topbar')).position]);
  expect(fonts[0]).toMatch(/Noto Sans|system-ui|sans-serif/);
  expect(fonts[1]).toBe('relative'); // the first row of a page that does not scroll: <main> does

  // With no portal in front (development), the Burrow menu says so.
  await page.locator('#btn-burrow').click();
  await expect(page.locator('.menu')).toContainText('Burrow is not running here');
  await page.keyboard.press('Escape');

  // The views are pages: the navigation goes to each, the address says which.
  await openView(page, 'timeline');
  await expect(page).toHaveURL(/#\/timeline$/);
  await expect(page).toHaveTitle('Timeline · Planner');
  await expect(page.locator('#nav a[aria-current="page"]')).toHaveAttribute('aria-label', 'Timeline');
  await expect(page.locator('#nav a[aria-current="page"] svg.icon-timeline')).toBeVisible();
  await expect(page.locator('.timeline-canvas')).toBeVisible();
  await openView(page, 'matrix');
  await expect(page).toHaveURL(/#\/matrix$/);
  await expect(page.locator('#panel svg.matrix-plot')).toBeVisible();
  await page.goBack();
  await expect(page.locator('.timeline-canvas')).toBeVisible();

  // The gear is Settings (one line of title bar there); the brand is the way
  // back to the Table.
  await page.locator('#btn-settings').click();
  await expect(page).toHaveURL(/#\/settings$/);
  await expect(page).toHaveTitle('Settings · Planner');
  await expect(page.locator('#btn-settings')).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#nav a[aria-current="page"]')).toHaveCount(0);
  await expect(page.locator('.settings-page .settings-section')).toHaveCount(5);
  expect((await page.locator('.topbar').boundingBox()).height).toBeLessThan(60);
  await page.locator('.brand').click();
  await expect(page).toHaveURL(/#\/table$/);
  await expect(page.locator('#main > [data-view="table"] .table.items')).toBeVisible();
});

test('the addresses of earlier versions still work', async ({ page }) => {
  // The filter routes set that filter and open the view used last.
  await page.goto('/#/ideas');
  await expect(page).toHaveURL(/#\/table$/);
  await expectTemplate(page, 'ideas');
  await expect(page.locator('.row.parent', { hasText: 'Solar panels' })).toBeVisible();
  await openView(page, 'matrix');
  // Typed while a view is on screen, one changes that view's filters where it stands.
  await page.goto('/#/backlog');
  await expect(page).toHaveURL(/#\/matrix$/);
  await expectTemplate(page, 'backlog');
  await expect(page.locator('#panel svg.matrix-plot')).toBeVisible();
  // A fresh load of one opens the view used last (the Matrix now).
  await page.goto('/#/settings');
  await expect(page.locator('.settings-page')).toBeVisible();
  await page.goto('/#/everything');
  await expect(page).toHaveURL(/#\/matrix$/);
  await expect(page.locator('#btn-search-clear')).toBeDisabled(); // no filters
  // #/users was Settings; an unknown address is the default view.
  await page.goto('/#/users');
  await expect(page).toHaveURL(/#\/settings\?section=users$/);
  await page.goto('/#/nonsense');
  await expect(page.locator('#main > [data-view="table"]')).toBeVisible();
});

test('the title bar stays put, and the table header pins just under it', async ({ page }) => {
  await page.setViewportSize({ width: 1300, height: 500 });
  await page.goto('/#/all');
  await expect(page.locator('.row.task', { hasText: 'Clean gutters' })).toBeVisible();
  const bar0 = await page.locator('.topbar').boundingBox();
  await page.mouse.move(650, 300); // over the page: that is what scrolls, under a title bar that does not
  await page.mouse.wheel(0, 400);
  await expect.poll(() => page.evaluate(() => document.querySelector('main').scrollTop)).toBeGreaterThan(200);
  const bar = await page.locator('.topbar').boundingBox();
  expect(bar.y).toBe(0);
  expect(bar.height).toBe(bar0.height);
  const head = await page.locator('.table.items .row.header').first().boundingBox();
  expect(head.y).toBeGreaterThanOrEqual(bar.height);
  expect(head.y).toBeLessThan(bar.height + 30);
  // Rows pass under the header band, not over it or between it and the bar.
  const covered = await page.evaluate(() => {
    const h = document.querySelector('.table.items .row.header').getBoundingClientRect();
    const at = document.elementFromPoint(h.left + 40, h.top + h.height / 2);
    return !!at.closest('.row.header');
  });
  expect(covered).toBe(true);
});

test('opening a panel of the toolbar leaves the title bar as it was laid out', async ({ page }) => {
  // The shell lays the bar out from what is in it, and the Filters and View
  // panels (View with its Sort, Columns and Colours sections) are in it: a tall one once made controls that
  // had a line of their own wrap beside the views instead, and a wide one
  // must not send controls that fit beside the views to a line of their own.
  const layout = () => page.evaluate(() => {
    const bar = document.querySelector('.topbar'), tools = document.querySelector('#toolbar');
    return `${bar.classList.contains('stacked') ? 'stacked' : 'one line'}, bar ${bar.offsetHeight}px, controls ${tools.offsetHeight}px`;
  });
  for (const [width, filters, want] of [[1500, '', /^one line, bar \d+px, controls 3\dpx$/], [1340, '{}', /^one line/], [1050, '', /^stacked, bar \d+px, controls 3\dpx$/], [950, '', /^stacked, bar \d+px, controls 3\dpx$/]]) {
    await resetPrefs(page.request, { filters });
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/#/table');
    await page.reload();
    await expect(page.locator('.row.task').first()).toBeVisible();
    const rest = await layout();
    expect(rest, `${width}px at rest`).toMatch(want);
    for (const id of ['btn-filters', 'btn-view']) {
      await page.locator(`#${id}`).click();
      await expect(page.locator(`#${id}`)).toHaveAttribute('aria-expanded', 'true');
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
      expect(await layout(), `${width}px with ${id} open`).toBe(rest);
      // The View menu's sections (Sort, Columns, Colours) open inside it.
      if (id === 'btn-view') for (const section of ['btn-sort', 'btn-columns', 'btn-colors']) {
        await page.locator(`#${section}`).click();
        await expect(page.locator(`#${section}`)).toHaveAttribute('aria-expanded', 'true');
        await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
        expect(await layout(), `${width}px with ${section} open`).toBe(rest);
      }
      if (id === 'btn-filters') {
        // The panel hangs under its button, at the button's left edge.
        const b = await page.locator('#btn-filters').boundingBox(), p = await page.locator('#search-panel').boundingBox();
        expect(Math.abs(p.x - b.x)).toBeLessThan(1);
        expect(p.y - (b.y + b.height)).toBeGreaterThanOrEqual(3);
        expect(p.y - (b.y + b.height)).toBeLessThan(6);
        // The list of Ongoings and Projects opens over it without moving anything either.
        await page.locator('#filter-parents').click();
        await expect(page.locator('.multi-panel')).toBeVisible();
        expect(await layout(), `${width}px with the parents list open`).toBe(rest);
        await page.keyboard.press('Escape');
      }
      await page.keyboard.press('Escape');
      if (await page.locator(`#${id}`).getAttribute('aria-expanded') === 'true') await page.locator(`#${id}`).click();
      await expect(page.locator(`#${id}`)).toHaveAttribute('aria-expanded', 'false');
    }
  }
});

test('popups are the shared ones: the delete dialog, the colour palette, the toast', async ({ page }) => {
  await page.goto('/#/all');
  const row = page.locator('.row.task', { hasText: 'Clean gutters' });
  await row.locator('button[title=Delete]').click();
  const modal = page.locator('.modal-backdrop .modal');
  await expect(modal).toBeVisible();
  await expect(modal).toContainText('Delete T-1?');
  await expect(modal.locator('.modal-foot button')).toHaveText(['Cancel', 'Delete']);
  await page.keyboard.press('Escape'); // Escape is Cancel
  await expect(modal).toHaveCount(0);
  await expect(row).toHaveCount(1);

  // The colour box of an Ongoing: the shared swatch and its palette popover.
  const maint = page.locator('.row.parent', { hasText: 'Maintenance' });
  await maint.locator('.toggle button').click();
  await page.locator('.row.description .swatch').first().click();
  await expect(page.locator('.popover .swatch-pop .swatch-opt').first()).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('.popover')).toHaveCount(0);

  // Ctrl+Z with nothing to undo: the shared toast, as a note (not an error).
  await page.locator('body').click({ position: { x: 5, y: 400 } });
  await page.keyboard.press('Control+z');
  await expect(page.locator('#toast')).toContainText(/Nothing to undo|Undid/);
});

test('on a phone the bar wraps onto lines of its own and nothing of it spills sideways', async ({ page }) => {
  await page.setViewportSize({ width: 400, height: 800 });
  await page.goto('/#/all');
  await expect(page.locator('.row.task', { hasText: 'Clean gutters' })).toBeVisible();
  const bar = await page.locator('.topbar').boundingBox();
  expect(bar.x).toBe(0);
  expect(bar.width).toBe(400);
  for (const id of ['#btn-burrow', '.brand', '#nav a[href="#/matrix"]', '#btn-settings', '#user-menu', '#btn-new', '#btn-filters', '#btn-view']) {
    const b = await page.locator(`.topbar ${id}`).boundingBox();
    expect(b.x, id).toBeGreaterThanOrEqual(0);
    expect(b.x + b.width, id).toBeLessThanOrEqual(400);
    expect(b.y + b.height, id).toBeLessThanOrEqual(bar.y + bar.height + 1);
  }
  // The content starts under the bar, however many lines it took.
  const head = await page.locator('.table.items .row.header').first().boundingBox();
  expect(head.y).toBeGreaterThanOrEqual(bar.y + bar.height);

  // Settings fits the phone's width outright.
  await page.goto('/#/settings');
  await expect(page.locator('.user-table .user-row').first()).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), 'settings').toBeLessThanOrEqual(0);
  await expect(page.locator('#user-menu')).toBeInViewport();
});
