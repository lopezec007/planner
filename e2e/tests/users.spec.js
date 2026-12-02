import { test, expect, users, coreUsers } from '../fixtures.js';

// Settings > Users. The users are the portal's (the seed gives work to Evan,
// Sam and Alex): Planner lists every one of them with name and colour, read
// only, and edits the two things that are its own, the chip label and the
// letter key (hotkeys.spec.js). Adding, renaming, recolouring and deleting
// are the portal's business: the page has no controls for them and the API
// refuses.

const row = (page, name) => page.locator(`.user-row[data-name="${name}"]`);
const rgb = (hex) => `rgb(${hex.match(/[0-9a-f]{2}/gi).map((h) => parseInt(h, 16)).join(', ')})`;

test('the Users section lists every user with chip, name and colour, read only', async ({ page, request }) => {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  const all = await users(request);
  await page.goto('/#/settings');
  const section = page.locator('#settings-users');
  await expect(section.locator('h2')).toContainText('Users');
  await expect(page.locator('.user-row')).toHaveCount(3);
  expect(await page.locator('.user-row .user-name').allTextContents()).toEqual(['Alex', 'Evan', 'Sam']); // by name
  for (const [name, short] of [['Alex', 'Ale'], ['Evan', 'Eva'], ['Sam', 'Sam']]) {
    const r = row(page, name);
    await expect(r.locator('.chip.colored')).toHaveText(short); // the chip label, up to 3 characters
    await expect(r.locator('.user-short')).toHaveValue(short);
    await expect(r.locator('.chip.colored')).toHaveCSS('background-color', rgb(all[name].color));
    await expect(r.locator('.user-color .dot')).toHaveCSS('background-color', rgb(all[name].color));
    await expect(r.locator('.user-hex')).toHaveText(all[name].color);
    await expect(r.locator('.user-virtual')).toHaveCount(0);
  }
  // Nothing here adds, renames, recolours or deletes: the only inputs are the label and the key.
  await expect(section.locator('input')).toHaveCount(6);
  await expect(section.locator('input:not(.user-short):not(.user-hotkey)')).toHaveCount(0);
  await expect(section.locator('button, input[type="color"], .user-delete, #new-user-name, #btn-add-user')).toHaveCount(0);
  await expect(section.locator('.manage-note')).toContainText('Users are managed in Burrow');
  // No portal here (the app alone on a port), so there is no link to its Users page.
  await expect(section.locator('.manage-link')).toBeHidden();
  expect(errors).toEqual([]);
});

test('#/users, the old address, opens Settings at the Users section', async ({ page }) => {
  await page.goto('/#/users');
  await expect(page).toHaveURL(/#\/settings\?section=users$/);
  await expect(page.locator('#settings-users')).toBeInViewport();
  await expect(page.locator('.user-row')).toHaveCount(3);
});

test('the API refuses to add, rename, recolour or delete a user', async ({ request }) => {
  const all = await users(request);
  const refused = async (res) => {
    expect(res.status()).toBe(405);
    expect((await res.json()).error).toContain('managed in Burrow');
  };
  await refused(await request.post('/api/users', { data: { name: 'Robin' } }));
  await refused(await request.delete(`/api/users/${all.Alex.id}`));
  await refused(await request.patch(`/api/users/${all.Sam.id}`, { data: { name: 'Samuel' } }));
  await refused(await request.patch(`/api/users/${all.Sam.id}`, { data: { color: '#123456' } }));
  expect(Object.keys(await users(request)).sort()).toEqual(['Alex', 'Evan', 'Sam']);
  expect((await users(request)).Sam.color).toBe(all.Sam.color);
});

test('a user renamed or recoloured in the portal shows so here; the chip label is Planner\'s and stays', async ({ page, request }) => {
  const sam = (await users(request)).Sam;
  try {
    coreUsers.update(sam.id, { name: 'Samantha', color: '#123456' });
    await page.goto('/#/settings');
    const r = row(page, 'Samantha');
    await expect(r.locator('.user-name')).toHaveText('Samantha');
    await expect(r.locator('.chip.colored')).toHaveText('Sam');
    await expect(r.locator('.chip.colored')).toHaveCSS('background-color', 'rgb(18, 52, 86)');
    await expect(r.locator('.user-hex')).toHaveText('#123456');
    await page.goto('/#/all');
    const chip = page.locator('.row.task', { hasText: 'Review budget' }).locator('.chip', { hasText: 'Sam' }).first();
    await expect(chip).toHaveCSS('background-color', 'rgb(18, 52, 86)');
    await expect(chip).toHaveAttribute('title', /Samantha/);
  } finally {
    coreUsers.update(sam.id, { name: 'Sam', color: sam.color });
  }
});

test('a virtual user is listed, marked, and can own and be assigned work', async ({ page, request }) => {
  const id = coreUsers.add('Household', { virtual: true, color: '#7a5195' });
  const item = (await (await request.get('/api/items')).json()).find((i) => i.title === 'Clean gutters');
  try {
    const hh = (await users(request)).Household;
    expect(hh).toMatchObject({ id, is_virtual: true, color: '#7a5195', short: 'Hou' });

    await page.goto('/#/settings');
    await expect(page.locator('.user-row')).toHaveCount(4);
    const r = row(page, 'Household');
    await expect(r.locator('.user-virtual')).toHaveText('virtual');
    await expect(row(page, 'Evan').locator('.user-virtual')).toHaveCount(0);
    // Its chip label is edited like anyone's.
    await r.locator('.user-short').fill('HH');
    await r.locator('.user-short').press('Enter');
    await expect(row(page, 'Household').locator('.chip.colored')).toHaveText('HH');
    await expect.poll(async () => (await users(request)).Household.short).toBe('HH');

    // In the table it is picked as owner or assignee like anyone else.
    await page.goto('/#/all');
    const task = page.locator('.row.task', { hasText: 'Clean gutters' });
    await task.locator('.chip-pick[data-name=assignee]').click();
    // Four users: a row of chips when they fit in the cell, the dropdown otherwise.
    const select = task.locator('select[name=assignee]');
    await expect(task.locator('.user-pick[data-name=assignee], select[name=assignee]')).toBeVisible();
    if (await select.count()) {
      await expect(select.locator('option')).toHaveText(['—', 'Alex', 'Evan', 'Household', 'Sam']);
      await select.selectOption(String(id));
    } else await task.locator('.user-pick[data-name=assignee] .chip', { hasText: 'HH' }).click();
    await expect(task.locator('.chip-pick[data-name=assignee]')).toHaveText('HH');
    await expect(task.locator('.chip-pick[data-name=assignee]')).toHaveAttribute('title', /^Household/);
    await expect.poll(async () => (await (await request.get(`/api/items/${item.id}`)).json()).assignee_id).toBe(id);
    expect((await request.patch(`/api/items/${item.id}`, { data: { owner_id: id } })).status()).toBe(200);
  } finally {
    await request.patch(`/api/items/${item.id}`, { data: { owner_id: item.owner_id, assignee_id: item.assignee_id } });
    coreUsers.remove('Household');
  }
});

test('the chip label is 1 to 3 characters: a blank one is refused, Escape reverts', async ({ page, request }) => {
  await page.goto('/#/settings');
  const sam = row(page, 'Sam');
  await sam.locator('.user-short').fill('   ');
  await sam.locator('.user-short').press('Enter');
  await expect(page.locator('#toast')).toContainText('1 to 3 characters');
  await expect(sam.locator('.user-short')).toHaveValue('Sam');
  await sam.locator('.user-short').fill('S');
  await expect(sam.locator('.chip.colored')).toHaveText('S'); // previewed while typing
  await sam.locator('.user-short').press('Escape');
  await expect(sam.locator('.user-short')).toHaveValue('Sam');
  await expect(sam.locator('.chip.colored')).toHaveText('Sam');
  expect((await users(request)).Sam.short).toBe('Sam');
});
