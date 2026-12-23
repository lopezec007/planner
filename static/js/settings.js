// The Settings page's content: general options (week start, default status,
// how long closed items stay in view, effort options), row
// colours, highlighting, what the urgency and importance values mean, and
// the users with their chips (users.js). pages/settings.js mounts it.
//
// renderSettings(main, ctx)   ctx = { reload() } reloads state and re-renders.
// Settings live on the server (GET/PATCH api/settings) so everyone sees the
// same values.

import { api } from './api.js';
import { state, STATUSES, STATUS_LABEL } from './state.js';
import { renderUsers } from './users.js';
import { el, toast, contrastText } from './util.js';
import { DEFAULT_EFFORT_OPTIONS, effortOptions, formatEffort, parseEffort } from './effort.js';
import { levelColor } from './cells.js';
import { LEVEL_FIELDS, LEVEL_NAME, levelValues, levelDescriptions } from './levels.js';
import { closedDays } from './filters.js';

const MAX_DESCRIPTION = 200; // characters, as the server enforces

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const DEFAULT_COLORS = { color_ongoing: '#2a9d8f', color_project: '#5b6cff', color_task: '', color_unassigned: '#9aa3ad', hl_warn_color: '#f5a524', hl_alert_color: '#e5484d' };
const DEFAULT_NUMBERS = { date_warn_days: 7, date_alert_days: 0 };

// Presets for the urgency/importance colour ramp (values 0..10; '' = none).
const RAMP_PRESETS = {
  classic: { label: 'Classic (6-8 warn, 9-10 alert)', colors: ['', '', '', '', '', '', '#f5a524', '#f5a524', '#f5a524', '#e5484d', '#e5484d'] },
  high: { label: 'High only (8-10)', colors: ['', '', '', '', '', '', '', '', '#f5a524', '#e5484d', '#b3121a'] },
  traffic: { label: 'Traffic light (green to red)', colors: ['#2e9e4f', '#4caf50', '#7cb342', '#9ccc3d', '#c0ca33', '#fdd835', '#ffb300', '#fb8c00', '#f4511e', '#e53935', '#b71c1c'] },
  heat: { label: 'Heat (yellow to red)', colors: ['#fff59d', '#fff176', '#ffee58', '#ffd54f', '#ffca28', '#ffb300', '#ff9800', '#f57c00', '#ef6c00', '#e64a19', '#d32f2f'] },
  blues: { label: 'Blues (light to deep)', colors: ['#e3f2fd', '#bbdefb', '#90caf9', '#64b5f6', '#42a5f5', '#2196f3', '#1e88e5', '#1976d2', '#1565c0', '#0d47a1', '#0b3d91'] },
  grey: { label: 'Greyscale', colors: ['#f5f5f5', '#e0e0e0', '#cfcfcf', '#bdbdbd', '#a8a8a8', '#9e9e9e', '#8a8a8a', '#757575', '#5f5f5f', '#424242', '#212121'] },
  none: { label: 'None', colors: ['', '', '', '', '', '', '', '', '', '', ''] },
};

function currentRamp(key) {
  try {
    const r = JSON.parse(state.settings[key] || '[]');
    if (Array.isArray(r) && r.length === 11) return r;
  } catch {}
  return RAMP_PRESETS.classic.colors.slice();
}

/** One colour ramp (urgency or importance): a preset dropdown and 11 cells. */
function levelRamp(ctx, key, label) {
  const ramp = currentRamp(key);
  const saveRamp = () => save({ [key]: JSON.stringify(ramp) }, ctx);
  const id = `setting-${key.replace('_colors', '')}-preset`;
  const preset = el('select', { id, 'aria-label': `${label} colour ramp preset` },
    el('option', { value: '' }, 'Apply a preset…'));
  for (const [k, p] of Object.entries(RAMP_PRESETS)) preset.append(el('option', { value: k }, p.label));
  preset.addEventListener('change', () => {
    if (!preset.value) return;
    ramp.splice(0, ramp.length, ...RAMP_PRESETS[preset.value].colors);
    saveRamp();
  });
  const cells = el('div', { class: 'ramp', dataset: { ramp: key } });
  ramp.forEach((c, i) => {
    const swatch = el('input', { type: 'color', value: c || '#888888', 'aria-label': `${label} colour for ${i}`, dataset: { level: i } });
    swatch.addEventListener('change', () => { ramp[i] = swatch.value; saveRamp(); });
    const sample = el('span', { class: 'ramp-sample ' + (c ? 'hl-level' : ''), style: c ? { background: c, color: contrastText(c) } : {} }, String(i));
    const clear = el('button', { type: 'button', class: 'ramp-clear', title: 'No highlight for this value', disabled: c ? null : true, dataset: { clear: i } }, 'none');
    clear.addEventListener('click', () => { ramp[i] = ''; saveRamp(); });
    cells.append(el('div', { class: 'ramp-cell' + (c ? '' : ' unset') }, sample, swatch, clear));
  });
  return [
    el('div', { class: 'settings-row' }, el('label', { for: id }, label), preset),
    cells,
  ];
}

function levelRamps(ctx) {
  return [
    el('p', { class: 'hint' }, 'Each urgency and importance value gets its own colour (or none). Pick a preset to fill a ramp, then adjust any value.'),
    ...levelRamp(ctx, 'importance_colors', 'Importance'),
    ...levelRamp(ctx, 'urgency_colors', 'Urgency'),
  ];
}

async function save(patch, ctx) {
  try {
    await api.updateSettings(patch);
    await ctx.reload();
  } catch (e) {
    toast(e.message);
  }
}

function section(id, title, ...children) {
  return el('section', { class: 'section settings-section', id: `settings-${id}`, dataset: { section: id } }, el('h2', {}, title), ...children);
}

function weekStartRow(ctx) {
  const sel = el('select', { id: 'setting-week-start', 'aria-label': 'First day of the week' });
  for (let i = 0; i < 7; i++) sel.append(el('option', { value: String(i), selected: String(i) === String(state.settings.week_start) ? true : null }, DAYS[i]));
  sel.addEventListener('change', () => save({ week_start: sel.value }, ctx));
  return el('div', { class: 'settings-row' },
    el('label', { for: 'setting-week-start' }, 'Week starts on'),
    sel,
    el('span', { class: 'settings-help' }, 'Used for the week boundaries in the Timeline.'));
}

/** Status given to new projects and tasks (when the filters in effect admit it). */
function defaultStatusRow(ctx) {
  const current = STATUSES.includes(state.settings.default_status) ? state.settings.default_status : 'todo';
  const sel = el('select', { id: 'setting-default-status', 'aria-label': 'Default status for new projects and tasks' });
  for (const s of STATUSES) sel.append(el('option', { value: s, selected: s === current ? true : null }, STATUS_LABEL[s]));
  sel.addEventListener('change', () => save({ default_status: sel.value }, ctx));
  return el('div', { class: 'settings-row' },
    el('label', { for: 'setting-default-status' }, 'Default status for new projects and tasks'),
    sel,
    el('span', { class: 'settings-help' }, 'Used when the current filters show it; otherwise a new row takes a status the filters show (Backlog under the Backlog template).'));
}

/** How many days a done or cancelled item stays in view after it was
 *  closed (0 to 365; 0 = it leaves as soon as it is closed): everywhere,
 *  unless the user's History switch is on, and in the Active template. */
function closedDaysRow(ctx) {
  const current = closedDays();
  const inp = el('input', { type: 'number', id: 'setting-closed-days', min: 0, max: 365, step: 1, value: String(current), 'aria-label': 'Days to keep done and cancelled items in view' });
  inp.addEventListener('change', () => {
    const n = Number(inp.value);
    if (inp.value.trim() === '' || !Number.isInteger(n) || n < 0 || n > 365) {
      inp.value = String(current);
      toast('Enter a whole number of days from 0 to 365.');
      return;
    }
    if (n !== current) save({ closed_days: String(n) }, ctx);
  });
  return el('div', { class: 'settings-row' },
    el('label', { for: 'setting-closed-days' }, 'Keep done and cancelled items for'),
    inp,
    el('span', {}, 'days'),
    el('span', { class: 'settings-help' }, 'How long an item stays in view after it is marked done or cancelled (0: it leaves at once), whatever the filters; History in the View menu of the title bar shows the older ones too. It is also the window of the Active template. A number typed into the Filters panel\'s "or closed within" box is kept as it is, and can only narrow this while History is off.'));
}

/** Effort options: the durations a task's Effort can be set to, as chips
 *  with a remove button each, an add field (minutes, or 1h 30m / 2h / 45m)
 *  and a reset to the defaults. The server refuses to drop an option that a
 *  live open task uses; its message (naming the tasks) shows in a toast and
 *  the list stays as it was. */
function effortOptionsBlock(ctx) {
  const options = effortOptions();
  const saveOptions = async (list) => {
    const next = [...new Set(list)].sort((a, b) => a - b);
    if (!next.length) { toast('Keep at least one effort option.'); return; }
    try {
      await api.updateSettings({ effort_options: JSON.stringify(next) });
      await ctx.reload();
    } catch (e) {
      toast(e.message, { ms: 8000 }); // the message lists the tasks still using the option
    }
  };
  const chips = el('div', { class: 'effort-options', role: 'list', 'aria-label': 'Effort options' });
  for (const o of options) {
    chips.append(el('span', { class: 'effort-chip', role: 'listitem', dataset: { effort: o } },
      el('span', { class: 'effort-chip-text' }, formatEffort(o)),
      el('button', {
        type: 'button', class: 'effort-remove', title: `Remove ${formatEffort(o)}`, 'aria-label': `Remove ${formatEffort(o)}`, dataset: { effortRemove: o },
        onClick: () => saveOptions(options.filter((x) => x !== o)),
      }, '×')));
  }
  const input = el('input', { type: 'text', id: 'setting-effort-add', class: 'effort-add', placeholder: 'e.g. 1h 30m', 'aria-label': 'New effort option (minutes, or 1h 30m)', autocomplete: 'off' });
  const add = () => {
    const v = parseEffort(input.value);
    if (v == null) { toast('Enter a duration as minutes (90) or hours and minutes (1h 30m, 2h, 45m).'); return; }
    if (options.includes(v)) { toast(`${formatEffort(v)} is already an option.`); input.value = ''; return; }
    saveOptions([...options, v]);
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
  const addBtn = el('button', { type: 'button', id: 'setting-effort-add-btn', title: 'Add this duration to the options', onClick: add }, 'Add');
  const isDefault = options.length === DEFAULT_EFFORT_OPTIONS.length && options.every((o, i) => o === DEFAULT_EFFORT_OPTIONS[i]);
  const reset = el('button', {
    type: 'button', class: 'settings-reset', id: 'setting-effort-reset', disabled: isDefault ? true : null, dataset: { reset: 'effort_options' },
    title: `Back to ${DEFAULT_EFFORT_OPTIONS.map(formatEffort).join(', ')}`, onClick: () => saveOptions(DEFAULT_EFFORT_OPTIONS),
  }, 'Reset to defaults');
  return el('div', { class: 'settings-block', id: 'setting-effort-options' },
    el('div', { class: 'settings-row' },
      el('label', { for: 'setting-effort-add' }, 'Effort options'),
      el('span', { class: 'settings-help' }, 'The durations a task\'s Effort can be set to. An option still used by an open task cannot be removed.')),
    chips,
    el('div', { class: 'settings-row' }, input, addBtn, reset));
}

function colorRow(key, label, help, ctx) {
  const current = state.settings[key] || '';
  const isDefault = current === DEFAULT_COLORS[key];
  const input = el('input', { type: 'color', id: `setting-${key}`, value: current || '#888888', 'aria-label': label });
  input.addEventListener('change', () => save({ [key]: input.value }, ctx));
  const reset = el('button', { type: 'button', class: 'settings-reset', disabled: isDefault ? true : null, dataset: { reset: key } }, 'Reset');
  reset.addEventListener('click', () => save({ [key]: DEFAULT_COLORS[key] }, ctx));
  return el('div', { class: 'settings-row' },
    el('label', { for: `setting-${key}` }, label),
    input,
    el('code', { class: 'settings-hex' }, current || 'none'),
    reset,
    el('span', { class: 'settings-help' }, help));
}

function numberInput(key, min, max) {
  const inp = el('input', { type: 'number', id: `setting-${key}`, min, max, value: state.settings[key] ?? DEFAULT_NUMBERS[key], 'aria-label': key });
  inp.addEventListener('change', () => { if (inp.value !== '') save({ [key]: inp.value }, ctxRef); });
  return inp;
}
let ctxRef = null;

function highlightRows(ctx) {
  ctxRef = ctx;
  const row = (key, label, dateKey, help) => el('div', { class: 'settings-row settings-hl' },
    el('label', { for: `setting-${key}` }, label),
    (() => { const r = colorRow(key, label, '', ctx); r.classList.add('settings-inline'); r.querySelector('label').remove(); return r; })(),
    el('span', { class: 'settings-preview ' + (key === 'hl_warn_color' ? 'hl-warn' : 'hl-alert') }, 'sample'),
    el('span', { class: 'settings-help' }, 'end date within'), numberInput(dateKey, -1, 365), el('span', { class: 'settings-help' }, help));
  return [
    el('p', { class: 'hint' }, 'End dates within the given number of calendar days of today are highlighted. Alert takes precedence over warn. Use -1 to disable a rule.'),
    row('hl_warn_color', 'End date warn', 'date_warn_days', 'days'),
    row('hl_alert_color', 'End date alert', 'date_alert_days', 'days (0 = today or overdue)'),
    ...levelRamps(ctx),
  ];
}

/** One field's descriptions: a text box per value (importance starts at -1),
 *  each beside the value drawn in its ramp colour. A box saves when it is
 *  left or Enter is pressed; emptying it removes the description. */
function descriptionList(ctx, field) {
  const name = LEVEL_NAME[field];
  const current = levelDescriptions(field);
  const list = el('div', { class: 'level-descriptions', dataset: { descriptions: field } }, el('h3', {}, name));
  for (const v of levelValues(field)) {
    const id = `setting-${field}-description-${v}`;
    const color = levelColor(v, field);
    const input = el('input', {
      type: 'text', id, maxlength: MAX_DESCRIPTION, value: current[v] || '', placeholder: 'No description', autocomplete: 'off',
      'aria-label': `What ${name.toLowerCase()} ${v} means`, dataset: { level: v },
    });
    const commit = () => {
      const text = input.value.trim();
      if (text === (current[v] || '')) { input.value = text; return; }
      const next = { ...current };
      if (text) next[v] = text; else delete next[v];
      save({ [`${field}_descriptions`]: JSON.stringify(next) }, ctx);
    };
    input.addEventListener('change', commit);
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') { e.preventDefault(); input.blur(); }
      else if (e.key === 'Escape') { input.value = current[v] || ''; input.blur(); }
    });
    list.append(el('div', { class: 'level-description' },
      el('label', { for: id, class: 'ramp-sample ' + (color ? 'hl-level' : 'unset'), style: color ? { background: color, color: contrastText(color) } : {} }, String(v)),
      input));
  }
  return list;
}

function levelDescriptionBlocks(ctx) {
  return [
    el('p', { class: 'hint' }, 'Say what each value means (for example "Must happen this week" for urgency 8). The text shows when the pointer rests on a value in the table, and on the numbers and names of the Matrix axes. Leave a box empty for no description.'),
    el('div', { class: 'level-description-lists' }, ...LEVEL_FIELDS.map((f) => descriptionList(ctx, f))),
  ];
}

export function renderSettings(main, ctx) {
  const usersBox = el('div', { class: 'settings-users' });
  main.replaceChildren(el('div', { class: 'settings-page' },
    section('general', 'General', weekStartRow(ctx), defaultStatusRow(ctx), closedDaysRow(ctx), effortOptionsBlock(ctx)),
    section('colours', 'Row colours',
      el('p', { class: 'hint' }, 'Rows are tinted with these colours in both light and dark themes.'),
      colorRow('color_ongoing', 'Ongoing rows', '', ctx),
      colorRow('color_project', 'Project rows', '', ctx),
      colorRow('color_task', 'Task rows', 'No tint by default.', ctx),
      colorRow('color_unassigned', 'No assignee', 'Matrix points and Timeline bars of items with no assignee.', ctx)),
    section('highlighting', 'Highlighting', ...highlightRows(ctx)),
    section('descriptions', 'Urgency and importance descriptions', ...levelDescriptionBlocks(ctx)),
    section('users', ['Users', el('span', { class: 'muted', id: 'users-count' }, String(state.users.length))], usersBox),
  ));
  renderUsers(usersBox, ctx);
}
