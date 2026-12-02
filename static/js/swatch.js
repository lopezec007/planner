// The colour swatch of an Ongoing or Project: it sits in the "Colour" box of
// the item's expanded row (see table.js detailRow).
//
//   colorSwatch(item, saver) -> <button> showing the item's effective colour
//   colorLabel(item)         -> the text beside it: the colour's hex, or
//                               "Ongoing colour" / "Project colour" when
//                               the item has none of its own
//
// Clicking the swatch opens Burrow's palette popover (../_ui/js/widgets.js
// popover, base.css .swatch-pop): the palette, a Custom… button (the
// browser's colour picker) and "<Type> colour" to drop the item's own
// colour again. The colour is saved on the item (shared by everyone);
// whether it shows is the per-user "parent_colors" preference (see colors.js).

import { el, PALETTE } from './util.js';
import { popover } from '../_ui/js/widgets.js';
import { ownColor } from './colors.js';
import { prefs } from './prefs.js';

let current = null; // { id, close }: the item whose palette is open

function openPalette(anchor, item, saver) {
  const typeName = item.type === 'ongoing' ? 'Ongoing' : 'Project';
  let close = () => {};
  const choose = (color) => { close(); saver({ color }); };
  const grid = el('div', { class: 'swatch-grid color-grid' }, PALETTE.map((c) => el('button', {
    class: 'swatch-opt color-opt', style: { background: c }, dataset: { color: c },
    'aria-label': c, title: c, 'aria-pressed': item.color === c ? 'true' : 'false', onClick: () => choose(c),
  })));
  const input = el('input', { type: 'color', class: 'swatch-custom-input color-custom-input', 'aria-label': 'Custom colour', tabindex: '-1', value: item.color || ownColor(item) || '#888888' });
  input.addEventListener('change', () => choose(input.value));
  const custom = el('button', { class: 'color-custom', title: 'Any colour', onClick: () => input.click() }, 'Custom…');
  const none = el('button', {
    class: 'color-none', disabled: !item.color,
    title: `No colour of its own: use the ${typeName} colour from Settings`, onClick: () => choose(''),
  }, `${typeName} colour`);
  const panel = el('div', { class: 'swatch-pop color-pop', role: 'dialog', 'aria-label': `Colour of ${item.key}`, dataset: { colorFor: item.id } },
    grid, el('div', { class: 'swatch-actions color-actions' }, custom, none, input));
  const entry = { id: item.id };
  close = popover(anchor, panel, { onClose: () => { if (current === entry) current = null; } });
  entry.close = close;
  current = entry;
  (panel.querySelector('[aria-pressed="true"]') || grid.firstElementChild).focus();
}

/** The text shown beside the swatch. */
export function colorLabel(item) {
  const typeName = item.type === 'ongoing' ? 'Ongoing' : 'Project';
  return item.color ? item.color : `${typeName} colour`;
}

export function colorSwatch(item, saver) {
  const own = item.color || '';
  const effective = ownColor(item);
  const typeName = item.type === 'ongoing' ? 'Ongoing' : 'Project';
  const hiddenByPref = own && prefs.get('parent_colors') === 'type';
  const title = own
    ? `Colour ${own}${hiddenByPref ? ' (your Colours menu keeps rows in the type colour, so it shows on the key chip)' : ''}: click to change it. Everyone sees it.`
    : `${typeName} colour from Settings: click to give this item a colour of its own (everyone sees it).`;
  const btn = el('button', {
    type: 'button', name: 'color', class: `swatch color-swatch ${own ? 'own' : 'type'}${effective ? '' : ' none'}`,
    dataset: { color: own }, title, 'aria-label': `Colour of ${item.key}`, 'aria-haspopup': 'dialog',
  });
  if (effective) btn.style.background = effective;
  btn.addEventListener('click', (e) => {
    e.stopPropagation();
    if (current && current.id === item.id) current.close();
    else openPalette(btn, item, saver);
  });
  return btn;
}
