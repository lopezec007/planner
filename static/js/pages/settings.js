// Settings (#/settings, behind the gear): everything on one page, a section
// each (settings.js): General, Row colours, Highlighting, Urgency and
// importance descriptions, and Users. #/settings?section=users opens on
// that section.
//
// The title bar holds the scratch pad's button only; the navigation and the
// name lead back to the items.

import { renderSettings } from '../settings.js';
import { scratchButton } from '../scratch.js';
import { reload, setRenderer } from '../core.js';

export function mount(ctx) {
  const render = () => {
    ctx.toolbar.replaceChildren(scratchButton());
    renderSettings(ctx.main, { reload });
  };
  setRenderer(render);
  render();
  const section = ctx.params.get('section');
  const target = section && ctx.main.querySelector(`[data-section="${CSS.escape(section)}"]`);
  // (After the layout: the title bar's height is what the section stops under.)
  if (target) requestAnimationFrame(() => target.scrollIntoView({ block: 'start' }));
  return () => setRenderer(null);
}
