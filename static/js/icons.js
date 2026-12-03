// Planner's icons. The set every Burrow app shares (plus, trash, check, sort,
// move, filter, expand-all, collapse-all...) is Burrow's (../_ui/js/icons.js);
// the ones only Planner draws are added to it here. icon(name) returns a fresh
// 16×16 <svg class="icon icon-NAME"> drawn with the current text colour, so it
// follows the theme. Action buttons use icons rather than text glyphs so they
// centre the same way in every font and at every screen density.
//
// Buttons that show only an icon must carry an aria-label and a title: the
// label names the control for assistive technology and the title is the
// mouseover description.

import { icon, registerIcons } from '../_ui/js/icons.js';

export { icon };

// Each entry is the inner markup of a 16×16 viewBox; strokes use
// currentColor, round caps and joins unless the entry says otherwise.
registerIcons({
  // Show / hide the tasks of every Ongoing and Project (the carets on parent rows).
  'expand-parents': '<path d="M2.5 4l2.5 2.5L7.5 4"/><path d="M9.5 5h4.5M6 9.5h8M6 13.5h8"/>',
  'collapse-parents': '<path d="M3.5 3l2.5 2.5L3.5 8"/><path d="M9 5h5M9 9.5h5M9 13.5h5"/>',
  active: '<path d="M4 2.5l9 5.5-9 5.5z" fill="currentColor" stroke="none"/>',
  backlog: '<path d="M5 4h9M5 8h9M5 12h9"/><circle cx="2.2" cy="4" r="0.9" fill="currentColor" stroke="none"/><circle cx="2.2" cy="8" r="0.9" fill="currentColor" stroke="none"/><circle cx="2.2" cy="12" r="0.9" fill="currentColor" stroke="none"/>',
  ideas: '<path d="M8 1.5a4.3 4.3 0 0 0-2.4 7.9V11h4.8V9.4A4.3 4.3 0 0 0 8 1.5z"/><path d="M6.2 13.2h3.6M7 15h2"/>',
  clear: '<circle cx="8" cy="8" r="6.3"/><path d="M5.6 5.6l4.8 4.8M10.4 5.6l-4.8 4.8"/>',
  columns: '<rect x="1.5" y="2.5" width="13" height="11" rx="1.2"/><path d="M6 2.5v11M10 2.5v11"/>',
  // Layout: nested (parent rows with indented tasks) or flat (equal rows).
  nested: '<rect x="1.5" y="1.8" width="13" height="3" rx="0.8"/><rect x="5.5" y="6.5" width="9" height="3" rx="0.8"/><rect x="5.5" y="11.2" width="9" height="3" rx="0.8"/>',
  flat: '<rect x="1.5" y="1.8" width="13" height="3" rx="0.8"/><rect x="1.5" y="6.5" width="13" height="3" rx="0.8"/><rect x="1.5" y="11.2" width="13" height="3" rx="0.8"/>',
  // Width: wide (arrows out to the edges), narrow (arrows in to the middle).
  wide: '<path d="M8 2v12M5.5 8H1M3.2 5.8L1 8l2.2 2.2M10.5 8H15M12.8 5.8L15 8l-2.2 2.2"/>',
  narrow: '<path d="M8 2v12M1 8h4.5M3.3 5.8L5.5 8l-2.2 2.2M15 8h-4.5M12.7 5.8L10.5 8l2.2 2.2"/>',
  // Width: several columns (two small tables side by side).
  multicol: '<rect x="1.5" y="2.5" width="5.5" height="11" rx="1"/><rect x="9" y="2.5" width="5.5" height="11" rx="1"/><path d="M3.3 5.5h1.9M3.3 8h1.9M3.3 10.5h1.9M10.8 5.5h1.9M10.8 8h1.9M10.8 10.5h1.9" stroke-width="1.3"/>',
  // Colours menu: a painter's palette.
  colors: '<path d="M8 1.8a6.2 6.2 0 1 0 0 12.4h1.2a1.6 1.6 0 0 0 1.1-2.7 1.6 1.6 0 0 1 1.2-2.7h1.4A2.4 2.4 0 0 0 14.2 7 6.2 6.2 0 0 0 8 1.8z"/><circle cx="5" cy="6" r="1.1" fill="currentColor" stroke="none"/><circle cx="8" cy="4.5" r="1.1" fill="currentColor" stroke="none"/><circle cx="11" cy="6" r="1.1" fill="currentColor" stroke="none"/><circle cx="5" cy="9.6" r="1.1" fill="currentColor" stroke="none"/>',
  table: '<rect x="1.5" y="2.5" width="13" height="11" rx="1.2"/><path d="M1.5 6.2h13M1.5 9.8h13M6 2.5v11"/>',
  timeline: '<path d="M2 3.5h6M5.5 8h8M3 12.5h5" stroke-width="2.6"/>',
  matrix: '<path d="M2.5 1.5v12h12"/><circle cx="6" cy="5.5" r="1.4" fill="currentColor" stroke="none"/><circle cx="10.5" cy="4.5" r="1.4" fill="currentColor" stroke="none"/><circle cx="8.5" cy="9.5" r="1.4" fill="currentColor" stroke="none"/><circle cx="12.5" cy="9" r="1.4" fill="currentColor" stroke="none"/>',
  // Row actions (table.js): discard a new row, and the grip of the drag handle.
  cross: '<path d="M4 4l8 8M12 4l-8 8"/>',
  // Type glyphs in the Ongoing/Project key chips (colors.js typeChip, drawn
  // at 12px so the strokes are heavier): a loop for an Ongoing, a flag for
  // a Project.
  ongoing: '<path d="M8 8C6.6 6 5.6 4.9 4.1 4.9a3.1 3.1 0 0 0 0 6.2C5.6 11.1 6.6 10 8 8c1.4-2 2.4-3.1 3.9-3.1a3.1 3.1 0 0 1 0 6.2C10.4 11.1 9.4 10 8 8z" stroke-width="2"/>',
  project: '<path d="M3.5 14.5V2" stroke-width="2"/><path d="M3.5 2.5h9l-2.4 3.3 2.4 3.3h-9z" fill="currentColor" stroke="none"/>',
  grip: '<circle cx="5.5" cy="3.5" r="1.3" fill="currentColor" stroke="none"/><circle cx="10.5" cy="3.5" r="1.3" fill="currentColor" stroke="none"/><circle cx="5.5" cy="8" r="1.3" fill="currentColor" stroke="none"/><circle cx="10.5" cy="8" r="1.3" fill="currentColor" stroke="none"/><circle cx="5.5" cy="12.5" r="1.3" fill="currentColor" stroke="none"/><circle cx="10.5" cy="12.5" r="1.3" fill="currentColor" stroke="none"/>',
  // Bookmarked views (bookmarks.js): a ribbon bookmark.
  bookmark: '<path d="M4.5 2.5h7v11L8 10.8l-3.5 2.7z"/>',
  // A bookmark pinned to the title bar: a drawing pin (filled while it is).
  pin: '<path d="M5.5 2.5h5M6.5 2.5v4l-2 3h7l-2-3v-4M8 9.5V14"/>',
  // The scratch pad's button: a sheet of notes.
  scratch: '<rect x="2.5" y="1.5" width="11" height="13" rx="1.2"/><path d="M5.5 5.5h5M5.5 8.5h5M5.5 11.5h3"/>',
});

/** "+N" / "+P": the key prefix of the type being created. */
export function keyGlyph(prefix) {
  const span = document.createElement('span');
  span.className = 'key-glyph';
  span.setAttribute('aria-hidden', 'true');
  span.textContent = `+${prefix}`;
  return span;
}
