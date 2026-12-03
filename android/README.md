# Planner for Android

A phone client for the planner server in the parent directory. Kotlin and
Jetpack Compose, portrait only, Android 16+ (API 36), built for GrapheneOS
first: no Google Play Services, no third-party services of any kind.

## Build

Requires a JDK (21) and the Android SDK (`ANDROID_HOME`, with
`platforms;android-36` and `build-tools;36.0.0`). Gradle itself is fetched by
the wrapper.

    cd android
    ./gradlew assembleDebug            # app/build/outputs/apk/debug/app-debug.apk
    ./gradlew test                     # JVM unit tests (sync, filters, sort, dates, scratch pads, schema migration)
    ./gradlew connectedAndroidTest     # instrumented tests on a device/emulator
    ./gradlew installDebug             # onto the device on adb

Release builds are signed with the key named in `android/keystore.properties`
(gitignored; see `keystore.properties.example`) and published as APKs on
GitHub releases, which Obtainium installs and updates from. Without that file
`assembleRelease` produces an unsigned APK.

Use a release build on the phone you actually use: the debug build runs
Compose with its runtime checks and without R8 (`isMinifyEnabled` and
resource shrinking are on for release only), which makes list scrolling and
the Timeline noticeably heavier than the release APK on the same device.

## Design

### Server contract

The app is a second client of the same JSON API the web UI uses (see
"API summary" in the top-level README), including the scratch pads
(`/api/scratch`, `/api/users/{id}/scratch`), the `default_status` setting,
the task `effort` field (minutes, one of the `effort_options` setting's
values, null to clear), importance from -1 to 10, the `validating` status,
the `urgency_descriptions` / `importance_descriptions` settings and the
`closed_days` setting (how long the Active template keeps closed items).
A user's `hotkey` is a web-UI matter and is ignored here. Nothing in the API is
specific to a client; the only things that live on the phone are its own
view preferences and the offline queue.

Since Planner 2.0 the server is behind the Burrow portal, and since 1.2 this
app speaks to it there. Since 1.3 the Burrow app on the phone can say where
that is and who is asking (next section); typing it in is still there:

- **Address.** The server address has a path: `https://burrow.example.com/planner`
  (with the port when the portal is not on 443). Every request is that base
  plus `api/...`.
- **Token.** There is no browser session on a phone. The portal lets a
  request through when it carries `Authorization: Bearer <token>`. The app
  adds that header to every request it makes (`BearerAuth` in
  `PlannerApi.kt`); with no token it adds none, which is what a Planner 1.x
  server on the LAN expects. The token is kept in the app's DataStore (not
  backed up: `allowBackup` is off), is never logged, and Settings only says
  whether there is one. Which token it is depends on how the app was set up:
  - *Connect with Burrow*: the one the Burrow app gives, which is the phone
    user's own. The portal takes the requests as that user's session.
  - *By hand*: one an admin made on Burrow's **API tokens** page for the app
    `planner`. Such a token is for the app, not for a person: the phone
    goes on choosing its account from `/api/users`.
- **Users are Burrow's.** `GET /api/users` lists them (with an `is_virtual`
  flag the app ignores). Adding, renaming, recolouring and deleting users is
  done on Burrow's Users page; the server answers 405 to the old requests,
  and the app no longer makes them. The one thing about a user that is
  Planner's own, the chip label (`short`), can still be changed from the
  phone (`PATCH /api/users/{id}` with `short` only).

### Connecting through the Burrow app

The Burrow app (`burrow/android`; no Google services either) holds the
phone's sign-in to the portal and gives each app it has been told to let in
a token of its own. Planner asks it through
`io.github.lopezec007.burrow.client.BurrowAuth`, which is **a copy** of
`burrow/android/client/src/main/java/io/github/lopezec007/burrow/client/BurrowAuth.kt`
(one file, same package, nothing but the platform; take it over again when
Burrow's contract changes), and the manifest's `<queries>` names Burrow's two
packages so the app can see it. Everything Planner does with it is in
`burrow/BurrowLink.kt`:

- **Setup, "Connect with Burrow".** Burrow is asked for the session
  (`session()`, off the main thread). When nobody is signed in there, or
  Planner has not been let in yet, Burrow's own screen is opened for it
  (started for a result: that is how Burrow knows which app asks); after
  the user's Allow the answer has the planner's address behind the portal,
  the token and the user, and those are stored as the server address, the
  token and the account, with a mark that they are Burrow's (`via_burrow`).
  Without the Burrow app the screen says so; by hand is one tap further.
- **The account is Burrow's user.** The portal presents these requests as
  that user's session, and the server lets a session at its own user's
  preferences and scratch pad only (403 for anyone else's). So there is no
  choosing another account in this mode: Settings shows who it is and says
  that being someone else means signing in as them in Burrow.
- **Staying connected.** The app asks Burrow again when it starts, when it
  comes to the front, and when Burrow says its account changed (a content
  observer); another token, user or address is taken over at once, another
  address also dropping the local copy as in Setup. When the server answers
  401, Burrow is told once (`invalidate(token)`) and the request is tried
  once more with what it gives (`RenewOn401`, OkHttp's authenticator, so it
  holds for every request, also those of a background sync: asking Burrow
  starts its process when it is not running).
- **When Burrow gives no token.** Signed out there (or by the portal:
  Account, Phones, in the browser), or Planner's access taken back in
  Burrow: the token held is dropped and no longer sent, the sync status
  says "Burrow has signed this phone out: open Burrow and sign in" (or
  "Burrow no longer lets Planner in: connect with Burrow again"), and
  Settings has the button for it. The address, the account, the local copy
  and the queue stay; once Burrow gives a token again the next sync goes
  through, with nothing set up anew. When Burrow merely cannot reach the
  portal, nothing changes and what is stored goes on being used.

`BurrowLinkTest` covers this with a stand-in for the Burrow app
(`BurrowGate`) and a MockWebServer for the planner.

### Network policy

The app talks to exactly one host, the server address entered at setup or
given by the Burrow app, and to nothing else (asking the Burrow app is a
call on the phone, not on the network). There is no analytics, crash reporting, push, update check
or image fetching from the description's Markdown. Every request goes through
`PlannerApi`, which is built on the base URL and the token. Behind
Burrow that is HTTPS with a certificate from a public authority (the system's
trust anchors only; user-installed certificates are not trusted, so the
portal's self-signed certificate will not do: give it a Let's Encrypt one).
The network security config still permits cleartext HTTP, because a Planner
1.x server speaks plain HTTP (over the LAN or through the user's WireGuard
tunnel); that permission is only ever used for the one host entered. An
address typed without `http://` or `https://` is taken as https when there
is a token to send, so a token does not go out in the clear unless
`http://` was typed on purpose (Setup says so when it was).

Before pushing queued changes the sync engine probes `GET /api/version` with
a short timeout. If the server is not reachable (no network, or the tunnel is
down) nothing else is sent and the queue waits. WorkManager retries when
connectivity changes. The same holds when the server can be reached but will
not let the app in: a 401 (the token is wrong, missing or was deleted) shows
as "the server refused the API token" in Setup and in the sync status (set
up through Burrow, the token is first renewed there, and what shows is what
Burrow said: see above), and a
502 to 504 from the portal means the planner behind it is down. Neither is
the fault of a queued change, so nothing is sent further, nothing is dropped
and nothing counts as a failed try; the queue goes once it is put right.

### Offline tolerance

Local data lives in Room (`data/db`). The app reads only from Room; the
network never blocks a screen.

- **Pull**: `GET /api/users`, `/api/items`, `/api/settings` are fetched
  together and replace the local tables in one transaction, then the scratch
  pads shown so far (always the shared one) are fetched into the `scratch`
  table. The dataset is small (one household), so there is no delta
  protocol.
- **Push**: every change is applied to Room at once (optimistically) and
  appended to the `pending_ops` table. `SyncEngine.sync()` replays the queue
  in order, then pulls. A network failure stops the replay and keeps the rest
  of the queue; a 4xx answer drops that one op (it is recorded in `sync_log`
  and shown in Settings) and the following pull reconciles the local state.
  A 401 is the exception (see "Network policy"): it stops the replay and
  keeps everything.
  While the queue is non-empty no pull happens, so unsynced local edits are
  never overwritten.
- **Conflicts**: last writer wins per field, as in the web UI (PATCH bodies
  carry only the changed fields).
- **Creating offline**: a new item gets a negative local id and the key
  "…" until the server answers the queued create; then the row and every
  queued op that mentions the temporary id are rewritten with the real id.
  Until it is synced, an item cannot be given dependencies or reordered (the
  controls are disabled with an explanation). Tasks under an unsynced parent
  are fine: the parent's create is earlier in the queue.
- **Attachments**: metadata comes with the items; bytes are fetched on tap
  into the cache directory and opened with the system viewer. Uploads
  (file picker, photo picker, camera) are copied into `filesDir/outbox` and
  queued like any other op.
- **Scratch pads**: the `scratch` table caches each pad's text by scope
  (`global`, `user:<id>`), so the Scratch screen shows it at once. An edit
  is written to the cache about a second after typing stops (and on blur or
  leaving the screen) and queued as one `put_scratch` op carrying the whole
  text; a later edit of the same pad replaces that op's text instead of
  adding an entry, so typing never grows the queue. An op whose text was
  replaced while it was in flight is sent again. A pad is refreshed from
  the server when the screen opens, on its Refresh action and by every pull;
  the server's text replaces the cache unless an edit of that pad is still
  queued, and it replaces the field only while the field is neither focused
  nor holds unsaved typing (then it waits for the blur, and a local edit
  made meanwhile wins, as the server's last-writer-wins would have it).
- **A queue from 1.1**: it may still hold "create user", "delete user" or a
  rename or recolouring. These are never sent: they are removed and noted in
  the sync log ("users are managed in Burrow now"). A user that was made up
  offline goes from the phone, and items that named it as owner or assignee
  are created or edited without one rather than refused whole; a chip label
  in such an edit still goes.
- **Schema changes**: `PlannerDatabase` carries a migration per version
  (`MIGRATION_1_2` added `scratch`, `MIGRATION_2_3` the `effort` column on
  items), tested in `PlannerDatabaseTest` against the exported schema in
  `app/schemas`; the destructive fallback only applies to a version without
  one.

### Screens

- **Setup**: "Connect with Burrow" first (the Burrow app gives the address,
  the token and the account), and under "Set the server up by hand
  instead": server address (`https://host/planner` behind Burrow; for a 1.x
  server host:port, http:// assumed), the API token (blank for a server that
  asks for none) and the account (one of the server's users; prefs such as
  "me" default from it). Settings leads back here to change any of it or to
  switch from one way to the other. A changed address drops the local copy
  and the queue (it is another server); a changed token alone does not, nor
  does moving between by hand and Burrow at the same address.
- **List**: the Active / Backlog / Ideas templates, search, and the filter
  sheet, with the same semantics as `static/js/search.js` (an item matches
  on its own fields; a parent shows when it or a task matches; Active hides
  parents without matching tasks, and keeps closed items for the planner's
  `closed_days`, following the setting when it changes: see `recentAuto` in
  `Filters.kt`). Owner and Assignee are multi-select
  chips: any chosen user, or "No owner" / "Unassigned", matches, and no
  choice means any. **Sort** is the chip at the right of the template row
  (tinted while a sort is in effect, with the number of sort columns): its
  sheet has a chip per column that follows the web's header-click rule (tap
  to sort by it, again to reverse, once more to remove; Importance and
  Urgency start descending), so the order of tapping is the multi-column
  order, numbered on the chips; "User-defined" returns to the order kept
  by the server, and two switches sink blocked items and done / cancelled
  items whatever the sort. Nested sorts the parents among themselves and
  the tasks within each parent; Flat sorts every task together and also
  offers the Ongoing / Project column. The sort is a phone preference
  (`data/model/Sort.kt`, a port of `static/js/sort.js`, stored in the web's
  JSON shape); it orders the Timeline's rows too, and changing it takes
  the list back to its top. The Nested/Flat toggle is in the top bar (tinted while
  Flat; also governs the Timeline, hidden on the Matrix), not in the filter
  sheet. Nested: each parent and its tasks is one rounded, outlined card,
  the parent row its tinted header (a collapsed parent is a single-row
  card); Flat is a plain list of tasks with the parent named on each row.
  Row chips: status, assignee, importance and urgency per the server's
  colour ramps, the task's effort ("1h 30m"), end date (orange within 7
  days, red today/overdue); blocked rows are dimmed; closed rows carry no
  highlighting. A parent row shows the effort of its open tasks shown
  under it ("3h", or "3h · 5h with closed" when Done/Cancelled tasks add
  to it), and a strip above the list gives the task count and the same
  sums over every visible task.
- **New item**: title, then the fields with the web UI's defaults: the
  status is the server's `default_status` setting when the status filter is
  empty or includes it, else one the filter shows (so the new row is not
  hidden at once); the owner is the account; a task's effort is "None"
  until picked.
- **Detail**: every field editable in place (no edit mode): title, status,
  owner, assignee, dates with firm toggles, importance (-1 to 10) and
  urgency (0-10), each with the planner's description of the chosen value
  beneath its slider when Settings on the web gives it one, effort (a menu of the planner's options plus None; a value
  that is no longer an option is still listed so it can be kept or
  changed), blocked, description (Markdown preview, tap to edit),
  dependencies (blocked by / blocks), attachments, status history. Delete
  with undo via the snackbar (the restore endpoint).
- **Timeline**: full-screen Gantt. Rows are the visible items in list
  order, with the title drawn in the row; a two-tier date axis; pinch to
  zoom, drag to pan, long-press and drag a bar to move it, drag an end to
  resize. Bar edges follow the spec (firm: hard, approximate: soft, missing:
  long fade). Colour modes as in the web UI.
- **Matrix**: full-screen urgency × importance scatter of the visible
  tasks, Eisenhower orientation (the importance axis runs -1 to 10, so it
  has one more row than urgency), deterministic jitter, dependency arrows;
  with the Dot size toggle above the plot (a preference, like the web UI's)
  on Effort a dot's radius grows with the task's effort (log2 of effort over
  15 minutes: 3dp at 15m to 15dp at 64h; 5dp without one), on Same every dot
  is 6dp; the jitter spacing and hit radius follow the dot size. Done and
  Cancelled tasks are very faint outlines, and the "Closed" chip beside the
  colour picker (a phone preference) leaves them out altogether. Tap a point for its card (its
  underlined title, like the Open button, opens the task), drag a point to
  change its values.
- **Scratch**: from the toolbar's note icon. Two tabs, "Shared" and the
  account's name (a note instead when there is no account), each a
  monospaced text field filling the screen; Wrap in the top bar folds long
  lines or lets them scroll sideways (a phone preference). The status line
  says whether the text is being edited, saved on the phone and waiting for
  the server, or when the server last took it. Refresh pushes the queue and
  fetches both pads. See "Offline tolerance" for the saving rules.
- **Settings**: server (how the app is connected: "Through Burrow, as
  Alex" with the address, or "Set up by hand" with whether there is a
  token; Change… opens Setup) and account (a picker when set up by hand,
  Burrow's user otherwise), sync status and errors, notification
  time and look-ahead window, the users (listed; tap one to change its chip
  label, everything else about users is done in Burrow), planner
  settings shared with the web UI (week start, default status for new
  items, how long closed items stay in the Active view, colours, the effort options: a chip per option, tapped to remove
  it, and Add for a new one in minutes), about. Removing an effort option
  that an open task uses is refused on the phone with the server's
  wording ("effort option 15m is used by T-1"), and should the server
  refuse a settings change anyway, its message shows as a snackbar on
  this screen as well as in the sync log.

### List performance

The list is a `LazyColumn` with one item per row (parent header or task),
keyed by item id and typed `parent` / `task`, rather than one item per card:
a big group then composes a row at a time as it scrolls in, and rows are
reused by type. The card is drawn per row (`cardShape` / `cardEdge` in
`ItemList`): the first and last rows carry the rounded corners (the only
rows that need a clip), every row draws its share of the outline. The row
builder (`buildRows`) resolves everything a row shows (assignee, blocked
state, parent colour, effort sums) once per snapshot change, and the model
classes are `@Immutable`, so a row whose item did not change is skipped
when a new snapshot arrives. The chips draw their rounded background with
`background(colour, shape)` instead of `clip(shape)` (a clip is a graphics
layer, and a row has several chips), and only a blocked row pays for an
alpha layer. Date formatters are built once. See also the note under
"Build" on debug versus release builds.

### Due-date notifications

A daily WorkManager job (`notify/DueWorker`) at the configured time (default
08:00) reads Room and posts one notification listing open items assigned to
the account (or owned by it when unassigned) that are overdue, due today, or
due within the next N days, where N is the "Look ahead" setting (0, 1, 3, 7,
14 or 30 days; default 7; 0 lists only overdue and due-today items). The
title names the window ("2 this week", "1 due tomorrow", "3 in the next 14
days"). It needs no network, so it works offline. Tapping opens the item
(single item) or the list filtered to the account's assignments.

### Layout of the code

    app/src/main/java/io/github/lopezec007/burrow/client/
      BurrowAuth.kt            copy of burrow/android/client's file: how an app asks the Burrow app
    app/src/main/java/io/github/lopezec007/planner/
      PlannerApp.kt            Application: builds the dependency graph (Graph)
      MainActivity.kt          single activity, Compose content, notification intents
      data/model/              Item, User, Attachment, AppSettings, Effort, enums, dates, filters, sort
      data/api/                PlannerApi (OkHttp + kotlinx.serialization), wire DTOs
      burrow/                  BurrowLink: the tie to the Burrow app (session, renewal on 401, sign-out)
      data/db/                 Room database, entities, DAOs
      data/sync/               PendingOp, SyncEngine, SyncWorker, ConnectivityProbe
      data/repo/               PlannerRepository: Flows for the UI, mutations that
                               write Room and enqueue ops
      prefs/                   DataStore: server URL, token, whether Burrow gave them, account, view prefs (incl. the sort), notify time
                               and window, scratch pad wrap
      ui/theme/                Material 3 theme (dynamic colour off; follows system
                               light/dark)
      ui/nav/                  Screen stack (no Navigation library)
      ui/home/  ui/detail/  ui/timeline/  ui/matrix/  ui/settings/  ui/setup/
      ui/scratch/              the scratch pads screen and ScratchEditor (the saving rules)
      ui/components/           chips (incl. effort badges), user avatars, pickers (incl. the
                               effort menu), Markdown view
      notify/                  DueWorker, scheduling, channel
      attach/                  pickers, camera capture, open-with, outbox

### Conventions

- One `Graph` object built in `PlannerApp` holds the singletons; ViewModels
  take what they need from it. No DI framework.
- Dates are `LocalDate` in Kotlin and `YYYY-MM-DD` strings on the wire and in
  Room. "Today" is the device's calendar day.
- Server timestamps (`created_at`, `updated_at`, `closed_at`) are RFC 3339
  strings and are kept as strings; `closed_at` is parsed only for the
  "closed within N days" rule.
- Status strings are the server's (`idea`, `backlog`, `todo`, `in-progress`,
  `validating`, `done`, `cancelled`); `Status` is the enum with those wire
  values, in display and sort order. Validating is open like In-Progress
  (the Active template shows it); filters stored by an earlier version of
  the app that show In-Progress gain it once (`Prefs`, `filters_rev`).
- Stored filters say whether their "closed within" window is the
  `closed_days` setting (`recent_auto`, as in the web preference); filters
  stored before the setting existed are read as following it when their
  window is the old template's 14 days.
- Scratch pad scopes are the server's (`global`, `user:<id>`, see
  `ScratchScope`) and key the cache and the queued op alike.
- Colours arrive as `#rrggbb` strings; `parseColor()` is tolerant of "".
