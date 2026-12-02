#!/usr/bin/env bash
# Seed Planner with sample data for development, UAT and the end-to-end tests.
#
#   scripts/seed.sh [http://127.0.0.1:8080]     a running instance
#   scripts/seed.sh --db DATABASE_URL [BINARY]  a database: starts BINARY (./planner) on a
#                                               private socket for the time it takes
#
# The users are not made here: they are the portal's. The work is given to
# Evan, Sam and Alex, who must exist (`go run ./cmd/devtool users DATABASE_URL
# Evan Sam Alex` adds them to a scratch database; `make demo` does all of it).
#
# A running instance must let the requests in: one started with -dev-user
# does, and so does the portal with an API token in PLANNER_TOKEN
# (scripts/seed.sh https://burrow.example.com/planner).
set -euo pipefail

CURL=(curl -sS -f)
if [[ "${1:-}" == "--db" ]]; then
  DSN="${2:?usage: scripts/seed.sh --db DATABASE_URL [BINARY]}"
  BIN="${3:-./planner}"
  DIR=$(mktemp -d)
  "$BIN" -addr "unix:$DIR/planner.sock" -db "$DSN" -backup-dir off -dev-user Evan 2>"$DIR/log" &
  PID=$!
  trap 'kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; rm -rf "$DIR"' EXIT
  CURL+=(--unix-socket "$DIR/planner.sock")
  BASE="http://planner"
  for _ in $(seq 100); do
    [[ -S "$DIR/planner.sock" ]] && "${CURL[@]}" -o /dev/null "$BASE/api/version" 2>/dev/null && break
    kill -0 "$PID" 2>/dev/null || { cat "$DIR/log" >&2; exit 1; }
    sleep 0.1
  done
else
  BASE="${1:-http://127.0.0.1:8080}"
  BASE="${BASE%/}"
fi
[[ -n "${PLANNER_TOKEN:-}" ]] && CURL+=(-H "Authorization: Bearer $PLANNER_TOKEN")

post() { "${CURL[@]}" -X POST -H 'Content-Type: application/json' "$BASE$1" -d "$2"; }
patch() { "${CURL[@]}" -X PATCH -H 'Content-Type: application/json' "$BASE$1" -d "$2" >/dev/null; }
id() { python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])'; }
today() { python3 -c "import datetime; print((datetime.date.today()+datetime.timedelta(days=$1)).isoformat())"; }

USERS=$("${CURL[@]}" "$BASE/api/users")
user() {
  python3 -c '
import sys, json
name = sys.argv[1]
for u in json.loads(sys.argv[2]):
    if u["name"] == name:
        print(u["id"]); break
else:
    sys.exit("seed.sh: there is no user %s (add the users first: go run ./cmd/devtool users DATABASE_URL Evan Sam Alex)" % name)
' "$1" "$USERS"
}
EVAN=$(user Evan)
SAM=$(user Sam)
ALEX=$(user Alex)
MAINT=$(post /api/items "{\"type\":\"ongoing\",\"title\":\"Maintenance\",\"owner_id\":$EVAN,\"description\":\"Recurring **house and yard** upkeep.\\n\\n- gutters\\n- HVAC filters\"}" | id)
FIN=$(post /api/items "{\"type\":\"ongoing\",\"title\":\"Finance\",\"owner_id\":$SAM,\"assignee_id\":$SAM}" | id)

KITCHEN=$(post /api/items "{\"type\":\"project\",\"title\":\"Kitchen remodel\",\"status\":\"in-progress\",\"owner_id\":$EVAN,\"assignee_id\":$EVAN,\"start_date\":\"$(today -20)\",\"start_firm\":true,\"end_date\":\"$(today 45)\",\"description\":\"Full remodel. See [plans](https://example.com).\"}" | id)
GARDEN=$(post /api/items "{\"type\":\"project\",\"title\":\"Spring garden\",\"status\":\"todo\",\"owner_id\":$ALEX,\"assignee_id\":$ALEX,\"start_date\":\"$(today 10)\",\"end_date\":\"$(today 60)\",\"end_firm\":true}" | id)
TAXES=$(post /api/items "{\"type\":\"project\",\"title\":\"File taxes\",\"status\":\"backlog\",\"owner_id\":$SAM,\"end_date\":\"$(today 120)\",\"end_firm\":true}" | id)
SOLAR=$(post /api/items "{\"type\":\"project\",\"title\":\"Solar panels\",\"status\":\"idea\",\"description\":\"Someday. Get three quotes first.\"}" | id)
SHED=$(post /api/items "{\"type\":\"project\",\"title\":\"Repaint shed\",\"status\":\"done\",\"owner_id\":$EVAN,\"start_date\":\"$(today -30)\",\"end_date\":\"$(today -3)\"}" | id)

post /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Clean gutters\",\"status\":\"todo\",\"owner_id\":$EVAN,\"assignee_id\":$EVAN,\"end_date\":\"$(today 3)\",\"urgency\":7,\"importance\":4}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Replace HVAC filter\",\"status\":\"in-progress\",\"end_date\":\"$(today 0)\",\"urgency\":9,\"importance\":6,\"description\":\"Filter size: 20x25x1\"}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Service lawnmower\",\"status\":\"backlog\",\"urgency\":2,\"importance\":3}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Fix fence post\",\"status\":\"done\",\"owner_id\":$SAM,\"urgency\":5,\"importance\":5}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Install smart thermostat\",\"status\":\"idea\",\"urgency\":1,\"importance\":6}" >/dev/null
INSUR=$(post /api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"Pay insurance\",\"status\":\"todo\",\"owner_id\":$SAM,\"assignee_id\":$SAM,\"end_date\":\"$(today -2)\",\"end_firm\":true,\"urgency\":10,\"importance\":9,\"blocked\":true,\"description\":\"Waiting on renewal quote.\"}" | id)
BUDGET=$(post /api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"Review budget\",\"status\":\"in-progress\",\"owner_id\":$SAM,\"start_date\":\"$(today -5)\",\"start_firm\":true,\"urgency\":4,\"importance\":8}" | id)

post /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Demo old cabinets\",\"status\":\"done\",\"assignee_id\":$EVAN,\"start_date\":\"$(today -20)\",\"start_firm\":true,\"end_date\":\"$(today -15)\",\"end_firm\":true,\"urgency\":8,\"importance\":8}" >/dev/null
COUNTER=$(post /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Order countertops\",\"status\":\"in-progress\",\"assignee_id\":$SAM,\"end_date\":\"$(today 6)\",\"urgency\":8,\"importance\":9,\"description\":\"Quartz, *white with grey veining*.\"}" | id)
ELEC=$(post /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Electrical rough-in\",\"status\":\"todo\",\"start_date\":\"$(today 2)\",\"end_date\":\"$(today 9)\",\"urgency\":6,\"importance\":7}" | id)
PAINT=$(post /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Paint walls\",\"status\":\"backlog\",\"start_date\":\"$(today 30)\",\"urgency\":3,\"importance\":4}" | id)
post /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Choose backsplash\",\"status\":\"cancelled\",\"urgency\":2,\"importance\":2}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$GARDEN,\"title\":\"Buy seeds\",\"status\":\"todo\",\"assignee_id\":$ALEX,\"end_date\":\"$(today 14)\",\"urgency\":5,\"importance\":5}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$GARDEN,\"title\":\"Build raised beds\",\"status\":\"todo\",\"start_date\":\"$(today 20)\",\"start_firm\":true,\"urgency\":4,\"importance\":7}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$TAXES,\"title\":\"Gather W-2s\",\"status\":\"todo\",\"urgency\":5,\"importance\":9}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$SOLAR,\"title\":\"Get quotes\",\"status\":\"idea\",\"urgency\":1,\"importance\":5}" >/dev/null
post /api/items "{\"type\":\"task\",\"parent_id\":$SHED,\"title\":\"Buy paint\",\"status\":\"done\",\"urgency\":5,\"importance\":5}" >/dev/null

# Dependencies (blocker -> blocked).
dep() { "${CURL[@]}" -X POST -H 'Content-Type: application/json' "$BASE/api/dependencies" -d "{\"blocker_id\":$1,\"blocked_id\":$2}"; }
dep $COUNTER $ELEC     # countertops before electrical
dep $ELEC $PAINT       # electrical before painting
dep $BUDGET $INSUR     # review budget before paying insurance (open -> Pay insurance stays blocked)
dep $SHED $GARDEN      # done project blocks a project: no longer locks it
dep $KITCHEN $GARDEN   # in-progress project blocks Spring garden

echo "seeded $BASE"
