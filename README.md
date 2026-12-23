# Planner

A greatly simplified, self-hosted task planner. See [spec.md](spec.md) for the
full requirements.

## Build and run

Planner 2.0 is an app behind the [Burrow](https://github.com/lopezec007/burrow)
portal: the portal does the HTTPS and the logging in and passes each request
on over a unix socket, saying whom it is from. Planner has no users or
passwords of its own, and keeps its data in PostgreSQL, in a schema of the
database it shares with the portal. (1.x was a stand-alone server over one
SQLite file; [From 1.x](#from-1x-the-sqlite-file) has the way across.)

Requires Go 1.26+ and PostgreSQL 15+. No Node toolchain is needed to build or
run; Node is only used for the browser tests.

    make build          # ./planner, with the git description as its build id
    make dist           # dist/planner: static linux/amd64, no cgo

Planner uses Burrow's Go packages and shared front end
(`github.com/lopezec007/burrow`, pinned by tag in `go.mod`). To build against
a checkout beside this one instead, which is how the two are developed
together, put a `go.work` (gitignored) in the repository root:

    go 1.26.6
    use (
        .
        ../burrow
    )
    replace github.com/lopezec007/burrow v0.7.2 => ../burrow

For development there is no portal: `-dev-user` names the user every request
is taken to be from.

    createdb planner_dev        # once; the name must end in _dev
    make demo                   # wipe it; users Evan, Sam and Alex; made-up work (scripts/seed.sh)
    make run                    # http://127.0.0.1:8080 as Evan (DEV_USER=Sam for another), UI served from static/

### Flags

    planner [-addr unix:/run/planner/planner.sock] [-db postgres:///burrow?host=/var/run/postgresql]
            [-schema planner] [-backup-dir DIR] [-static DIR] [-dev-user NAME]
    planner -version
    planner migrate       [-db URL] [-schema planner] [-backup-dir DIR]
    planner import-sqlite -from FILE [-db URL] [-schema planner] [-backup-dir DIR]

| Flag | Environment | Default | |
|---|---|---|---|
| `-addr` | `PLANNER_ADDR` | `unix:/run/planner/planner.sock` | `unix:PATH`, the socket the portal reaches Planner on, or `host:port` (development) |
| `-db` | `PLANNER_DATABASE_URL` | `postgres:///burrow?host=/var/run/postgresql` | PostgreSQL connection URL |
| `-schema` | `PLANNER_SCHEMA` | `planner` | the schema with Planner's tables; the portal's users are in `core` |
| `-backup-dir` | `PLANNER_BACKUP_DIR` | `$STATE_DIRECTORY/backups` under systemd, else `./backups` | where the schema is dumped before a migration; `off` migrates without a dump |
| `-static` | `PLANNER_STATIC_DIR` | (built in) | serve the UI from this directory, uncached (development) |
| `-dev-user` | `PLANNER_DEV_USER` | | take every request to be from this user: development and tests only |

`planner -version` prints the semantic version, its release date and the git
build id (the version in the title bar shows the same). The version and
date live at the top of `main.go`; bump them when cutting a release.

On a TCP address without `-dev-user` Planner still believes the portal's
headers, from anyone who can reach the port, and says so in the log: behind
the portal it listens on the unix socket, which only the portal can open.

## Data

Everything is in PostgreSQL: schema `planner` of database `burrow`, beside
the portal's schema `core`, which has the users. Planner's sessions run with
`search_path = planner, core`; its role owns its own schema and may only read
`core.Users`.

    Item_Types, Statuses     the fixed vocabularies (Item_Types also holds each type's key counter)
    Items                    Ongoing items, projects and tasks; Owner_ID and Assignee_ID -> core.Users
    Status_History           every status an item has had, and when
    Dependencies             blocker -> blocked
    Attachments              files, as bytea
    Settings                 the installation's settings (rows only for what differs from the defaults)
    User_Profiles            what only Planner knows about a user: chip label and assignment key
    User_Prefs               a user's view preferences
    User_Bookmarks           a user's bookmarked views (named sets of preferences)
    Scratch_Pads             one pad per user, and the shared one (User_ID NULL)

Names follow the suite's conventions (`Capitalized_Snake_Case`, unquoted;
`PK_`/`UN_`/`FK_`/`CK_`/`IX_`; `*_UTC` time stamps, `timestamp(0)`; `Is_*`
flags); `internal/db/migrations/0001_schema.sql` is the commented schema.

**Users are the portal's.** They are added, renamed, recoloured and deleted in
Burrow. Rows that are only a user's settings (profile, preferences, bookmarks,
pad) go with the user; work does not: the portal cannot delete a user who owns or is
assigned a live item. Deleted items let their people go (who they were is
kept aside, and comes back on restore if the user still exists).

**Migrations** are the numbered files in `internal/db/migrations/`, built
into the binary and applied on start (and by `planner migrate`, which then
exits). A schema that already holds data is first dumped with `pg_dump` into
the backup directory as `planner-pre-migration-<time>-v<version>.dump` (the
newest five are kept); if the dump fails the schema is left alone and the
service does not start. To go back: stop the service, install the previous
binary, and

    pg_restore --clean --if-exists -d burrow /var/lib/planner/backups/planner-pre-migration-....dump

as the `planner` role. A released migration is never edited; schema changes
are new files.

**Concurrency.** Every change that reads items and then writes them (creating,
editing, deleting and restoring, reordering, dependencies, the effort options)
takes one advisory lock per schema inside its transaction, so the rules that
span rows (no dependency cycles, one parent type, sibling order, keys never
reused) hold whatever arrives at once. Reads take no lock.

### From 1.x: the SQLite file

`planner import-sqlite -from /var/lib/planner/planner.db` copies a Planner 1.x
file (any 1.x version) into a migrated, still empty schema, in one
transaction. It is run once, by `deploy/migrate-to-burrow.sh`, as PostgreSQL's
superuser, because it writes the portal's users:

- the file's users are matched to the portal's by name, whatever the case;
  the ones the portal lacks are added with their colour and no password (they
  choose one at their first login). If the portal then has no admin, its
  lowest-numbered person becomes one;
- every row is copied under its old id, with the users' ids rewritten (also
  inside the stored filters); ids and keys go on where the file stopped;
- it prints who became whom and what it copied, and refuses a schema that
  already holds items.

The file is first copied into the backup directory (`planner-1.x-<time>.db`,
with its `-wal` if there is one; `-backup-dir off` skips that, and is what
`deploy/migrate-to-burrow.sh` passes, having made the copy itself as
`planner-pre-burrow-<time>.db`) and is never written to: the import works on a private copy in `$TMPDIR`. Time stamps lose
their fractions of a second; nothing else changes. The file and that copy
are the way back to 1.x.

## Using it

1. **The title bar** is the one every Burrow app has. From the left: the
   Burrow button (the other apps, and the portal's home page), Planner's
   name, the three views as navigation (icons for **Table**, **Timeline**
   and **Matrix**, named in their tooltips; each is a page of its own,
   `#/table`, `#/timeline` and `#/matrix`, and opening Planner without one
   goes to the view you used last), then the page's own controls. At the
   far right: the version (hover it for the release date and build), the
   gear, which opens **Settings**, and your name, with a menu to log out or
   change your password. The title bar stays put: only the page under it
   scrolls. The views' controls sit beside the navigation when everything
   fits on one line (a window about 1440px wide or more), and otherwise take
   a line of their own under it.

   **The people who own or are assigned work are Burrow's users**: they
   are added, renamed, given their colour and removed on Burrow's Users
   page, and Planner lists every one of them, the ones who never log in
   ("virtual" users, kept for work that belongs to somebody without an
   account) included. A user's colour highlights the Owner and Assignee
   columns everywhere. **Settings > Users** shows them all, with the two
   things about a user that are Planner's own and are edited there (Enter
   or leaving the field saves): a chip label of up to three characters
   (initials, or the start of the name), which is what the chips show (the
   full name is in the tooltip), and a **key** (one letter) for assigning
   the user from the keyboard, see step 3. Behind the portal the section
   links to Burrow's Users page for everything else.
2. The **search box** looks in keys, titles and descriptions. The
   **Filters** button beside it opens a panel that narrows what shows by
   type, by status ("or closed within" also lets in what was closed in the
   last so many days), by **Ongoing / Project** ("Tasks of": tick any
   number of them in the list, which has its own search box, All and None,
   and only they and their tasks show; this is what narrows Flat to the
   work you pick), by owner, assignee, blocked and end date, and can hide
   Ongoing and Project rows with no matching tasks. The button carries the
   number of filters in effect, and **Clear** (the crossed circle after it)
   removes the search and every filter and shows everything. How many items
   match is at the right of the controls, beside the effort total. Filters
   apply to each item's own fields; the filter settings are remembered with
   your other preferences, the search text is not.

   You start with To-Do, In-Progress and Validating items plus anything
   closed in the last 14 days (the number of days is "Keep done and
   cancelled items for" in Settings and follows it; a number of days you
   type into "or closed within" is your own and stays when the setting
   changes), without the Ongoing and Project rows that have no such task.
   Filters you want to go back to are saved as **bookmarks** (below): the
   Active, Backlog and Ideas buttons of earlier versions are gone, and a
   bookmark of each does what they did. (The old filter addresses,
   `#/active`, `#/backlog`, `#/ideas` and `#/all`, still work: they set
   that filter and open the view you used last.) A filter on an Ongoing or
   Project that has since been deleted is dropped.

   **Old closed items** are left out of every view, whatever the filters
   (none, Clear, any status, a search): a done or cancelled item closed
   longer ago than "Keep done and cancelled items for" in Settings (14 days
   by default; 0 leaves out every closed item) is not in the Table, Flat,
   the Timeline, the Matrix, the search results, the task counts and
   effort sums, the Timeline's spans worked out from tasks, or the pickers
   for dependencies and Move. When it was closed is the last change of its
   status (its status history). An Ongoing or Project left out that way
   still shows above any of its tasks that do show; one whose tasks are
   all left out shows on its own, as an empty parent does ("Hide Ongoing
   and Project rows with no matching tasks" drops it). Dependencies already recorded
   on such an item keep showing as keys. The **History** button (the clock
   in the View menu at the end of the title bar, which is lit while History
   is on) brings them all back, in every
   view, until it is turned off; it is off to start with and is remembered
   with your preferences. A number typed into "or closed within" can only
   narrow the window while History is off; with History on it applies as
   typed. The window you start with (the setting) is the setting's either way.

   **Bookmarks** (the bookmark button after the search box) are views you name
   and go back to: "Save current view as…" keeps the view (Table, Timeline
   or Matrix), the filters and the search text, Nested or Flat, the sort
   (with Blocked / Done last), the hidden columns, the width (Wide, Narrow,
   Columns and their number), History, and the Timeline's and Matrix's own
   choices (colouring, labels, dot size, Closed). Choosing one puts all of
   that back, as if you had set it by hand, so it is also what Planner opens
   with next time; collapsed parents, open rows, the Timeline's zoom, the
   Colours menu and the scratch pad stay as they are. The button is lit, and
   its menu ticks the bookmark, while the view on screen is exactly one of
   them. In the menu each bookmark has buttons to pin it, to move it up or
   down, to update it to the view on screen, to rename it and to delete it.
   A pinned bookmark is also in the title bar, to the right of the
   Bookmarks button, one click away (lit while it is the view on screen;
   pinned ones stand in the order of the menu, and a long name is cut short
   there); its pin in the menu unpins it. Each has
   an address, `#/view/<id>` (the menu's entries and the pinned ones are
   links to it), which opens it. Bookmarks are yours alone, kept on the server (at most 50,
   names up to 60 characters, unique for you whatever the case); a change
   shows in your other tabs at once. A bookmark whose filters name a user
   who has since gone is applied as stored filters are (that filter is
   dropped).
   The **+** button (New) in the title bar opens a menu: **Ongoing** or **Project** adds a
   blank row; fill in the title (required) and anything else, then press
   Enter or the ✓ button (✕ or Escape discards; one click on either is
   enough wherever the cursor is, the description included). A new project or task starts in the
   default status from Settings (To-Do unless changed) when the filters in
   effect would show it, otherwise in a status they do show. Use the **+** on an Ongoing or Project row
   to add a task beneath it.
3. There is no edit mode: click any field to change it and it saves at once.
   Titles, dates and the description become inputs when clicked (Enter or
   leaving the field saves, Escape reverts; Ctrl+Enter in the description;
   switching to another window and back leaves an open title or description
   editor as it was, still focused).
   Owner and Assignee show the current user's chip; click it to pick another
   (a row of every user's chip when they fit in the cell, a dropdown
   otherwise; click the pressed chip to clear). With the chip focused (Tab
   to it) or its picker open, pressing a user's key from Settings sets that
   user and Backspace or Delete clears the cell; the cell keeps the focus,
   so Tab moves on to the next. (When the picker is a dropdown, Chrome
   keeps the keys for its own list while it is open: press the key with
   the cell focused instead.) The `~` before a date marks it approximate; click it to
   pin it firm (the `~` becomes a 📌; click again to make it approximate).
   In the urgency and importance fields a single key sets the
   value: 0 to 9 for themselves, the `~` key (left of 1; Shift is not
   needed) for 10 and, for importance only, - for -1;
   nothing but digits can be typed there. Resting the pointer on a value
   shows what it means, when Settings describes it. Clicking the field (or
   Space, Alt+Down or F4 in it) opens a list of every value, highest first,
   each with its colour and its description from Settings ("No
   description" where there is none), the current one ticked: click one,
   or move with Up/Down (Home/End) and press Enter, to set it; Escape or a
   click elsewhere closes it. The single keys work the same with the list
   open (and close it), and Tab moves on as always. **Effort** is a dropdown of the
   durations configured in Settings (15m to 64h by default); an Ongoing or
   Project row shows the effort of the open tasks listed beneath it, and a
   badge in the page header, beside Sort, carries the total over every open
   task in view (hover either for the done/cancelled part). Leaving the items (the gear, the back button)
   while a new row or a text edit is in progress shows a warning and stays
   put; finish the edit (Enter) or discard it (Escape) first. Going from
   one view to another is not leaving: the new row comes along. Reloading or
   closing the tab asks the browser's usual confirmation.
4. Expand a row with the ▸ at its right (the first of the row's buttons) for
   its description, its attachments and, for projects
   and tasks, its dependencies; an Ongoing or Project also gets a **Colour**
   box there (see Item colours below). The description is markdown, rendered
   densely (a single newline is a line break, a blank line a new paragraph).
   The caret at the far left of an Ongoing or Project row
   hides its tasks (remembered across reloads); while hidden, the count
   after the title is of the tasks that pass the current filters, and the
   toolbar's expand-all-parents / collapse-all-parents buttons (next to the
   expand-all / collapse-all buttons for the details) do it for every parent
   at once. **Flat** shows tasks only,
   with the parent's key and title as the first columns; a heavier rule marks
   where one parent's tasks end and the next begin (in the normal layout
   each Ongoing/Project with its tasks is a framed block of its own, with a
   gap between blocks; the Timeline beside it is framed the same way).
   Dependencies: "Blocked by" and
   "Blocks" lists of item keys with a search box to add more; hover a key for
   the item's title, status and description.
   An item blocked by anything still open has its Blocked box locked on. Two
   items cannot block each other, directly or through a chain. The Timeline
   draws lines from a blocker's end to the blocked item's start; the Matrix
   draws arrows between tasks. Attachments: **Attach…** (or drop files on
   the strip) stores files of any type with the item; a 📎 after the title
   shows how many. Clicking a file opens it in a new tab when the browser can
   show it (images, PDF, text, audio, video) and downloads it otherwise; × removes it.
5. Drag the ⠿ handle at the far right of a row to reorder: Ongoing/Project rows among themselves, tasks
   among any tasks. Dropping a task among another parent's tasks, or onto a
   parent row, moves it to that parent (in Flat a task only moves among its
   own parent's tasks). The ⇄ button on a task row moves it to another
   Ongoing or Project (it goes last there), through the same kind of
   search box as the dependencies. The **View** menu (the sliders at the end
   of the title bar) holds the layout, the width, History and the Sort, Columns and Colours
   menus (each a heading that opens its choices beneath it), so that the
   title bar's controls stay on one line on a smaller window. Its
   **Wide / Narrow / Columns** icons
   choose the table's width: Wide uses the whole window, Narrow caps the
   width on very wide screens (and slims the Owner and Assignee columns,
   so the titles get more of it), and Columns continues the table in a second
   (third, ...) column beside the first whenever the window has room for
   more than one, each with its own header and with every Ongoing/Project
   kept whole in one column (on a narrower window it is the same as Wide;
   hiding columns makes room for more). A dropdown beside the group (in the menu) then
   sets the number of columns: Auto (as many as fit comfortably) or 2 to
   6, for which the columns are squeezed to make room (down to about 60%
   of their width; past that, as many as fit). **Nested / Flat** next to
   it switches the layout (see Flat above).
   **Sort**: click a column header to sort by it (again for the other
   direction, a third time to remove it); Urgency and Importance start
   with the highest first, the other columns ascending. Headers clicked in
   sequence build a multi-column sort, numbered under the arrows. The Sort menu shows the
   columns in effect, flips or removes them, returns to **User-defined** (the
   drag order) and has **Blocked items last** and **Done / cancelled items
   last**, which sink those items whatever the sort (done/cancelled below
   blocked when both are on). While sorted, rows cannot be dragged. The **Columns**
   menu next to it hides or shows any column (the title always shows).
   Dependencies and attachments in the expanded row each have a small **+**
   (a search box that lists the items whose key or title contains what you
   type, any part of it, as you type; Enter or a click adds the highlighted
   one; or the file picker).
   The toolbar buttons are icons; hover one for what it does.
6. **Timeline** shows a Gantt chart beside the titles (zoom with the +/−
   buttons or Ctrl+wheel; Shift+wheel, Alt+wheel or drag to pan; a plain
   wheel scrolls the page; Today recentres). The date axis stays in view
   under the title bar while the page scrolls, level with the table header
   (which never moves). Drag
   a bar to move its dates or an end to resize; drag or click in a bar's
   faded tail to pin the missing date; click or drag on an empty row to
   create dates; hover a bar for × buttons that remove a date. A Project
   without a start or end of its own, and every Ongoing, gets that end from
   its tasks (earliest start, latest end): such an end is hatched with a
   dashed edge, the tooltip says "from its tasks", and on a Project
   clicking or dragging it pins a real date. The dropdown in the
   Timeline's corner colours the bars by assignee, owner, importance, urgency
   or importance × urgency (a blend: red = urgent and important, blue =
   important, amber = urgent, grey = neither), with a legend. Tooltips name
   a task's Ongoing or Project above its title. **Matrix**
   plots tasks by urgency (0 to 10) and importance (-1 to 10) and stays in
   view while the list scrolls; with the Dot size switch above the plot on
   **Effort**, dot size follows effort on a logarithmic scale from the
   smallest to the largest configured option (a legend shows the two
   sizes), and a task without an effort is a small hollow dashed dot; on
   **Same** every dot is alike; hover a point for its description; the
   Keys / Titles toggle labels points with the task key or its title. Done
   and cancelled tasks are drawn very faintly (full strength under the
   pointer); untick **Closed** above the plot to leave them out altogether.
   The numbers and names along the axes show the urgency and importance
   descriptions from Settings on mouseover.
   Settings has the first day of the week, the default status for new
   projects and tasks, the effort options (add any duration such as 1h 30m;
   an option still used by an open task cannot be removed, and done or
   cancelled tasks keep a removed one), the row tint colours for
   Ongoing, Project and Task rows, the end-date highlight colours and
   windows, a colour for each urgency and importance value (two ramps,
   with presets), and an optional description of what each of those values
   means (shown on mouseover in the table and on the Matrix axes).
   **Item colours**: the key of every Ongoing and Project is a chip with a
   type glyph (a loop for Ongoing, a flag for Project), so the type is
   always obvious; the chip is in the type colour from Settings, or, when
   you have the rows coloured by type (see the Colours menu below), in the
   item's own colour, so each row shows both. Task keys are plain. Beyond that, every Ongoing and Project can have a
   colour of its own.
   Expand the row and click the swatch in its Colour box for a palette, a
   custom colour, or back
   to the type colour; the colour is stored on the item, so everyone sees
   it. The **Colours** menu in the toolbar is your own choice of what shows:
   Ongoing/Project rows in their own colour (when set) or always the type
   colour from Settings, and task rows in the Task tint or in their
   Ongoing/Project's colour (then parent rows are tinted much more strongly
   than their tasks, so the two stay distinct). The Timeline's colour dropdown and a matching
   one above the Matrix have an **Ongoing / Project** mode that colours bars
   and points the same way.
7. Table, Timeline and Matrix show the same filtered items.
8. Deleting (the bin on a row, which asks first) hides an item (and its tasks) from the UI; the rows stay in the
   database and keys are never reused. Each item's status history is kept and
   available at `/api/items/{id}/history`.
9. **Ctrl+Z** (Cmd+Z) undoes the last change made in this browser session,
   up to 20 steps: edits, new items, deletions, moves, dependency changes
   and attachment uploads and removals. Inside a text field the browser's
   own undo applies.
10. **Your preferences**: you are whoever is logged in to Burrow (your
   name is at the far right of the title bar); there is no account to pick
   in Planner.
   The view, Flat, the table width, collapsed parents, sort, hidden columns, filters,
   History, Timeline and Matrix colouring, the Colours menu, the Matrix labels and
   dot size and the scratch pad layout are saved for you on the server, so they follow you to
   any browser, and so are your bookmarks (step 2).
11. **Live updates**: a change made in another browser (or from the Android
   app) shows up here within a moment, no refresh needed. A page waits
   while you are in the middle of an edit and catches up as soon as you
   finish it.
12. **Scratch pad**: the notepad button, the first of every page's controls
   in the title bar,
   slides out a panel with two plain-text panes, a **Shared** one that
   everyone sees and one of your own. They save as you type and other
   browsers' edits appear live (never over a pane you are typing in). Drag
   the panel's right edge to resize it and the bar between the panes to
   change their split; **Wrap** toggles line wrapping. Width, split, Wrap
   and open/closed are remembered with your preferences.

"Today" and all date highlighting use the browser's timezone, not the
server's. A project's status decides under which filter its tasks appear.

## Android app

> **2.0 for the app (1.2):** the server is reached through the portal
> (`https://burrow.example.com/planner`) with an API token as
> `Authorization: Bearer`; the API is otherwise the same, except that users
> can no longer be added, renamed, recoloured or deleted (405) and
> `GET /api/users` has `is_virtual`. See [API](#api).
>
> **App 1.3:** with the Burrow app on the phone (portal 0.6.0 or later)
> nothing is typed: "Connect with Burrow" in the app's Setup, and the phone
> is its user's session. The address and API token by hand still work.
>
> **2.1:** nothing the app decodes has changed. New and optional for it: the
> `history` preference, the bookmark routes and the `bookmarks` event kind.
> The web pages now leave done and cancelled items closed longer ago than
> `closed_days` out of every view unless `history` is "1" (the API still
> returns every item, `closed_at` included); the app does that only if it
> applies the same rule itself.
>
> **2.2:** nothing the app decodes has changed. New and optional for it: a
> bookmark's `pinned` (whether it is in the web pages' title bar).

A phone client lives in [android/](android/): Kotlin and Jetpack Compose,
built for GrapheneOS first, offline-tolerant, talking to the same API over the
LAN or a WireGuard tunnel. See [android/README.md](android/README.md) for the
design and [android/SETUP.md](android/SETUP.md) for the toolchain;
`make android`, `make android-test` and `make android-release` wrap the Gradle
build.

## Install on Debian 13

Planner runs behind [Burrow](https://github.com/lopezec007/burrow), the
portal: install that first, from its own checkout (its README says how). The
portal has the port, the certificate, the users and the database; Planner
is then one command:

```bash
git clone git@github.com:lopezec007/planner.git && cd planner
sudo deploy/install.sh                # builds with the local Go toolchain (Go 1.26+)
```

or, to build elsewhere and install a prebuilt binary:

```bash
make dist                             # -> dist/planner (static linux/amd64 binary)
sudo deploy/install.sh dist/planner
```

The script is idempotent (re-run it to upgrade) and:

1. stops if Burrow is not installed (it is built from the functions in
   `/usr/local/lib/burrow/install-lib.sh`). It installs no packages:
   PostgreSQL and its client tools came with Burrow;
2. creates a system user `planner`, and in Burrow's database (`burrow`) a
   role and a schema of the same name. The service connects over
   PostgreSQL's local socket by *peer authentication*: the OS user
   `planner` is let in as the database role `planner`, so there is no
   database password to keep anywhere;
3. on a machine that runs Planner 1.x, moves it behind Burrow, once (see
   [Upgrading from 1.x](#upgrading-from-1x));
4. installs `/usr/local/bin/planner`, `/etc/systemd/system/planner.service`
   and `/etc/planner/planner.env`, and registers Planner with the portal
   (`/etc/burrow/apps.d/planner.conf`, with its icon beside it), which
   puts it on the launcher and adds the portal's user to the group
   `planner`, so that the portal, and nothing else, can reach the socket;
5. starts the service, which creates or upgrades its tables itself, and
   prints the address. If the new binary does not start, the one from
   before is put back and started.

Planner is then at `https://<the portal>/planner/`. Everyone who can log in
at the portal can use it; the users are the portal's, added on its Users
page.

**Upgrading** is the same command from an updated checkout, or the button on
the portal's Updates page, which fetches this checkout's newest `v*` tag and
runs the installer from it. The configuration and the data are left alone.
A new version that changes the schema dumps it first (see
[Backup and restore](#backup-and-restore)).

**The Android app** (1.3 or later) connects through the Burrow app on the
phone: sign in there, then "Connect with Burrow" in Planner's Setup. Without
the Burrow app (or with app 1.2) it takes the address
`https://<the portal>/planner` and an API token: an admin makes one on the
portal's API tokens page, for the app `planner` (or, on the server:
`sudo -u burrow burrow token add -app planner -name phone`).

**Uninstalling.** `sudo deploy/uninstall.sh` stops and removes the service,
the unit and the binary and takes Planner off the launcher; it keeps the
data (the schema), `/etc/planner`, `/var/lib/planner` and the system user.
With `--purge` it also drops the schema and the database role and removes
those, after asking for the schema's name. Burrow's users stay, and so does
a Planner 1.x SQLite file in `/var/lib/planner` (it is left there, root's).

### Upgrading from 1.x

Planner 1.x was a server of its own: one SQLite file
(`/var/lib/planner/planner.db`), plain HTTP on a port (8080), a list of
names anyone could pick from. 2.0 keeps its data in Burrow's PostgreSQL
database and is reached through the portal, by people who have logged in
there.

**Before you start**

- Install Burrow and log in to it once (its first user is its admin). If you
  give its users the names they have in Planner, they are matched; the case
  of the letters does not matter.
- **Synchronise the Android app** against the old server, on every phone,
  and leave it alone until the upgrade is done. The app keeps the edits it
  has not sent yet for the server at the address it knows; entering the new
  address makes it start afresh, and those edits are dropped.

**The upgrade** is the installer of this version, on the machine that runs
1.x:

```bash
git pull && sudo deploy/install.sh
```

It finds the 1.x installation and moves it with
`deploy/migrate-to-burrow.sh`, in this order:

1. stops 1.x, and copies the SQLite file, with its write-ahead log, to
   `/var/lib/planner/backups/planner-pre-burrow-<UTC time>.db`. The file
   itself is never written to, moved or deleted;
2. creates Planner 2's tables (`planner migrate`, as the user `planner`) and
   imports the file (`planner import-sqlite`, as PostgreSQL's superuser, in
   one transaction; [From 1.x: the SQLite file](#from-1x-the-sqlite-file) has
   the rules). **Users** are matched to Burrow's by name; the ones Burrow
   lacks are added with their colour and *without a password*. If Burrow has
   no admin, its first user becomes one. It prints who became whom;
3. checks that what arrived is what the file has, and leaves a note beside
   the file (`planner.db.moved-to-burrow`);
4. replaces `/etc/planner/planner.env` (the old one is kept as
   `planner.env.pre-burrow`). Nothing is carried over: 1.x had the port and
   the file's path to set, and 2.0 has neither.

Then it installs and starts 2.0 as above. The 1.x binary is kept as
`/usr/local/bin/planner.pre-burrow`.

If the import fails (the message says why: for instance a user whose name
is longer than the 127 characters Burrow allows), the schema is emptied
again, nobody has been added to Burrow, **1.x is started again** and serves
as before; put right what the message names and run the installer again. If
something fails after the data is over, 1.x stays stopped, the last message
says so, and running the installer again carries on from there.

**Afterwards**

- Planner is at `https://<the portal>/planner/`. Nothing listens on port 8080
  any more: a firewall rule for it can go, and bookmarks need the new
  address.
- Everyone logs in at the portal. **Whoever was added without a password
  chooses one at their first login, and until then anyone who can reach the
  portal can choose it for them: have them log in soon.**
- Users are added, renamed, recoloured and deleted on the portal's Users
  page; Planner's Settings keeps their chip label and assignment key.
- On each phone: update the app to 1.2 or later, then enter the new address
  (`https://<the portal>/planner`) and an API token (above) in its Setup; or,
  with app 1.3 and the Burrow app, "Connect with Burrow" there.
- Once all is well, the SQLite file can go; the installer's output has the
  command. Until then it is the way back.

**A phone that was not synchronised** still has its unsent edits as long as
its address has not been changed. Go back to 1.x (below), let the phone
synchronise, and upgrade again with the file as it then is.

**The way back to 1.x.** The SQLite file is as it was at the moment of the
move; what was entered in 2.0 since is not in it.

```bash
sudo deploy/uninstall.sh                                  # 2.0 off; the data in Burrow's database is kept
sudo cp /etc/planner/planner.env.pre-burrow /etc/planner/planner.env
git checkout v1.8.0 && sudo deploy/install.sh             # 1.x's own installer; it serves the file again
```

**And forward again.** `sudo deploy/install.sh` from the 2.0 checkout. The
installer does not import a file twice: once the note
(`planner.db.moved-to-burrow`) is beside the file, the file is not looked at
again, and Planner 2 carries on with what Burrow's database has. What 1.x was
given after going back stays behind in the file. (Up to 2.1.2 the installer
stopped when the file had been written to after the move; any program that
opened the file could set that off, so it no longer checks.)

To import the file as it is now instead, first empty Planner's schema and
remove the note (what Planner 2 has in Burrow's database is deleted):

```bash
sudo -u postgres psql burrow -c 'DROP SCHEMA planner CASCADE' -c 'CREATE SCHEMA planner AUTHORIZATION planner'
sudo rm -f /var/lib/planner/planner.db.moved-to-burrow
```

then the installer. A second import matches everyone by name (they are
Burrow's users by now), so nobody is added twice and passwords are kept.
(A file without the note and a schema that holds items: there the installer
does stop, changes nothing, and names these two ways on.)

`deploy/rehearse.sh` (`make rehearse`) plays all of this through, as root in
a throwaway namespace: 1.8.0 installed and filled, a move that fails, the
move, every answer of 1.8 compared with 2.0's through the portal, the way
back and forward both ways, and the purge.

### Configuration

`/etc/planner/planner.env` (`KEY=VALUE` lines; root's, readable by the
service; never overwritten by the installer). After editing:
`sudo systemctl restart planner`. Everything has a default, and a normal
installation sets nothing.

| Variable | Default | |
|---|---|---|
| `PLANNER_ADDR` | `unix:/run/planner/planner.sock` | the socket the portal reaches Planner on. The path is also in the registry entry (`SOCKET=` in `/etc/burrow/apps.d/planner.conf`): change both or neither |
| `PLANNER_DATABASE_URL` | `postgres:///burrow?host=/var/run/postgresql` | Burrow's database, over the local socket, as the role `planner` |
| `PLANNER_SCHEMA` | `planner` | the schema with Planner's tables |
| `PLANNER_BACKUP_DIR` | `/var/lib/planner/backups` | where the schema is dumped before a migration; `off` migrates without a dump. Another directory also needs a `ReadWritePaths=` line in the unit |
| `PLANNER_DEV_USER` | | development only: never set it on a server |

The port, the certificate and the users are the portal's
(`/etc/burrow/burrow.env`). Planner's place on the launcher is its registry
entry, `/etc/burrow/apps.d/planner.conf`, which the installer writes:
`ORDER=20`, and `TOKEN_PATHS="/api/"`, which is what lets an API token (the
Android app) use Planner's API. Logs: `journalctl -u planner -f`.

### Security

Planner has no HTTPS, no login and no sessions of its own: the portal does
them, for every app behind it, and its README's Security section is where
they are described (the certificate, passwords and how they are stored,
the session cookie, the refusal of cross-site requests, admins, API
tokens). What is Planner's own:

- **It listens on a unix socket only**, `/run/planner/planner.sock`, in a
  directory only the user and group `planner` can enter. The portal's user
  (`burrow`) is a member of that group; nothing else on the machine can
  connect. The portal tells Planner who is asking, and Planner believes
  it, which is sound only because nothing else can reach the socket. Do not
  give Planner a TCP address on a server (`PLANNER_ADDR`), and never set
  `PLANNER_DEV_USER` on one.
- **No permissions**: everyone who can log in at the portal can read and
  change everything in Planner, attachments included. Only a user's own
  preferences and scratch pad are theirs alone.
- **API tokens open the whole API** (`/planner/api/`), and nothing else: not
  the pages, not the portal's own API. A token stands for a program, not a
  person: with one, any user's preferences and scratch pad can be read and
  written, and changes carry no user. Whoever holds a token can read and
  change everything in Planner; an admin makes and deletes them on the
  portal's API tokens page, and deleting one shuts its holder out at once.
- **Users added by the move from 1.x have no password** until they first
  log in: see [Upgrading from 1.x](#upgrading-from-1x).
- Attachments are anyone's uploads, served from the portal's own origin:
  they go out with `X-Content-Type-Options: nosniff`, as downloads unless
  the browser can show the type, and the types that could run script
  (HTML, SVG and the like) under `Content-Security-Policy: sandbox`.
  Descriptions are Markdown rendered through a sanitiser.
- Data is not encrypted by Planner at rest; it relies on the encrypted disk
  underneath PostgreSQL. It makes no outbound connections. The systemd unit
  runs the service as an unprivileged user under a tight sandbox (read-only
  file system apart from its state and runtime directories, private `/tmp`,
  no capabilities, no listening port).

### Backup and restore

All state is in PostgreSQL, attachments included: Planner's tables are the
schema `planner` of the database `burrow`. They refer to the portal's users
(schema `core`), so the dump to keep is the one of the whole database, which
covers the portal and every app behind it (Burrow's README):

```bash
sudo -u postgres pg_dump -Fc burrow > burrow-$(date +%F).dump
```

Planner's part can be dumped and put back by itself, into the installation
it came from (the users it refers to must still be there):

```bash
sudo -u postgres pg_dump -Fc -n planner burrow > planner-$(date +%F).dump
sudo systemctl stop planner
sudo -u postgres psql burrow -c 'DROP SCHEMA planner CASCADE'
sudo -u postgres pg_restore -d burrow planner-2026-12-01.dump
sudo systemctl start planner
```

**Before a migration.** When a new version of Planner starts on a schema
that is behind, it first dumps the schema with `pg_dump` to
`planner-pre-migration-<UTC time>-v<old schema version>.dump` in
`PLANNER_BACKUP_DIR`, and only then migrates. The newest five such dumps are
kept. If the dump cannot be made (no `pg_dump`, the directory is not
writable, the disk is full) the schema is left untouched and the service
stops with the reason in its log; `PLANNER_BACKUP_DIR=off` is the way to
migrate anyway. To go back to the old version, restore the dump as above
and install the old binary (the installer keeps the one from before as
`/usr/local/bin/planner.prev`). The directory is readable by the service
user only.

**From 1.x.** `/var/lib/planner/backups/planner-pre-burrow-<UTC time>.db`
(with a `-wal` file beside it, which belongs to it) is the SQLite file as it
was when it was moved; the file itself is still at
`/var/lib/planner/planner.db`. Neither is used by 2.0, and both hold every
attachment: delete them once the move has proved itself.

## Development

Layout:

    main.go               flags, the two subcommands, the HTTP server; embeds static/
    internal/db           the schema: migrations/, and the pool, migrator and backup over Burrow's db package
    internal/store        PostgreSQL persistence (pgx), validation, soft delete, status history
    internal/api          JSON API handlers (see package doc for conventions), who is asking (me.go),
                          the event stream, the scratch pad
    internal/importer     `planner import-sqlite`
    internal/legacy       Planner 1.8's SQLite store, as it was: the importer opens 1.x files with it
    internal/testdb       a migrated, empty schema pair per test
    cmd/devtool           reset a scratch database (schemas core and planner), add users to it
    static/               Frontend: vanilla ES modules, no build step
      js/app.js           the startApp() call (Burrow's shared shell: title bar, routes, user menu),
                          old routes, the edit guard, Ctrl+Z
      js/core.js          what the pages share: reload and re-render, colours from Settings
      js/pages/items.js   the Table, Timeline and Matrix pages: toolbar and rendering
      js/pages/settings.js  the Settings page
      js/realtime.js      server-sent events: reloads the page when another client changes something
      js/scratch.js       the scratch pad panel (the shared pane and the user's own)
      js/prefs.js         the user's preferences, kept on the server
      js/bookmarks.js     bookmarked views: the Bookmarks menu, saving, applying and pinning them, #/view/<id>
      js/sort.js          column sort: comparator, header-click rule, Sort menu
      js/columns.js       column definitions, widths, hidden columns and the Columns menu
      js/icons.js         inline SVG icons for the toolbar
      js/tooltip.js       the item tooltip shared by the Matrix and the dependency chips
      js/colors.js        colour-coding: bar/point modes, Ongoing/Project colours, the Colours menu
      js/swatch.js        the colour swatch and palette popover (the Colour box of an expanded Ongoing/Project)
      js/state.js         client cache + local-timezone date helpers
      js/filters.js       grouping of items, the filters a user starts with (and the old filter addresses'), the retention rule
                          (closed items older than closed_days, unless History)
      js/table.js         hierarchical table renderer, drag reordering, expanded rows
      js/cells.js         inline-editable cells, new-row draft, dependency and attachment panels
      js/timeline.js      Timeline (Gantt) view
      js/matrix.js        Matrix (scatter) view
      js/settings.js      the Settings sections (week start, default status, closed-item window, row colours)
      js/users.js         Users section of Settings: the portal's users, chip label and key
      js/search.js        search box, the Filters panel (with the Ongoing / Project picker) and Clear
      css/app.css         Planner's own tokens and the item table, over Burrow's tokens.css and base.css;
                          one css file per feature module
    scripts/seed.sh       sample data, through the API of a running instance or (--db) into a database
    deploy/               systemd unit, env example, install/uninstall scripts
    e2e/                  Playwright browser tests (seeded fresh per run)

The binary also serves Burrow's shared front end (its `ui` package) under
`_ui/`, beside `static/`.

Commands:

    make test     # go vet + tests; the database tests need PLANNER_TEST_DATABASE_URL and skip without it
    make e2e      # browser tests; needs PLANNER_E2E_DATABASE_URL (first run: npm install + npx playwright install)
    make demo     # wipe the dev database (DEV_DB) and fill it with users and made-up work
    make run      # dev server on 127.0.0.1:8080 as DEV_USER, UI from static/
    make dist     # static linux/amd64 binary in dist/ (CGO_ENABLED=0)
    make install  # install behind Burrow on this host (root; see Install on Debian 13)
    make rehearse # the move from 1.8 and everything else deploy/ does, as root in a throwaway namespace (needs ../burrow)

The tests want a database they may create schemas in; each test works in a
throwaway pair of them (Planner's and a stand-in for the portal's), so they
run in parallel and leave nothing behind:

    createdb planner_test
    PLANNER_TEST_DATABASE_URL='postgres:///planner_test?host=/var/run/postgresql' make test

`internal/legacy` keeps 1.8's own tests, SQLite migrations included, which
need no database.

The browser tests want a database of their own, which every run wipes (its
name must end in `_e2e`), and `psql` on the PATH (a few tests add or rename a
user where the portal would, in `core`):

    createdb planner_e2e
    PLANNER_E2E_DATABASE_URL='postgres:///planner_e2e?host=/var/run/postgresql' make e2e

`e2e/playwright.config.js` builds the binary and starts it twice on that
database, as Evan (whom the tests' pages are) and as Sam (`become(page,
'Sam')` in `e2e/fixtures.js` hands a page to the second), with a stand-in for
the portal that mounts the first under `/planner/` (`prefix.spec.js`). Every
spec runs in Chromium and again in Firefox; `npx playwright test
--project=firefox` (in `e2e/`) runs one browser alone.

A scratch database for anything else (the name must end in `_dev`, `_test`
or `_e2e`; devtool refuses others):

    go run ./cmd/devtool reset URL                   # drop everything; schemas core and planner, migrated
    go run ./cmd/devtool users URL Evan Sam Alex     # add users to Core (the first becomes the admin)
    scripts/seed.sh --db URL ./planner               # the made-up work, given to Evan, Sam and Alex

## API

All JSON; errors are `{"error": "message"}`. Every route but
`GET /api/version` needs an identity, which the portal supplies: a logged-in
browser's session (a user; a phone signed in with the Burrow app counts as
one, which is how the Android app gets in since 1.3), or an API token issued
in the portal for Planner (no user: the Android app set up by hand, on the
whole API). Without
one the answer is 401 `{"error": "not logged in"}`. Under the portal the paths
below are under `/planner/`.

    GET    /api/version               {version, date, build}; needs no identity
    GET    /api/me                    {"user": {id, name, color, is_admin}}: the logged-in user (color is the
                                      portal's, null when there is none); 401 for a token
    GET    /api/users                 [{id, name, color, short, hotkey, created_at, is_virtual}]: every user of the
                                      portal; color is never null (the portal's, else one from Planner's palette
                                      by id); is_virtual: someone work can be given to who cannot log in
    PATCH  /api/users/{id}  {short?, hotkey?}  (hotkey: one letter, "" for none; 400 when another user has it)
    POST   /api/users, DELETE /api/users/{id}, PATCH with name or color:
                                      405 {"error": "users are managed in Burrow"}
    GET    /api/users/{id}/prefs      PATCH /api/users/{id}/prefs {key: value}
                                      (view, narrow, multicol, multicol_count, flat, collapsed, sort, blocked_last, bar_color,
                                       hidden_cols, closed_last, parent_colors, task_colors, point_color, filters,
                                       matrix_labels, matrix_size, matrix_hide_closed, history, scratch_open, scratch_width,
                                       scratch_split, scratch_wrap); history: "1" shows done and cancelled items
                                       closed longer ago than closed_days, "0" (the default) leaves them out
    GET    /api/users/{id}/scratch    PUT /api/users/{id}/scratch {text}   the user's scratch pad {text, updated_at}
    GET    /api/users/{id}/bookmarks  [{id, name, view, pinned, sort_order, created_at, updated_at}] in the user's order
    POST   /api/users/{id}/bookmarks {name, view}   201; view: {key: value} of the preference keys view, flat,
                                      narrow, multicol, multicol_count, sort, blocked_last, closed_last, hidden_cols,
                                      filters, history, bar_color, point_color, matrix_labels, matrix_size,
                                      matrix_hide_closed (each validated as PATCH .../prefs does) and search (text,
                                      200 characters at most); name 1-60 characters, unique per user whatever the
                                      case (400); at most 50 bookmarks a user (400); a new one is not pinned
    PATCH  /api/users/{id}/bookmarks/{bid} {name?, view?, pinned?}   rename, replace the view, and/or pin it to
                                      the title bar (true) or unpin it (false)
    DELETE /api/users/{id}/bookmarks/{bid}                   204
    PUT    /api/users/{id}/bookmarks/order {ids: [...]}      every one of the user's bookmarks, in the new order
                                      prefs, scratch and bookmarks: a session may use only its own id (403); a
                                      token any; another user's bookmark id is a 404
    GET    /api/scratch               PUT /api/scratch {text}              the shared scratch pad (1 MiB cap)
    GET    /api/events                server-sent events: {"kind": items|users|settings|scratch|bookmarks, "scope"?,
                                      "client", "rev"} after every change (bookmarks: scope "user:<id>"); "client" echoes the X-Planner-Client
                                      header of the request that made it, so a page can ignore its own changes.
                                      (Changes made to users in the portal come with no event.)
    GET    /api/items                 all live items, ordered by parent then sort_order
    POST   /api/items {type, title, parent_id?, ...}
    GET    /api/items/{id}            PATCH /api/items/{id}  partial; null clears
    DELETE /api/items/{id}            soft delete (cascades to tasks)
    GET    /api/items/{id}/history    status changes, oldest first
    POST   /api/items/{id}/restore    undo a soft delete (and its cascaded tasks)
    GET    /api/items/{id}/attachments           metadata of the item's files
    POST   /api/items/{id}/attachments           multipart/form-data, "file" parts (64 MiB each)
    GET    /api/attachments/{id}[?download=1]    the bytes (inline if the browser can show the type)
    DELETE /api/attachments/{id}                 soft delete; POST /api/attachments/{id}/restore undoes it
    PUT    /api/order {ids: [...]}    reorder siblings
    POST   /api/dependencies {blocker_id, blocked_id}   400 on self/ongoing/cycle
    DELETE /api/dependencies/{blocker}/{blocked}
    GET    /api/settings              PATCH /api/settings {key: value}  (week_start, default_status, effort_options,
                                      closed_days: 0-365, how long done and cancelled items stay in view (every
                                      view, unless the user's history pref is on; also the starting filters' window),
                                      color_*, urgency_descriptions and importance_descriptions: JSON objects
                                      {"<value>": "text"}, ...; removing an effort option an open task uses is a 400)

Item JSON fields: id, type (ongoing|project|task), key, num, parent_id, title,
description, owner_id, assignee_id, status (idea, backlog, todo, in-progress,
validating, done or cancelled; null on an Ongoing), start_date,
start_firm, end_date, end_firm, urgency (0-10), importance (-1 to 10),
effort (minutes, one of the effort_options, or null; tasks only), blocked, color (an
Ongoing's or Project's own "#rrggbb", or "" for the type colour), sort_order,
created_at, updated_at, closed_at (set while status is done/cancelled),
blocked_by and blocks (ids of live projects/tasks), attachments (metadata:
id, name, content_type, size, created_at). Attachment bytes are stored in the
database, so a dump of the schema has everything.

Against 1.8 the JSON is the same field for field (the Android app's models
decode both), with the changes to the users' routes above and these, which
PostgreSQL's types bring: time stamps are whole seconds
(`2026-12-01T18:30:00Z`), a title has at most 255 characters, and text may
not contain NUL characters (400).
