import { test, expect, openView } from '../fixtures.js';

async function openMatrix(page, path = '/#/all') {
  await page.goto(path);
  await expect(page.locator('.row[data-id].parent').first()).toBeVisible();
  await openView(page, 'matrix');
  await expect(page.locator('.matrix-plot')).toBeVisible();
}

test('matrix view plots one point per visible task and no parents', async ({ page }) => {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await openMatrix(page);

  // Split layout: title-only table on the left, plot on the right.
  await expect(page.locator('.split .table.title-only')).toBeVisible();

  const points = page.locator('.matrix-plot .pt');
  const taskRows = page.locator('.row[data-id].task');
  const taskCount = await taskRows.count();
  expect(taskCount).toBeGreaterThan(5);
  await expect(points).toHaveCount(taskCount);

  // Every point corresponds to a task row, and no parent row is plotted.
  const pointIds = await points.evaluateAll((els) => els.map((e) => e.dataset.id).sort());
  const rowIds = await taskRows.evaluateAll((els) => els.map((e) => e.dataset.id).sort());
  expect(pointIds).toEqual(rowIds);
  const parentIds = await page.locator('.row[data-id].parent').evaluateAll((els) => els.map((e) => e.dataset.id));
  for (const id of parentIds) expect(pointIds).not.toContain(id);

  // Axes and ticks.
  const svgText = await page.locator('.matrix-plot').textContent();
  expect(svgText).toContain('Urgency');
  expect(svgText).toContain('Importance');
  const ticks = await page.locator('.matrix-plot .ticks text').allTextContents();
  for (let v = 0; v <= 10; v++) expect(ticks).toContain(String(v));
  // The importance axis runs down to -1 (urgency stays 0..10): one -1 tick, on the y axis.
  expect(ticks.filter((t) => t === '-1')).toHaveLength(1);
  expect(await page.locator('.matrix-plot .ticks text', { hasText: /^-1$/ }).getAttribute('text-anchor')).toBe('end');

  expect(errors).toEqual([]);
});

// Helpers for reading the plot's pixel geometry.
async function dotsByKey(page) {
  const dots = await page.locator('.matrix-plot .pt').evaluateAll((els) => els.map((g) => {
    const d = g.querySelector('.dot');
    return { key: g.dataset.key, cx: +d.getAttribute('cx'), cy: +d.getAttribute('cy') };
  }));
  return Object.fromEntries(dots.map((d) => [d.key, d]));
}
async function plotGeometry(page) {
  return page.evaluate(() => {
    const svg = document.querySelector('.matrix-plot');
    const panel = document.querySelector('.split .panel');
    const box = svg.getBoundingClientRect();
    const rect = (sel) => {
      const r = svg.querySelector(sel);
      return { x: +r.getAttribute('x'), y: +r.getAttribute('y'), w: +r.getAttribute('width'), h: +r.getAttribute('height') };
    };
    const ticks = [...svg.querySelectorAll('.ticks text')]
      .filter((t) => t.getAttribute('text-anchor') === 'middle') // x-axis ticks
      .map((t) => ({ v: +t.textContent, x: +t.getAttribute('x') }));
    const yTicks = [...svg.querySelectorAll('.ticks text')]
      .filter((t) => t.getAttribute('text-anchor') === 'end') // y-axis ticks
      .map((t) => ({ v: +t.textContent, y: +t.getAttribute('y') }));
    const label = svg.querySelector('.quad-label');
    return {
      svg: { x: box.x, y: box.y, width: box.width, height: box.height, attrW: +svg.getAttribute('width'), attrH: +svg.getAttribute('height') },
      panel: { width: panel.clientWidth, top: panel.getBoundingClientRect().top, controls: document.querySelector('.matrix-controls').offsetHeight },
      viewport: { width: window.innerWidth, height: window.innerHeight },
      bg: rect('.plot-bg'), hot: rect('.quad-hot'), cold: rect('.quad-cold'),
      xTicks: Object.fromEntries(ticks.map((t) => [t.v, t.x])),
      yTicks: Object.fromEntries(yTicks.map((t) => [t.v, t.y])),
      label: { x: +label.getAttribute('x'), y: +label.getAttribute('y'), anchor: label.getAttribute('text-anchor') },
    };
  });
}

test('x axis is reversed: urgency 10 at the left, 0 at the right; hot quadrant top-left', async ({ page }) => {
  // Seed data has no urgency-0 task; add one for this test and remove it after.
  const items = await (await page.request.get('/api/items')).json();
  const parent = items.find((i) => i.title === 'Maintenance');
  const created = await (await page.request.post('/api/items', {
    data: { type: 'task', parent_id: parent.id, title: 'Zero urgency probe', status: 'todo', urgency: 0, importance: 10 },
  })).json();
  try {
    await openMatrix(page);
    const byKey = await dotsByKey(page);
    const u10 = byKey['T-6'], u0 = byKey[created.key];
    expect(u10).toBeTruthy();
    expect(u0).toBeTruthy();
    expect(u10.cx).toBeLessThan(u0.cx);
    // Monotonic: higher urgency is always further left.
    expect(byKey['T-6'].cx).toBeLessThan(byKey['T-2'].cx); // 10 < 9
    expect(byKey['T-2'].cx).toBeLessThan(byKey['T-9'].cx); // 9 < 8
    expect(byKey['T-9'].cx).toBeLessThan(byKey['T-1'].cx); // 8 < 7
    expect(byKey['T-1'].cx).toBeLessThan(byKey['T-7'].cx); // 7 < 4
    // Importance is unchanged: higher importance is higher up (smaller cy).
    expect(u0.cy).toBeLessThan(byKey['T-1'].cy); // importance 10 above 4
    expect(byKey['T-9'].cy).toBeLessThan(byKey['T-1'].cy); // 9 above 4

    const g = await plotGeometry(page);
    // Tick labels run 10..0 left to right.
    for (let v = 1; v <= 10; v++) expect(g.xTicks[v]).toBeLessThan(g.xTicks[v - 1]);
    // Hot wash occupies the top-left of the frame down to the importance-5
    // midline, cold the bottom-right from it. The y axis runs -1..10, so the
    // midline sits below the frame's centre and the hot wash is the smaller.
    const midY = g.yTicks[5];
    expect(g.hot.x).toBeCloseTo(g.bg.x, 3);
    expect(g.hot.y).toBeCloseTo(g.bg.y, 3);
    expect(g.hot.w).toBeCloseTo(g.bg.w / 2, 3);
    expect(g.hot.h).toBeCloseTo(midY - g.bg.y, 3);
    expect(g.hot.h).toBeLessThan(g.bg.h / 2);
    expect(g.cold.x).toBeCloseTo(g.bg.x + g.bg.w / 2, 3);
    expect(g.cold.y).toBeCloseTo(midY, 3);
    expect(g.cold.w).toBeCloseTo(g.bg.w / 2, 3);
    expect(g.cold.h).toBeCloseTo(g.bg.y + g.bg.h - midY, 3);
    // Ticks run -1 (bottom) to 10 (top), evenly spaced.
    for (let v = 0; v <= 10; v++) expect(g.yTicks[v]).toBeLessThan(g.yTicks[v - 1]);
    expect(g.yTicks[-1] - g.yTicks[0]).toBeCloseTo(g.yTicks[4] - g.yTicks[5], 3);
    // The urgency-10/importance-10 point sits inside the hot wash.
    expect(u10.cx).toBeGreaterThan(g.hot.x);
    expect(u10.cx).toBeLessThan(g.hot.x + g.hot.w);
    expect(u10.cy).toBeGreaterThan(g.hot.y);
    expect(u10.cy).toBeLessThan(g.hot.y + g.hot.h);
    // Quadrant label is anchored at the top-left; there is no diagonal line.
    expect(g.label.anchor).toBe('start');
    expect(g.label.x).toBeLessThan(g.bg.x + g.bg.w / 4);
    expect(g.label.y).toBeLessThan(g.bg.y + g.bg.h / 4);
    expect(await page.locator('.matrix-plot .diagonal').count()).toBe(0);
    // The label of the leftmost point is drawn to its right, so it stays inside the frame.
    const lblX = await page.locator('.matrix-plot .pt[data-key="T-6"] .label').evaluate((t) => +t.getAttribute('x'));
    expect(lblX).toBeGreaterThan(u10.cx);
  } finally {
    await page.request.delete(`/api/items/${created.id}`);
  }
});

test('plot fills the panel width and the remaining viewport height, and follows resizes', async ({ page }) => {
  await openMatrix(page);
  const check = async () => {
    const g = await plotGeometry(page);
    // Width: the SVG spans the panel. Height: below the colour picker strip,
    // its bottom edge sits ~16px above the viewport bottom.
    expect(g.svg.attrW).toBe(g.panel.width);
    expect(Math.abs(g.svg.width - g.panel.width)).toBeLessThanOrEqual(1);
    expect(g.panel.controls).toBeGreaterThan(15);
    expect(g.svg.attrH).toBe(Math.round(g.viewport.height - g.panel.top - 16 - g.panel.controls));
    expect(Math.abs(g.svg.y + g.svg.height - (g.viewport.height - 16))).toBeLessThanOrEqual(1);
    // Non-square plot area: each axis uses its own extent, with margins for the labels.
    expect(g.bg.w).toBeGreaterThan(g.bg.h);
    expect(g.bg.w).toBeGreaterThan(g.svg.attrW - 80);
    expect(g.bg.h).toBeGreaterThan(g.svg.attrH - 70);
    return g;
  };
  const small = await check(); // 1500x900 (playwright default for this suite)

  // Larger viewport: both width and height follow.
  await page.setViewportSize({ width: 2200, height: 1300 });
  await expect.poll(async () => (await plotGeometry(page)).svg.attrH).toBeGreaterThan(small.svg.attrH + 300);
  const large = await check();
  expect(large.svg.attrW).toBeGreaterThan(small.svg.attrW + 300);

  // Height-only change: the panel's width is unchanged, so only the window
  // resize listener can trigger this redraw.
  await page.setViewportSize({ width: 2200, height: 1000 });
  await expect.poll(async () => (await plotGeometry(page)).svg.attrH).toBeLessThan(large.svg.attrH - 200);
  const shorter = await check();
  expect(shorter.svg.attrW).toBe(large.svg.attrW);

  // Points move with the plot but stay ordered.
  const byKey = await dotsByKey(page);
  expect(byKey['T-6'].cx).toBeLessThan(byKey['T-7'].cx);
  expect(byKey['T-9'].cy).toBeLessThan(byKey['T-1'].cy);
});

test('points with identical values are jittered apart', async ({ page }) => {
  await openMatrix(page);
  // Seed data has three visible tasks at urgency 5 / importance 5
  // (Fix fence post, Buy seeds, Buy paint).
  const dots = await page.locator('.matrix-plot .pt').evaluateAll((els) => els.map((g) => {
    const d = g.querySelector('.dot');
    return { key: g.dataset.key, cx: +d.getAttribute('cx'), cy: +d.getAttribute('cy') };
  }));
  const byKey = Object.fromEntries(dots.map((d) => [d.key, d]));
  const cluster = [byKey['T-4'], byKey['T-13'], byKey['T-17']];
  for (const d of cluster) expect(d).toBeTruthy();
  const seen = new Set();
  for (const d of cluster) {
    const k = `${d.cx.toFixed(2)},${d.cy.toFixed(2)}`;
    expect(seen.has(k)).toBe(false);
    seen.add(k);
  }
  // Each pair is separated by at least a point diameter (10px).
  for (let i = 0; i < cluster.length; i++) {
    for (let j = i + 1; j < cluster.length; j++) {
      const dx = cluster[i].cx - cluster[j].cx, dy = cluster[i].cy - cluster[j].cy;
      expect(Math.hypot(dx, dy)).toBeGreaterThanOrEqual(10);
    }
  }
  // ...but all stay close to the shared grid point: no further than half a cell.
  const cell = Math.abs(byKey['T-1'].cx - byKey['T-2'].cx) / 2; // urgency 7 vs 9
  const mx = cluster.reduce((s, d) => s + d.cx, 0) / cluster.length;
  const my = cluster.reduce((s, d) => s + d.cy, 0) / cluster.length;
  for (const d of cluster) expect(Math.hypot(d.cx - mx, d.cy - my)).toBeLessThan(cell / 2);

  // Points with distinct values are not jittered: same importance -> same cy.
  expect(byKey['T-7'].cy).toBeCloseTo(byKey['T-8'].cy, 5); // importance 8 and 8
  expect(byKey['T-1'].cx).not.toBeCloseTo(byKey['T-2'].cx, 5);

  // Jitter is deterministic across re-renders.
  await openView(page, 'table');
  await openView(page, 'matrix');
  const again = await page.locator('.matrix-plot .pt').evaluateAll((els) => els.map((g) => {
    const d = g.querySelector('.dot');
    return { key: g.dataset.key, cx: +d.getAttribute('cx'), cy: +d.getAttribute('cy') };
  }));
  expect(again).toEqual(dots);
});

test('hovering a point shows a tooltip and highlights the table row', async ({ page }) => {
  await openMatrix(page);
  const tip = page.locator('.item-tip');
  await expect(tip).toBeHidden();

  const pt = page.locator('.matrix-plot .pt[data-key="T-9"]');
  await pt.hover();
  await expect(tip).toBeVisible();
  await expect(tip).toContainText('Order countertops');
  // Description is rendered markdown, not raw text.
  await expect(tip.locator('.tip-desc em')).toHaveText('white with grey veining');
  await expect(tip).toContainText('8');
  await expect(tip).toContainText('9');

  // Tooltip is inside the viewport.
  const box = await tip.boundingBox();
  const vp = page.viewportSize();
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(vp.width);
  expect(box.y + box.height).toBeLessThanOrEqual(vp.height);

  // The matching table row is highlighted while hovering.
  const row = page.locator('.row.task[data-id]', { hasText: 'Order countertops' });
  await expect(row).toHaveClass(/matrix-hover/);

  // Move onto the point in the top-left corner (urgency 10): tooltip stays in view.
  await page.locator('.matrix-plot .pt[data-key="T-6"]').hover();
  await expect(tip).toContainText('Pay insurance');
  await expect(tip).toContainText('Blocked');
  const box2 = await tip.boundingBox();
  expect(box2.x + box2.width).toBeLessThanOrEqual(vp.width);
  await expect(row).not.toHaveClass(/matrix-hover/);

  // Leaving the plot hides the tooltip (after its short grace period).
  await page.mouse.move(5, 500);
  await expect(tip).toBeHidden();

  // Hovering a table row highlights its point in return.
  await row.hover();
  await expect(pt).toHaveClass(/hover/);
});

test('closed and blocked tasks are visually distinguished; assignee colour applied', async ({ page }) => {
  await openMatrix(page);
  await expect(page.locator('.matrix-plot .pt[data-key="T-8"]')).toHaveClass(/closed/); // done
  await expect(page.locator('.matrix-plot .pt[data-key="T-12"]')).toHaveClass(/closed/); // cancelled
  const blocked = page.locator('.matrix-plot .pt[data-key="T-6"]');
  await expect(blocked).toHaveClass(/blocked/);
  await expect(blocked.locator('.ring')).toHaveCount(1);
  // T-9 is assigned to Sam: its colour comes from the user, not the neutral default.
  const sam = await page.evaluate(async () => (await (await fetch('/api/users')).json()).find((u) => u.name === 'Sam').color);
  const fill = await page.locator('.matrix-plot .pt[data-key="T-9"] .dot').evaluate((e) => getComputedStyle(e).fill);
  const n = parseInt(sam.slice(1), 16);
  expect(fill).toBe(`rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`);
  // Each point carries its key label.
  await expect(page.locator('.matrix-plot .pt[data-key="T-9"] .label')).toHaveText('T-9');
});

test('done and cancelled tasks are very faint, come back under the pointer, and can be left out of the plot', async ({ page }) => {
  await openMatrix(page);
  const closed = page.locator('.matrix-plot .pt.closed');
  const nAll = await page.locator('.matrix-plot .pt').count();
  const nClosed = await closed.count();
  expect(nClosed).toBeGreaterThanOrEqual(2);
  const opacity = (loc) => loc.evaluate((e) => parseFloat(getComputedStyle(e).opacity));
  // Much fainter than a blocked point (0.55), label included; open points are untouched.
  const done = page.locator('.matrix-plot .pt[data-key="T-8"]');
  expect(await opacity(done.locator('.dot'))).toBeLessThan(0.25);
  expect(await opacity(done.locator('.label'))).toBeLessThan(0.4);
  expect(await opacity(page.locator('.matrix-plot .pt[data-key="T-6"] .dot'))).toBeGreaterThan(0.5); // blocked
  expect(await opacity(page.locator('.matrix-plot .pt[data-key="T-9"] .dot'))).toBe(1);
  // Under the pointer it is as strong as any other, and its tooltip shows.
  await done.locator('.dot').hover();
  await expect(page.locator('.item-tip')).toBeVisible();
  await expect.poll(() => opacity(done.locator('.dot'))).toBe(1);
  await page.mouse.move(5, 5);

  // "Closed" is ticked by default; unticking leaves them out of the plot only.
  const box = page.locator('#matrix-closed');
  await expect(box).toBeChecked();
  await expect(page.locator('.matrix-closed')).toHaveAttribute('title', /plotted faintly/);
  const rows = await page.locator('.row[data-id].task').count();
  await box.uncheck();
  await expect(page.locator('.matrix-plot .pt.closed')).toHaveCount(0);
  await expect(page.locator('.matrix-plot .pt')).toHaveCount(nAll - nClosed);
  await expect(page.locator('.row[data-id].task')).toHaveCount(rows); // the list still has them
  await expect(page.locator('.row.task.closed').first()).toBeVisible();
  await expect(page.locator('#matrix-closed')).not.toBeChecked();
  await expect(page.locator('.matrix-closed')).toHaveAttribute('title', new RegExp(`hidden \\(${nClosed} in view\\)`));
  // Hovering a closed task's row is harmless when it has no point.
  await page.locator('.row.task.closed').first().hover();
  // A preference: it survives a reload.
  await page.reload();
  await expect(page.locator('.matrix-plot')).toBeVisible();
  await expect(page.locator('#matrix-closed')).not.toBeChecked();
  await expect(page.locator('.matrix-plot .pt.closed')).toHaveCount(0);
  await page.locator('#matrix-closed').check();
  await expect(page.locator('.matrix-plot .pt')).toHaveCount(nAll);
  await expect(page.locator('.matrix-plot .pt.closed')).toHaveCount(nClosed);
});

test('matrix view on backlog and ideas pages shows only those tasks', async ({ page }) => {
  await openMatrix(page, '/#/backlog');
  const n = await page.locator('.row[data-id].task').count();
  await expect(page.locator('.matrix-plot .pt')).toHaveCount(n);
  await expect(page.locator('.matrix-plot .pt[data-key="T-3"]')).toHaveCount(1); // Service lawnmower (backlog)
  await expect(page.locator('.matrix-plot .pt[data-key="T-9"]')).toHaveCount(0);
});

// ---- dependency lines ----

const POINT_R = 5; // radius of a dot with no effort

/** Dependency lines keyed "blocker->blocked", each with its endpoints, the
 *  two dot centres (with their radii) and styling. */
async function depLines(page) {
  const raw = await page.locator('.matrix-plot .deps .dep').evaluateAll((els) => els.map((l) => {
    const svg = l.ownerSVGElement;
    const centre = (id) => {
      const d = svg.querySelector(`.pt[data-id="${id}"] .dot`);
      return { x: +d.getAttribute('cx'), y: +d.getAttribute('cy'), r: +d.getAttribute('r') };
    };
    const key = (id) => svg.querySelector(`.pt[data-id="${id}"]`).dataset.key;
    return {
      edge: `${key(l.dataset.blocker)}->${key(l.dataset.blocked)}`,
      x1: +l.getAttribute('x1'), y1: +l.getAttribute('y1'), x2: +l.getAttribute('x2'), y2: +l.getAttribute('y2'),
      a: centre(l.dataset.blocker), b: centre(l.dataset.blocked),
      open: l.classList.contains('open'), lit: l.classList.contains('lit'),
      stroke: getComputedStyle(l).stroke, opacity: +getComputedStyle(l).opacity,
      marker: l.getAttribute('marker-end'),
    };
  }));
  return Object.fromEntries(raw.map((l) => [l.edge, l]));
}

/** The line runs along the centre-to-centre direction, starting at the edge
 *  of the blocker's dot and ending at the edge of the blocked dot. */
function expectOnDotEdges(l) {
  expect(Math.hypot(l.x1 - l.a.x, l.y1 - l.a.y)).toBeCloseTo(l.a.r, 3);
  expect(Math.hypot(l.x2 - l.b.x, l.y2 - l.b.y)).toBeCloseTo(l.b.r, 3);
  const dx = l.b.x - l.a.x, dy = l.b.y - l.a.y, len = Math.hypot(dx, dy);
  // Start point lies on the segment a->b (cross product ~0, positive projection).
  expect(Math.abs((l.x1 - l.a.x) * dy - (l.y1 - l.a.y) * dx) / len).toBeLessThan(0.01);
  expect((l.x1 - l.a.x) * dx + (l.y1 - l.a.y) * dy).toBeGreaterThan(0);
  expect(Math.abs((l.x2 - l.a.x) * dy - (l.y2 - l.a.y) * dx) / len).toBeLessThan(0.01);
  expect(Math.hypot(l.x2 - l.x1, l.y2 - l.y1)).toBeCloseTo(len - l.a.r - l.b.r, 3);
}

const rgb = (hex) => { const n = parseInt(hex.slice(1), 16); return `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`; };

test('dependency lines run between the dots of blocking tasks, beneath the points', async ({ page }) => {
  // The seed has no edge from a closed task: add one (done Demo old cabinets
  // -> Buy seeds) for the muted styling and remove it afterwards.
  const items = await (await page.request.get('/api/items')).json();
  const byKey = Object.fromEntries(items.map((i) => [i.key, i]));
  const extra = { blocker_id: byKey['T-8'].id, blocked_id: byKey['T-13'].id };
  expect((await page.request.post('/api/dependencies', { data: extra })).ok()).toBe(true);
  try {
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await openMatrix(page);

    // Task-task edges among the plotted points; project edges are not drawn.
    const lines = await depLines(page);
    expect(Object.keys(lines).sort()).toEqual(['T-10->T-11', 'T-7->T-6', 'T-8->T-13', 'T-9->T-10']);
    for (const l of Object.values(lines)) {
      expect(l.a.r).toBe(POINT_R); // no seeded task has an effort
      expectOnDotEdges(l);
      expect(l.marker).toMatch(/^url\(["']?#mx-dep-arrow(-open)?["']?\)$/);
      expect(l.lit).toBe(false);
    }
    // The lines group sits before the points group so the dots paint on top.
    expect(await page.evaluate(() => {
      const deps = document.querySelector('.matrix-plot .deps'), pts = document.querySelector('.matrix-plot .points');
      return Boolean(deps.compareDocumentPosition(pts) & Node.DOCUMENT_POSITION_FOLLOWING);
    })).toBe(true);

    // Open blocker: alert colour; done blocker: muted and fainter.
    const alert = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--hl-alert').trim());
    const muted = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--fg-muted').trim());
    expect(lines['T-7->T-6'].open).toBe(true); // Review budget is in progress
    expect(lines['T-7->T-6'].stroke).toBe(rgb(alert));
    expect(lines['T-7->T-6'].marker).toContain('mx-dep-arrow-open');
    expect(lines['T-8->T-13'].open).toBe(false);
    expect(lines['T-8->T-13'].stroke).toBe(rgb(muted));
    expect(lines['T-8->T-13'].marker).not.toContain('open');
    expect(lines['T-8->T-13'].opacity).toBeLessThan(lines['T-7->T-6'].opacity);
    expect(lines['T-7->T-6'].opacity).toBeLessThan(0.7);

    // A task blocked only through an open dependency gets the blocked ring.
    const paint = page.locator('.matrix-plot .pt[data-key="T-11"]');
    await expect(paint).toHaveClass(/blocked/);
    await expect(paint.locator('.ring')).toHaveCount(1);
    // ...but not one whose only blocker is done.
    const seeds = page.locator('.matrix-plot .pt[data-key="T-13"]');
    await expect(seeds).not.toHaveClass(/blocked/);
    await expect(seeds.locator('.ring')).toHaveCount(0);

    // Hovering a point lights the lines attached to it and names its blockers.
    await page.locator('.matrix-plot .pt[data-key="T-10"]').hover();
    await expect(page.locator('.item-tip')).toContainText('Blocked by T-9');
    await expect.poll(async () => {
      const l = await depLines(page);
      return [l['T-9->T-10'].lit, l['T-10->T-11'].lit, l['T-7->T-6'].lit];
    }).toEqual([true, true, false]);
    await expect.poll(async () => (await depLines(page))['T-9->T-10'].opacity).toBeGreaterThan(lines['T-9->T-10'].opacity + 0.3);
    await page.mouse.move(5, 500);
    await expect.poll(async () => (await depLines(page))['T-9->T-10'].lit).toBe(false);

    // Lines follow the points across a resize.
    await page.setViewportSize({ width: 2000, height: 1100 });
    await expect.poll(async () => (await depLines(page))['T-10->T-11'].x1).not.toBeCloseTo(lines['T-10->T-11'].x1, 0);
    for (const l of Object.values(await depLines(page))) expectOnDotEdges(l);
    expect(errors).toEqual([]);
  } finally {
    await page.request.delete(`/api/dependencies/${extra.blocker_id}/${extra.blocked_id}`);
  }
});

// ---- labels ----

test('points can be labelled with task titles instead of keys; long titles are cut and flip sides at the frame edge', async ({ page, request }) => {
  const items = await (await request.get('/api/items')).json();
  const parent = items.find((i) => i.title === 'Maintenance');
  const longTitle = 'A deliberately long task title that will not fit beside its point';
  // One long-titled task at the far right (urgency 0) and one at the far left (urgency 10).
  const right = await (await request.post('/api/items', { data: { type: 'task', parent_id: parent.id, title: longTitle, status: 'todo', urgency: 0, importance: 2 } })).json();
  const left = await (await request.post('/api/items', { data: { type: 'task', parent_id: parent.id, title: `${longTitle} (left)`, status: 'todo', urgency: 10, importance: 2 } })).json();
  try {
    await openMatrix(page);
    const keys = page.locator('.matrix-labels button[data-labels="key"]');
    const titles = page.locator('.matrix-labels button[data-labels="title"]');
    await expect(keys).toHaveAttribute('aria-pressed', 'true');
    await expect(titles).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('.matrix-plot .pt[data-key="T-9"] .label')).toHaveText('T-9');

    await titles.click();
    await expect(titles).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.matrix-plot .pt[data-key="T-9"] .label')).toHaveText('Order countertops');
    // Cut at about 28 characters with an ellipsis; the tooltip has the full title.
    const lbl = page.locator(`.matrix-plot .pt[data-id="${right.id}"] .label`);
    const text = await lbl.textContent();
    expect(text.endsWith('…')).toBe(true);
    expect(text.length).toBeLessThanOrEqual(28);
    expect(longTitle.startsWith(text.slice(0, -1).trimEnd())).toBe(true);
    // (Hover the dot: the group's box is mostly the label now.)
    await page.locator(`.matrix-plot .pt[data-id="${right.id}"] .dot`).hover();
    await expect(page.locator('.item-tip')).toContainText(longTitle);
    // Edge flipping follows the label's length: the long label at the right
    // edge is drawn to the left of its point, the one at the left edge to the right.
    const geom = async (id) => page.locator(`.matrix-plot .pt[data-id="${id}"]`).evaluate((g) => {
      const d = g.querySelector('.dot'), t = g.querySelector('.label');
      const svg = g.ownerSVGElement, frame = svg.querySelector('.plot-bg').getBBox(), box = t.getBBox();
      return { cx: +d.getAttribute('cx'), lx: +t.getAttribute('x'), anchor: t.getAttribute('text-anchor'), left: box.x, right: box.x + box.width, frameL: frame.x, frameR: frame.x + frame.width };
    });
    const r = await geom(right.id);
    expect(r.anchor).toBe('end');
    expect(r.lx).toBeLessThan(r.cx);
    expect(r.right).toBeLessThanOrEqual(r.frameR + 1);
    const l = await geom(left.id);
    expect(l.anchor).toBe('start');
    expect(l.lx).toBeGreaterThan(l.cx);
    expect(l.left).toBeGreaterThanOrEqual(l.frameL - 1);

    // The choice is a preference: it survives a reload, and Keys restores it.
    await page.reload();
    await expect(page.locator('.matrix-plot')).toBeVisible();
    await expect(page.locator('.matrix-plot .pt[data-key="T-9"] .label')).toHaveText('Order countertops');
    await page.locator('.matrix-labels button[data-labels="key"]').click();
    await expect(page.locator('.matrix-plot .pt[data-key="T-9"] .label')).toHaveText('T-9');
  } finally {
    await page.locator('.matrix-labels button[data-labels="key"]').click().catch(() => {});
    await request.delete(`/api/items/${right.id}`);
    await request.delete(`/api/items/${left.id}`);
  }
});

test('the point tooltip names the task\'s Ongoing/Project above its title', async ({ page }) => {
  await openMatrix(page);
  await page.locator('.matrix-plot .pt[data-key="T-9"]').hover();
  const tip = page.locator('.item-tip');
  await expect(tip).toBeVisible();
  const parent = tip.locator('.tip-parent');
  await expect(parent).toHaveText(/P-1\s+Kitchen remodel/);
  expect(await tip.evaluate((t) => t.firstElementChild.className)).toBe('tip-parent');
  await expect(tip.locator('.tip-head')).toContainText('Order countertops');
});

// ---- sticky panel ----

test('the plot stays in view while the list scrolls and fits the viewport below the sticky top', async ({ page }) => {
  await page.setViewportSize({ width: 1500, height: 600 }); // shorter than the list: the page scrolls
  await openMatrix(page);
  const panel = page.locator('.split .panel');
  await expect(panel).toHaveClass(/sticky/);
  const measure = () => page.evaluate(() => {
    const p = document.querySelector('.split .panel').getBoundingClientRect();
    const s = document.querySelector('.matrix-plot').getBoundingClientRect();
    return { panelTop: p.top, svgTop: s.top, svgBottom: s.bottom, scrollY: document.querySelector('main').scrollTop, vh: window.innerHeight, attrH: +document.querySelector('.matrix-plot').getAttribute('height') };
  });
  const before = await measure();
  expect(before.scrollY).toBe(0);
  expect(before.svgTop).toBeGreaterThanOrEqual(0);
  expect(before.svgBottom).toBeLessThanOrEqual(before.vh);
  expect(Math.abs(before.svgBottom - (before.vh - 16))).toBeLessThanOrEqual(1);

  await page.evaluate(() => document.querySelector('main').scrollTo(0, 250));
  await expect.poll(() => page.evaluate(() => document.querySelector('main').scrollTop)).toBeGreaterThan(200);
  const after = await measure();
  expect(Math.abs(after.panelTop - before.panelTop)).toBeLessThanOrEqual(1);
  expect(after.attrH).toBe(before.attrH);
  expect(after.svgTop).toBeGreaterThanOrEqual(0);
  expect(after.svgBottom).toBeLessThanOrEqual(after.vh);
  // A shorter window redraws the plot (a window resize alone) and it still
  // fits. (Not so short that the plot is at its least height.)
  await page.setViewportSize({ width: 1500, height: 540 });
  await expect.poll(async () => (await measure()).attrH).toBeLessThan(before.attrH - 50);
  const shorter = await measure();
  expect(shorter.svgBottom).toBeLessThanOrEqual(shorter.vh);
});

// ---- effort (dot size) and the importance axis ----

/** Radius, hit radius, classes and ring/halo presence of each dot, by key. */
async function dotSizes(page) {
  const list = await page.locator('.matrix-plot .pt').evaluateAll((els) => els.map((g) => ({
    key: g.dataset.key,
    r: +g.querySelector('.dot').getAttribute('r'),
    hit: +g.querySelector('.hit').getAttribute('r'),
    ring: g.querySelector('.ring') ? +g.querySelector('.ring').getAttribute('r') : null,
    halo: g.querySelector('.halo') ? +g.querySelector('.halo').getAttribute('r') : null,
    noEffort: g.classList.contains('no-effort'),
    varR: g.style.getPropertyValue('--r').trim(),
    labelX: +g.querySelector('.label').getAttribute('x'),
    cx: +g.querySelector('.dot').getAttribute('cx'),
  })));
  return Object.fromEntries(list.map((d) => [d.key, d]));
}

const R_MIN = 3, R_MAX = 15; // radii at the smallest and largest effort options
const R_SAME = 6;            // every dot's radius in the Same size mode

test('dot size grows with effort on a log scale; a task without effort keeps the default size and is marked', async ({ page, request }) => {
  const items = await (await request.get('/api/items')).json();
  const byKey = Object.fromEntries(items.map((i) => [i.key, i]));
  // Default options 15m..64h: 15m is the smallest dot, 64h the largest, 1h a
  // quarter of the way up (log2(4)/log2(256) = 2/8).
  const efforts = { 'T-9': 15, 'T-7': 60, 'T-1': 3840, 'T-13': 3840 };
  for (const [k, e] of Object.entries(efforts)) expect((await request.patch(`/api/items/${byKey[k].id}`, { data: { effort: e } })).ok()).toBe(true);
  try {
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await openMatrix(page);
    const d = await dotSizes(page);
    expect(d['T-9'].r).toBeCloseTo(R_MIN, 3);
    expect(d['T-7'].r).toBeCloseTo(R_MIN + (R_MAX - R_MIN) * (2 / 8), 3);
    expect(d['T-1'].r).toBeCloseTo(R_MAX, 3);
    expect(R_MAX / R_MIN).toBeGreaterThanOrEqual(5); // a clearly visible range
    expect(d['T-9'].r).toBeLessThan(d['T-7'].r);
    expect(d['T-7'].r).toBeLessThan(d['T-1'].r);
    for (const k of Object.keys(efforts)) {
      expect(d[k].noEffort).toBe(false);
      expect(d[k].halo).toBeNull();
      expect(d[k].varR).toBe(`${d[k].r}px`);
      // Hit area and label offset follow the dot's radius.
      expect(d[k].hit).toBeCloseTo(d[k].r + 8, 3);
    }
    expect(d['T-1'].labelX - d['T-1'].cx).toBeCloseTo(R_MAX + 4, 3);
    expect(d['T-9'].labelX - d['T-9'].cx).toBeCloseTo(R_MIN + 4, 3);
    // No effort: the default radius, the marker class and the halo under the dashed dot.
    expect(d['T-6'].r).toBe(POINT_R);
    expect(d['T-6'].noEffort).toBe(true);
    expect(d['T-6'].halo).toBeCloseTo(POINT_R + 1.75, 3);
    expect(d['T-6'].hit).toBe(POINT_R + 8);
    expect(d['T-6'].ring).toBeCloseTo(POINT_R + 3.5, 3); // blocked ring follows the radius too
    const dash = await page.locator('.matrix-plot .pt[data-key="T-6"] .dot').evaluate((e) => getComputedStyle(e).strokeDasharray);
    expect(dash).not.toBe('none');
    expect(await page.locator('.matrix-plot .pt[data-key="T-9"] .dot').evaluate((e) => getComputedStyle(e).strokeDasharray)).toBe('none');

    // Dependency lines stop at the actual dot edges (T-9 r=3 -> T-10 r=5; T-7 r=6 -> T-6 r=5).
    const lines = await depLines(page);
    expect(lines['T-9->T-10'].a.r).toBeCloseTo(R_MIN, 3);
    expect(lines['T-7->T-6'].a.r).toBeCloseTo(6, 3);
    for (const l of Object.values(lines)) expectOnDotEdges(l);

    // A cluster with a large dot is jittered by the largest radius: the
    // three urgency-5/importance-5 points (T-13 is now 11px) stay apart.
    const cluster = ['T-4', 'T-13', 'T-17'].map((k) => d[k]);
    const dots = await dotsByKey(page);
    for (let i = 0; i < cluster.length; i++) {
      for (let j = i + 1; j < cluster.length; j++) {
        const a = dots[cluster[i].key], b = dots[cluster[j].key];
        expect(Math.hypot(a.cx - b.cx, a.cy - b.cy)).toBeGreaterThanOrEqual(cluster[i].r + cluster[j].r);
      }
    }

    // The controls strip explains the encoding (the legend's dots are the
    // smallest and largest sizes); the tooltip shows the effort.
    const legend = page.locator('.matrix-controls .matrix-size-legend');
    await expect(legend).toContainText('15m to 64h');
    await expect(legend).toContainText('none');
    await expect(legend).toHaveAttribute('title', /15m smallest, 64h largest/);
    expect(await legend.locator('.legend-dot .dot').evaluateAll((els) => els.map((c) => +c.getAttribute('r')))).toEqual([R_MIN, R_MAX, POINT_R]);
    await page.locator('.matrix-plot .pt[data-key="T-7"]').hover();
    const tip = page.locator('.item-tip');
    await expect(tip).toBeVisible();
    await expect(tip.locator('.tip-effort')).toHaveText('1h effort');
    await page.locator('.matrix-plot .pt[data-key="T-1"]').hover();
    await expect(tip.locator('.tip-effort')).toHaveText('64h effort');
    await page.locator('.matrix-plot .pt[data-key="T-6"] .dot').hover();
    await expect(tip).toContainText('Pay insurance');
    await expect(tip.locator('.tip-effort')).toHaveCount(0);
    // Hover grows the dot relative to its own size.
    await page.locator('.matrix-plot .pt[data-key="T-1"] .dot').hover();
    await expect.poll(() => page.locator('.matrix-plot .pt[data-key="T-1"] .dot').evaluate((e) => parseFloat(getComputedStyle(e).r))).toBeCloseTo(R_MAX + 2, 1);
    expect(errors).toEqual([]);
  } finally {
    for (const k of Object.keys(efforts)) await request.patch(`/api/items/${byKey[k].id}`, { data: { effort: null } });
  }
});

test('the Dot size switch makes every dot the same size, and the choice is a preference', async ({ page, request }) => {
  const items = await (await request.get('/api/items')).json();
  const byKey = Object.fromEntries(items.map((i) => [i.key, i]));
  const efforts = { 'T-9': 15, 'T-1': 3840 };
  for (const [k, e] of Object.entries(efforts)) expect((await request.patch(`/api/items/${byKey[k].id}`, { data: { effort: e } })).ok()).toBe(true);
  try {
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await openMatrix(page);
    const effort = page.locator('.matrix-sizes button[data-size="effort"]');
    const same = page.locator('.matrix-sizes button[data-size="same"]');
    await expect(page.locator('.matrix-controls .matrix-size-label')).toHaveText('Dot size');
    await expect(effort).toHaveAttribute('aria-pressed', 'true');
    await expect(same).toHaveAttribute('aria-pressed', 'false');
    const before = await dotSizes(page);
    expect(before['T-9'].r).toBeCloseTo(R_MIN, 3);
    expect(before['T-1'].r).toBeCloseTo(R_MAX, 3);
    expect(before['T-6'].noEffort).toBe(true);
    const stripH = await page.locator('.matrix-controls').evaluate((e) => e.offsetHeight);
    const plotH = await page.locator('.matrix-plot').evaluate((e) => +e.getAttribute('height'));

    await same.click();
    await expect(same).toHaveAttribute('aria-pressed', 'true');
    await expect(effort).toHaveAttribute('aria-pressed', 'false');
    const d = await dotSizes(page);
    for (const p of Object.values(d)) {
      expect(p.r).toBe(R_SAME);
      expect(p.hit).toBe(R_SAME + 8);
      expect(p.varR).toBe(`${R_SAME}px`);
      // Nothing marks a missing effort when size does not show it.
      expect(p.noEffort).toBe(false);
      expect(p.halo).toBeNull();
    }
    expect(d['T-6'].ring).toBeCloseTo(R_SAME + 3.5, 3); // the blocked ring still follows the radius
    expect(await page.locator('.matrix-plot .pt[data-key="T-6"] .dot').evaluate((e) => getComputedStyle(e).strokeDasharray)).toBe('none');
    // The legend goes with the encoding; the strip and the plot keep their height.
    await expect(page.locator('.matrix-size-legend')).toHaveCount(0);
    expect(await page.locator('.matrix-controls').evaluate((e) => e.offsetHeight)).toBe(stripH);
    expect(await page.locator('.matrix-plot').evaluate((e) => +e.getAttribute('height'))).toBe(plotH);
    // Dependency lines still end on the dots' edges.
    for (const l of Object.values(await depLines(page))) expectOnDotEdges(l);

    // The choice is a preference: it survives a reload, and Effort restores the sizes.
    await page.reload();
    await expect(page.locator('.matrix-plot')).toBeVisible();
    await expect(page.locator('.matrix-sizes button[data-size="same"]')).toHaveAttribute('aria-pressed', 'true');
    expect((await dotSizes(page))['T-1'].r).toBe(R_SAME);
    await page.locator('.matrix-sizes button[data-size="effort"]').click();
    await expect(page.locator('.matrix-size-legend')).toBeVisible();
    const again = await dotSizes(page);
    expect(again['T-1'].r).toBeCloseTo(R_MAX, 3);
    expect(again['T-6'].noEffort).toBe(true);
    expect(errors).toEqual([]);

    // The server keeps it with the user's other preferences and checks the value.
    const me = (await (await request.get('/api/me')).json()).user;
    const prefs = `/api/users/${me.id}/prefs`;
    expect((await request.patch(prefs, { data: { matrix_size: 'same' } })).ok()).toBe(true);
    expect((await (await request.get(prefs)).json()).matrix_size).toBe('same');
    expect((await request.patch(prefs, { data: { matrix_size: 'big' } })).status()).toBe(400);
    await request.patch(prefs, { data: { matrix_size: 'effort' } });
  } finally {
    await page.locator('.matrix-sizes button[data-size="effort"]').click().catch(() => {});
    for (const k of Object.keys(efforts)) await request.patch(`/api/items/${byKey[k].id}`, { data: { effort: null } });
  }
});

test('the importance axis reaches -1: a point dragged to the bottom gets importance -1 and the tooltip shows it', async ({ page, request }) => {
  const items = await (await request.get('/api/items')).json();
  const gutters = items.find((i) => i.title === 'Clean gutters'); // urgency 7, importance 4
  try {
    await openMatrix(page);
    const bg = await page.locator('.matrix-plot .plot-bg').boundingBox();
    const dot = page.locator(`.matrix-plot .pt[data-id="${gutters.id}"] .dot`);
    const d = await dot.boundingBox();
    const cx = d.x + d.width / 2, cy = d.y + d.height / 2;
    // Straight down to just inside the frame's bottom edge: the -1 row.
    await page.mouse.move(cx, cy);
    await page.mouse.down();
    await page.mouse.move(cx, bg.y + bg.height - 3, { steps: 8 });
    await page.mouse.up();
    await expect.poll(async () => {
      const it = (await (await request.get('/api/items')).json()).find((i) => i.id === gutters.id);
      return [it.urgency, it.importance];
    }).toEqual([7, -1]);
    // Redrawn at the -1 tick, below every 0 point would be, and the tooltip says -1.
    const after = page.locator(`.matrix-plot .pt[data-id="${gutters.id}"] .dot`);
    await expect.poll(async () => Math.abs(+(await after.getAttribute('cy')) - (await plotGeometry(page)).yTicks[-1])).toBeLessThan(0.01);
    await after.hover();
    const tip = page.locator('.item-tip');
    await expect(tip).toContainText('Clean gutters');
    await expect(tip.locator('.tip-meta span').nth(0)).toHaveText('-1 importance'); // importance comes first, as in the table
    await expect(tip.locator('.tip-meta span').nth(1)).toHaveText('7 urgency');
    // And back up: dragging above the frame's top clamps to 10.
    const d2 = await after.boundingBox();
    await page.mouse.move(d2.x + d2.width / 2, d2.y + d2.height / 2);
    await page.mouse.down();
    await page.mouse.move(d2.x + d2.width / 2, bg.y - 30, { steps: 8 });
    await page.mouse.up();
    await expect.poll(async () => (await (await request.get('/api/items')).json()).find((i) => i.id === gutters.id).importance).toBe(10);
  } finally {
    await request.patch(`/api/items/${gutters.id}`, { data: { urgency: gutters.urgency, importance: gutters.importance } });
  }
});
