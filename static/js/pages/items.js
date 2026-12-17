// The items, in one of three views: #/table, #/timeline and #/matrix are
// this page mounted with that view (app.js). All items are listed, narrowed
// by the search/filter controls, which start on open work and what closed
// lately.
//
// The title bar holds the page's controls: the scratch pad's button, New (a
// menu: Ongoing or Project), expand and collapse, the search box with the
// Filters panel and the button that clears both, History, Bookmarks, how
// many items match and the effort total, and the Sort, Columns and Colours
// menus with the Nested | Flat and Wide | Narrow | Columns choices.
//
// Flat, the table width, collapsed parents, the sort order (and the
// blocked-last and done-last switches), the filters, History, the Timeline
// bar and Matrix point colours and the row colour-coding are the logged-in
// user's preferences (prefs.js); bookmarks (bookmarks.js) are named sets of
// most of them. Open detail rows and the search text are kept in memory
// only, and survive going from one view to another.

import { api } from '../api.js';
import { state } from '../state.js';
import { allGroups } from '../filters.js';
import { renderTable, expandableIds, captureFocus, restoreFocus } from '../table.js';
import { renderTimeline } from '../timeline.js';
import { renderMatrix } from '../matrix.js';
import { renderSearch, newStatus, typeAllowed, captureFocus as captureSearchFocus } from '../search.js';
import { el, toast } from '../util.js';
import { confirmDialog, menuButton } from '../../_ui/js/widgets.js';
import { beginNew, reopenLevelList } from '../cells.js';
import { prefs } from '../prefs.js';
import { renderSortMenu, normalizeSort, SORT_COLUMNS } from '../sort.js';
import { renderColumnsMenu, normalizeHidden } from '../columns.js';
import { icon } from '../icons.js';
import { renderColorsMenu } from '../colors.js';
import { scratchButton } from '../scratch.js';
import { formatEffort, effortSums } from '../effort.js';
import { reload, setRenderer } from '../core.js';
import { closedDays, historyOn } from '../filters.js';
import { renderBookmarksMenu } from '../bookmarks.js';

// UI state that is not a preference: open detail rows and the search filter
// function, which survive re-renders and the change from one view to another.
const ui = { expanded: new Set(), searchFilter: null };

// Preferences read fresh on every render.
const flag = (key) => prefs.get(key) === '1';
const collapsedSet = () => new Set((prefs.getJSON('collapsed') || []).map(Number));

export function mount(ctx, currentView) {
  const main = ctx.main, toolbar = ctx.toolbar;
  // The view shown last is the one the page opens on next time.
  if (prefs.get('view') !== currentView) prefs.set('view', currentView);

  // Every field edits in place (see cells.js). These actions add a new row,
  // delete, and reload after any change.
  const actions = {
    onNew(type) {
      if (!beginNew({ type, status: newStatus() })) return;
      // Flat has no parent rows, so a new Ongoing/Project could not be seen there.
      if (flag('flat')) { prefs.set('flat', '0'); toast('Flat turned off to show the new row', { info: true }); }
      render();
    },
    onAddTask(parent) {
      const collapsed = collapsedSet();
      if (collapsed.delete(parent.id)) prefs.set('collapsed', [...collapsed]); // the new row must be visible
      if (beginNew({ type: 'task', parentId: parent.id, status: newStatus() })) render();
    },
    onChanged: reload,
    async onDelete(item) {
      const tasks = item.type === 'task' ? 0 : (state.childrenOf.get(item.id) || []).length;
      const ok = await confirmDialog({
        title: `Delete ${item.key}?`,
        text: `"${item.title}"${item.type === 'task' ? '' : tasks ? ` and all of its tasks (${tasks})` : ' and all of its tasks'} will be deleted. Ctrl+Z brings it back.`,
        action: 'Delete', danger: true,
      });
      if (!ok) return;
      try { await api.deleteItem(item.id); await reload(); } catch (e) { toast(e.message); }
    },
  };

  function render() {
    captureSearchFocus(); // before the toolbar (and the search box with it) is rebuilt
    const flat = flag('flat');
    // Table width: one table across the window (wide), one of limited width
    // (narrow), or as many side by side as fit (multicol, see table.js).
    const width = flag('multicol') ? 'multicol' : flag('narrow') ? 'narrow' : 'wide';
    const collapsed = collapsedSet();
    // The "Ongoing / Project" column only exists in Flat; a stored sort on it
    // is set aside (not forgotten) while Flat is off.
    const storedSort = normalizeSort(prefs.getJSON('sort'));
    const setAside = (k) => !flat && SORT_COLUMNS[k.key].flatOnly;
    const sort = storedSort.filter((k) => !setAside(k));
    // A change to the visible sort columns keeps the set-aside ones in their
    // place (so removing the last visible column does not wipe them);
    // "User-defined" in the Sort menu clears everything.
    const mergeSort = (keys) => {
      const byKey = new Map(keys.map((k) => [k.key, k]));
      const out = [];
      for (const s of storedSort) {
        if (setAside(s)) out.push(s);
        else if (byKey.has(s.key)) { out.push(byKey.get(s.key)); byKey.delete(s.key); }
      }
      for (const k of keys) if (byKey.has(k.key)) out.push(k);
      return out;
    };
    const blockedLast = flag('blocked_last');
    const closedLast = flag('closed_last');
    const hidden = normalizeHidden(prefs.getJSON('hidden_cols'));

    // ---- toolbar ----
    toolbar.replaceChildren(scratchButton());
    // New: a menu of the two kinds of row that stand by themselves (a task
    // is added from its parent's row). Ongoing is greyed out there (not
    // hidden) while the type filter would hide a new one.
    toolbar.append(menuButton([icon('plus'), el('span', { class: 'btn-label' }, 'New')], () => {
      const ongoingOk = typeAllowed('ongoing');
      return [
        {
          id: 'btn-new-ongoing', label: 'Ongoing', hint: 'N-…', icon: icon('ongoing'), disabled: !ongoingOk,
          title: ongoingOk ? 'New Ongoing: a bucket for recurring work (key N-…)' : 'The current type filter hides Ongoing items; clear it to add one',
          onClick: () => actions.onNew('ongoing'),
        },
        {
          id: 'btn-new-project', label: 'Project', hint: 'P-…', icon: icon('project'),
          title: 'New Project: work with a start and an end (key P-…)',
          onClick: () => actions.onNew('project'),
        },
      ];
    }, { class: 'primary', id: 'btn-new', title: 'New Ongoing or Project', 'aria-label': 'New' }));

    toolbar.append(
      el('button', { type: 'button', id: 'btn-expand-all', 'aria-label': 'Expand all', title: 'Expand every row (descriptions, dependencies and attachments)', onClick: () => { for (const id of expandableIds(currentGroups)) ui.expanded.add(id); render(); } }, icon('expand-all')),
      el('button', { type: 'button', id: 'btn-collapse-all', 'aria-label': 'Collapse all', title: 'Collapse every row', onClick: () => { ui.expanded.clear(); render(); } }, icon('collapse-all')),
    );
    // Show / hide the tasks of every Ongoing and Project (the carets on the
    // parent rows). The preference covers every live parent, not just the
    // filtered ones, so it stays consistent as the filters change.
    const parentIds = () => state.items.filter((it) => it.parent_id == null).map((it) => it.id);
    toolbar.append(
      el('button', {
        type: 'button', id: 'btn-expand-parents', 'aria-label': 'Expand all parents', disabled: flat ? true : null,
        title: flat ? 'Flat has no Ongoing or Project rows to expand' : 'Show the tasks of every Ongoing and Project',
        onClick: () => { prefs.set('collapsed', []); render(); },
      }, icon('expand-parents')),
      el('button', {
        type: 'button', id: 'btn-collapse-parents', 'aria-label': 'Collapse all parents', disabled: flat ? true : null,
        title: flat ? 'Flat has no Ongoing or Project rows to collapse' : 'Hide the tasks of every Ongoing and Project',
        onClick: () => { prefs.set('collapsed', parentIds()); render(); },
      }, icon('collapse-parents')),
    );

    const searchSlot = el('div', { class: 'search-slot' });
    toolbar.append(searchSlot);
    // History: done and cancelled items closed longer ago than Settings keeps
    // them are left out of every view (filters.js isRetained) until this is on.
    const history = historyOn();
    const days = closedDays();
    const old = days === 0 ? 'done and cancelled items' : `done and cancelled items closed more than ${days === 1 ? '1 day' : `${days} days`} ago`;
    toolbar.append(el('button', {
      type: 'button', id: 'btn-history', class: history ? 'active' : '', 'aria-pressed': history ? 'true' : 'false', 'aria-label': 'History',
      title: history
        ? `History is on: done and cancelled items show however long ago they were closed. Click to leave out ${old}`
        : `History is off: ${old} are left out (Settings: Keep done and cancelled items for). Click to show them all`,
      onClick: () => { prefs.set('history', history ? '0' : '1'); render(); },
    }, icon('clock')));
    // Bookmarks: named views to go back to (a menu).
    const bookmarksSlot = el('div', { class: 'bookmarks-slot' });
    toolbar.append(bookmarksSlot);
    toolbar.append(el('div', { class: 'spacer' }));

    // Sort menu: the current column order (headers add to it) and the
    // user-defined option; also "blocked items last" and "done / cancelled
    // items last".
    // How many items match the search and the filters, then the effort total
    // over the tasks in view, sit just before Sort; both are filled once the
    // filters have run (below).
    const countSlot = el('div', { class: 'count-slot' });
    const effortSlot = el('div', { class: 'effort-slot', id: 'effort-slot', hidden: true });
    const sortSlot = el('div', { class: 'sort-slot' });
    toolbar.append(countSlot, effortSlot, sortSlot);
    const sortCtx = {
      sort, blockedLast, closedLast, flat,
      setSort: (keys, all = false) => { prefs.set('sort', all ? keys : mergeSort(keys)); render(); },
      setBlockedLast: (on) => { prefs.set('blocked_last', on ? '1' : '0'); render(); },
      setClosedLast: (on) => { prefs.set('closed_last', on ? '1' : '0'); render(); },
    };
    renderSortMenu(sortSlot, sortCtx);

    // Columns menu: which table columns show. Always present (disabled outside
    // the Table view, like Narrow) so the toolbar keeps its shape.
    const tableView = currentView === 'table';
    const columnsSlot = el('div', { class: 'columns-slot' });
    toolbar.append(columnsSlot);
    renderColumnsMenu(columnsSlot, {
      hidden, flat, enabled: tableView,
      setHidden: (names) => { prefs.set('hidden_cols', names); render(); },
    });

    // Colours menu: how rows are tinted (the items' own colours or the type
    // colours; tasks in their parent's colour or not).
    const colorsSlot = el('div', { class: 'colors-slot' });
    toolbar.append(colorsSlot);
    renderColorsMenu(colorsSlot, {
      parentColors: prefs.get('parent_colors'), taskColors: prefs.get('task_colors'),
      setParentColors: (mode) => { prefs.set('parent_colors', mode); render(); },
      setTaskColors: (mode) => { prefs.set('task_colors', mode); render(); },
    });

    // Choices as icon groups: Nested | Flat and Wide | Narrow | Columns (the
    // width only applies to the Table view).
    const pair = (label, choices, current, enabled, onPick) => {
      const g = el('div', { class: 'group', role: 'group', 'aria-label': label });
      for (const [value, id, name, hint] of choices) {
        const on = current === value;
        g.append(el('button', {
          type: 'button', id, class: on && enabled ? 'active' : '', disabled: enabled ? null : true,
          'aria-pressed': on ? 'true' : 'false', 'aria-label': name, title: hint, dataset: { [label.toLowerCase()]: value },
          onClick: () => { if (!on) onPick(value); },
        }, icon(value)));
      }
      return g;
    };
    toolbar.append(pair('Layout', [
      ['nested', 'btn-nested', 'Nested', 'Nested: Ongoing and Project rows with their tasks beneath them'],
      ['flat', 'btn-flat', 'Flat', 'Flat: tasks only, with their Ongoing/Project as columns'],
    ], flat ? 'flat' : 'nested', true, (v) => { prefs.set('flat', v === 'flat' ? '1' : '0'); render(); }));
    toolbar.append(pair('Width', [
      ['wide', 'btn-wide', 'Wide', tableView ? 'Wide: the table uses the full width of the window' : 'Width applies to the Table view'],
      ['narrow', 'btn-narrow', 'Narrow', tableView ? 'Narrow: constrain the table width on wide screens' : 'Width applies to the Table view'],
      ['multicol', 'btn-multicol', 'Columns', tableView ? 'Columns: on a very wide window the table continues in a second (third, ...) column beside the first, as many as fit' : 'Width applies to the Table view'],
    ], width, tableView, (v) => {
      prefs.set('narrow', v === 'narrow' ? '1' : '0');
      prefs.set('multicol', v === 'multicol' ? '1' : '0');
      render();
    }));
    // How many columns (a preference), beside the Width group while Columns is on.
    const columnCount = prefs.get('multicol_count');
    if (width === 'multicol' && tableView) {
      const sel = el('select', {
        id: 'multicol-count', class: 'multicol-count', 'aria-label': 'Number of columns',
        title: 'Number of columns: as many as fit the window comfortably, or a fixed number (the columns are squeezed to make room, down to about 60% of their width; past that, as many as fit)',
        onChange: () => { prefs.set('multicol_count', sel.value); render(); },
      }, el('option', { value: 'auto', selected: columnCount === 'auto' ? true : null }, 'Auto'));
      for (let n = 2; n <= 6; n++) sel.append(el('option', { value: String(n), selected: columnCount === String(n) ? true : null }, `${n} columns`));
      toolbar.append(sel);
    }

    // ---- content: all items, narrowed by the search/filter criteria ----
    let currentGroups = allGroups();
    if (!ui.searchFilter) ui.searchFilter = renderSearch(searchSlot, { rerender: render, countSlot });
    else renderSearch(searchSlot, { rerender: render, countSlot }); // re-mount controls into the fresh toolbar
    currentGroups = ui.searchFilter(currentGroups);
    renderEffortTotal(effortSlot, currentGroups);
    renderBookmarksMenu(bookmarksSlot); // once the filters are in place: it shows which bookmark is in view

    // First-run guidance: nothing to show yet.
    const hint = !state.items.length
      ? el('p', { class: 'hint', id: 'first-run-hint' },
          'Welcome. Use New in the title bar to create your first Ongoing or Project; the people to give them to are Burrow’s users (their chips are under ', el('a', { href: '#/settings?section=users' }, 'Settings'), ').')
      : null;

    const tableOpts = {
      groups: currentGroups, expanded: ui.expanded, actions, collapsed, flat, sort, blockedLast, closedLast, hidden,
      onCollapse: () => prefs.set('collapsed', [...collapsed]),
      onSort: sortCtx.setSort,
    };
    if (currentView === 'table') {
      const wrap = el('div', { class: `table-wrap ${width === 'narrow' ? 'constrained' : ''}` });
      // An Owner or Assignee chip that has the focus (reached with Tab, or just
      // set with a user's hotkey) keeps it across the redraw, so the next key
      // lands in the same cell; so does an urgency / importance box whose
      // value was just picked from its dropdown, or whose dropdown is open
      // (cells.js levelControl: the dropdown opens again on the new box).
      const active = document.activeElement;
      const keep = active?.classList.contains('chip-pick') || active?.dataset.levelPicked || active?.getAttribute('aria-expanded') === 'true';
      const chipFocus = keep ? captureFocus(main) : null;
      main.replaceChildren(...[hint, wrap].filter(Boolean));
      renderTable(wrap, { ...tableOpts, mode: 'full', multicol: width === 'multicol', narrow: width === 'narrow', columnCount });
      restoreFocus(main, chipFocus);
      reopenLevelList();
    } else {
      const wrap = el('div', { class: 'table-wrap' });
      // The Matrix stays in view while the list scrolls (the Timeline's bars
      // are aligned to the rows, so it scrolls with them).
      const panel = el('div', { class: `panel${currentView === 'matrix' ? ' sticky' : ''}`, id: 'panel' });
      main.replaceChildren(el('div', { class: 'split' }, wrap, panel));
      const draw = (handle) => {
        const viewCtx = {
          rerender: render, onChanged: reload,
          // Timeline bar colouring (a preference): assignee | owner | importance | urgency | combo | parent.
          barColor: prefs.get('bar_color'),
          setBarColor: (mode) => { prefs.set('bar_color', mode); render(); },
          // Matrix point colouring (a preference): assignee | owner | parent.
          pointColor: prefs.get('point_color'),
          setPointColor: (mode) => { prefs.set('point_color', mode); render(); },
          // Matrix point labels (a preference): key | title.
          labelMode: prefs.get('matrix_labels'),
          setLabelMode: (mode) => { prefs.set('matrix_labels', mode); render(); },
          // Matrix dot size (a preference): effort | same.
          sizeMode: prefs.get('matrix_size'),
          setSizeMode: (mode) => { prefs.set('matrix_size', mode); render(); },
          // Matrix: leave done/cancelled tasks out of the plot (a preference).
          hideClosed: flag('matrix_hide_closed'),
          setHideClosed: (on) => { prefs.set('matrix_hide_closed', on ? '1' : '0'); render(); },
        };
        if (currentView === 'timeline') renderTimeline(panel, handle, viewCtx);
        else renderMatrix(panel, handle, viewCtx);
      };
      renderTable(wrap, { ...tableOpts, mode: 'title-only', onRendered: draw });
    }
    main.dataset.view = currentView; // the view is drawn (styles and tests can tell which)
  }

  setRenderer(render);
  render();
  return () => setRenderer(null);
}

/** The badge beside Sort, after the count of matching items (no label: the tooltip says what it is): the effort over every task in view that is not
 *  done or cancelled (the same tasks the parent rows sum), with the done or
 *  cancelled part in the tooltip. Absent while no task in view has an effort. */
function renderEffortTotal(slot, groups) {
  const { open, closed } = effortSums(groups.flatMap((g) => g.tasks));
  slot.replaceChildren();
  slot.hidden = !(open || closed);
  if (slot.hidden) return;
  const parts = [`${formatEffort(open)} of effort over the tasks in view that are not done or cancelled`];
  if (closed) parts.push(`${formatEffort(closed)} in done or cancelled tasks`);
  slot.title = parts.join('; ');
  slot.append(el('span', { class: 'effort-total', id: 'effort-total', dataset: { open, closed } }, open ? formatEffort(open) : '—'));
}
