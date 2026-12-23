# Changelog

What each release of the web app changed and fixed, newest first (the
Android app's releases are the `android-v*` tags). Burrow's Updates page
shows these entries when a release is installed, so every release adds its
own: a `## X.Y.Z (date)` line, then `### Changed` and `### Fixed` with one
plain line per bullet.

## 2.5.0 (2026-12-22)

### Changed
- Sort, Columns and Colours are in the View menu at the end of the title bar, each a heading that opens its choices beneath it.
- The New button is a plus sign; its name is in the tooltip.
- The title bar's controls fit on one line with the views on a window about 1120 pixels wide or more.

## 2.4.0 (2026-12-22)

### Changed
- An item in Backlog with a start date moves to To-Do by itself on that date (the server's date). One put back into Backlog on or after its start date stays there until the date is moved to a later day.
- Nested, Flat, Wide, Narrow, Columns, the number of columns and History are in one View menu at the end of the title bar, so the title bar's controls fit on one line with the views on a window about 1260 pixels wide or more (it was about 1440), which leaves room for a few pinned bookmarks on a smaller screen.

## 2.3.0 (2026-12-16)

### Changed
- The title bar is Burrow 0.7's: it stays in place while the page scrolls, and its controls fit on one line with the views on a window about 1440 pixels wide or more.
- Table, Timeline and Matrix in the title bar are icons; their names are in the tooltips.
- New Ongoing (+N) and New Project (+P) are one New button with a menu.
- The Active, Backlog and Ideas buttons are gone: save a bookmark for each set of filters you go back to. The Filters panel and Clear work as before.
- Filters can narrow the view to the Ongoing and Project rows you tick, any number of them, and their tasks.
- "N items match" is beside the effort total.
- The table's columns give up their spare room on a smaller window before the table grows wider than the window.

### Fixed
- On a smaller screen (a 14-inch laptop at 2880x1800 and 200% scaling) the table could run past the right edge of the window and lose its right border; it now fits, and a table that cannot fit scrolls to its border with the page's margin after it.
- The ✓ of a new row saves it at the first click when the cursor is in the description (or another field of the row); it used to take two.

## 2.2.0 (2026-12-03)

### Changed
- A bookmark can be pinned to the title bar, to the right of the Bookmarks button, where one click opens it.

## 2.1.3 (2026-12-03)

### Fixed
- An upgrade no longer stops because the old Planner 1.x database file was opened or written to after its data moved into Burrow; that file is not looked at again.

## 2.1.2 (2026-12-03)

### Fixed
- With the Narrow width, the Owner and Assignee columns are slimmer and the Title (in Flat, Task) column takes the room.
- With the Narrow width in Flat, the table keeps to the capped width instead of running a little past it.

## 2.1.1 (2026-12-02)

### Fixed
- Checkboxes show a ring when reached with the keyboard.

## 2.1.0 (2026-12-02)

### Changed
- Importance and Urgency cells open a list of every value with its description; typing a digit still sets the value at once.
- Views can be bookmarked: the view, filters, search, layout, sort, columns and History switch are saved under a name, per user.
- A History button shows done and cancelled items from before the retention window; it is off by default.

### Fixed
- Done and cancelled items older than the retention window are now left out of every view, also when no filter is on.
- The header row of a table no longer loses its top border at some zoom levels and display scalings.

## 2.0.0 (2026-12-01)

### Changed
- Planner runs behind the Burrow portal, on PostgreSQL: its users and logins are Burrow's, and `planner import-sqlite` brings the old data over.
- The API accepts Burrow's API tokens (the Android app from 1.2.0 uses one).

## 1.8.0 (2026-11-24)

### Changed
- Users have hotkeys, and the window of days a closed item stays in view can be set.

### Fixed
- An open editor survives switching to another window and back.

## 1.7.1 (2026-11-06)

### Fixed
- A fixed number of table columns squeezes the columns to fit.

## 1.7.0 (2026-11-06)

### Changed
- A Validating status, descriptions for the importance and urgency values, a multi-column table and a search in the dependency picker.
