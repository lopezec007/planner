#!/usr/bin/env bash
# Rehearsal of Planner's move behind Burrow: everything deploy/ does to a
# machine that runs Planner 1.8, done as root in a throwaway namespace
# (burrow's deploy/rehearse/rehearse.sh: scratch /etc, /usr/local, /var/lib
# and /run, a PostgreSQL of its own, stand-ins for systemd and apt), with a
# check after each step. Nothing of this machine is touched.
#
# Usage:
#   deploy/rehearse.sh        (or: make rehearse)
#
# Needs the burrow checkout beside this one (../burrow, or BURROW_REPO) and
# the tag v1.8.0 in this repository. The binaries (Planner 1.8.0 from
# `git archive v1.8.0`, this working tree, the portal) are built once,
# outside, into a scratch directory, and handed to the installers: nothing
# is built into either checkout's dist/. REHEARSE_BUILD_DIR keeps that
# directory (and reuses the 1.8.0 and the portal already built in it);
# REHEARSE_HARNESS is another copy of burrow's deploy/rehearse/rehearse.sh;
# REHEARSE_VERBOSE=1 shows what every run of deploy/install.sh printed.
#
# What it does, in the namespace:
#    1. Planner 1.8.0 with its own installer (a SQLite file, plain HTTP on a
#       port), filled through its API: users, items of every type, status
#       changes, dependencies, attachments (one binary, over 1 MB), deleted
#       items and attachments, preferences, scratch pads, settings. What it
#       answers is saved;
#    2. Burrow with its installer (the port chosen beforehand, no port 80),
#       its first user (whose name differs from a Planner user's only in
#       case) and two more;
#    3. deploy/install.sh with a file that cannot be imported (a user whose
#       name Burrow cannot hold): it fails, 1.8 serves again, the schema is
#       empty, nobody was added to Burrow;
#    4. the name put right, deploy/install.sh again: the move. Then: every
#       user where docs/design.md section 7 says, every answer of 1.8 given
#       again by 2.0 through the portal, attachments byte for byte, the
#       SQLite file untouched, Planner answering to a session and to an API
#       token and to nobody else, a new user's first password, the old port
#       closed;
#    5. both installers a second time: nothing moves, nothing is lost; nor
#       when the SQLite file has been written to since by something else;
#    6. the way back, as the README has it (deploy/uninstall.sh, the old
#       planner.env put back, the 1.8 installer), and forward again, both
#       ways: with what Burrow's database has (the installer's own way, the
#       file not looked at again), and with the file as 1.8 left it (the
#       schema emptied and the note removed first). A file without the
#       note and a schema with items: the installer refuses;
#    7. deploy/uninstall.sh --purge: not confirmed, then done; a new
#       installation on the machine it leaves; and the purge of that.
#
# Each check prints "ok" or "FAIL"; the exit status is the number of
# failures. Ports, all on 127.0.0.1: 28445 the portal, 28140 Planner 1.8
# (REHEARSE_PORTAL_PORT, REHEARSE_OLD_PORT change them).
set -uo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/.." && pwd)
BURROW_REPO=$(cd "${BURROW_REPO:-$REPO/../burrow}" 2>/dev/null && pwd) \
    || { echo "rehearse.sh: no burrow checkout beside this one (set BURROW_REPO)" >&2; exit 2; }
OLD_TAG=v1.8.0

if [[ -z "${REHEARSAL:-}" ]]; then
    # ------------------------------------------------------------ outside
    HARNESS=${REHEARSE_HARNESS:-$BURROW_REPO/deploy/rehearse/rehearse.sh}
    [[ -x "$HARNESS" ]] || { echo "rehearse.sh: no rehearsal harness at $HARNESS (burrow's deploy/rehearse/rehearse.sh)" >&2; exit 2; }
    go=$(command -v go || echo /usr/local/go/bin/go)
    if [[ -n "${REHEARSE_BUILD_DIR:-}" ]]; then
        out=$REHEARSE_BUILD_DIR; mkdir -p "$out"
    else
        out=$(mktemp -d); trap 'rm -rf "${out:?}"' EXIT
    fi
    chmod 0755 "$out"
    echo "### building into $out: Planner ${OLD_TAG#v}, this working tree, the portal"
    if [[ ! -x "$out/planner-$OLD_TAG" ]]; then
        rm -rf "${out:?}/${OLD_TAG:?}" && mkdir -p "$out/$OLD_TAG"
        git -C "$REPO" archive "$OLD_TAG" | tar -x -C "$out/$OLD_TAG" || exit 1
        (cd "$out/$OLD_TAG" && GOWORK=off CGO_ENABLED=0 "$go" build -ldflags "-X main.build=$OLD_TAG" -o "$out/planner-$OLD_TAG" .) || exit 1
        # The one change to the old release: its unit's default address
        # (port 8080 on every address) becomes the rehearsal's own, on
        # 127.0.0.1. Its installer and everything else are as released.
        sed -i 's|^Environment=PLANNER_ADDR=.*|Environment=PLANNER_ADDR=127.0.0.1:'"${REHEARSE_OLD_PORT:-28140}"'|' "$out/$OLD_TAG/deploy/planner.service"
    fi
    (cd "$REPO" && CGO_ENABLED=0 "$go" build -ldflags "-X main.build=rehearsal" -o "$out/planner" .) || exit 1
    [[ -x "$out/burrow" ]] || (cd "$BURROW_REPO" && CGO_ENABLED=0 "$go" build -ldflags "-X main.build=rehearsal" -o "$out/burrow" .) || exit 1
    "$HARNESS" "${BASH_SOURCE[0]}" "$out"; rc=$?
    echo "======================================================== $([[ $rc == 0 ]] && echo "all checks passed" || echo "FAILED ($rc)")"
    exit $rc
fi

# ---------------------------------------------------------------- inside
OUT=${1:?rehearse.sh: the directory with the binaries}
OV=${OLD_TAG#v}
OLD=$OUT/$OLD_TAG            # the old release's tree
OLD_BIN=$OUT/planner-$OLD_TAG
NEW_BIN=$OUT/planner
# This tree's version, as its binary says it ("planner 2.1.3 (...)"), and the same for a pattern.
NV=$("$NEW_BIN" -version | awk '{print $2}')
NVRE=${NV//./\\.}
BURROW_BIN=$OUT/burrow
OLD_PORT=${REHEARSE_OLD_PORT:-28140}
PORT=${REHEARSE_PORTAL_PORT:-28445}
P=https://127.0.0.1:$PORT
O=http://127.0.0.1:$OLD_PORT
JAR=$(mktemp)
JAR2=$(mktemp)
LOG=$(mktemp)
SAVE=$(mktemp -d)            # what the two releases answered
PASSWORD='rehearsal-password'
ENVF=/etc/planner/planner.env
DBF=/var/lib/planner/planner.db
MARKER=$DBF.moved-to-burrow
FAILS=0
CHECKS=0

step() { echo; echo "################ $*"; }
pass() { CHECKS=$((CHECKS + 1)); echo "ok    $1"; }
fail() { CHECKS=$((CHECKS + 1)); FAILS=$((FAILS + 1)); echo "FAIL  $1"; }
# ck LABEL CMD...: the command must succeed.
ck() {
    local label=$1 out; shift
    if out=$("$@" 2>&1); then pass "$label"; else fail "$label${out:+: $(tail -n 3 <<<"$out")}"; fi
}
# is LABEL GOT WANT
is() { if [[ "$2" == "$3" ]]; then pass "$1"; else fail "$1: got '$(head -c 400 <<<"$2")', wanted '$(head -c 400 <<<"$3")'"; fi; }
# has LABEL TEXT PATTERN (grep -E)
has() { if grep -Eq -- "$3" <<<"$2"; then pass "$1"; else fail "$1: no '$3' in: $(tail -n 3 <<<"$2")"; fi; }
# hasnt LABEL TEXT PATTERN
hasnt() { if grep -Eq -- "$3" <<<"$2"; then fail "$1: '$3' in: $(grep -E -- "$3" <<<"$2" | head -n 3)"; else pass "$1"; fi; }
pg() { runuser -u postgres -- psql -XtA "$@"; }
J() { python3 -c 'import sys, json; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$1" 2>/dev/null; }
api() { # api METHOD PATH [JSON]: as the logged-in browser (the portal's first user)
    local method=$1 path=$2 body=${3:-}
    curl -sk -b "$JAR" -c "$JAR" -X "$method" "$P$path" -H "Origin: $P" \
        ${body:+-H 'Content-Type: application/json' -d "$body"}
}
tok() { # tok METHOD PATH [JSON]: as a program with the API token
    local method=$1 path=$2 body=${3:-}
    curl -sk -X "$method" "$P$path" -H "Authorization: Bearer $TOKEN" ${body:+-H 'Content-Type: application/json' -d "$body"}
}
old() { # old METHOD PATH [JSON]: Planner 1.8's own API
    local method=$1 path=$2 body=${3:-}
    curl -s -X "$method" "$O$path" ${body:+-H 'Content-Type: application/json' -d "$body"}
}
oid() { J "d['id']"; }
code() { curl -sk -o /dev/null -w '%{http_code}' "$@"; }
mode() { stat -c '%U:%G %a' "$1" 2>/dev/null; }
sha() { sha256sum | cut -d' ' -f1; }
wait_for() { local _; for _ in $(seq 60); do curl -sk -m 2 "$1" >/dev/null && return 0; sleep 0.25; done; return 1; }
# The old port answers nothing: the connection is refused (curl's exit status 7).
closed() { curl -s -m 2 -o /dev/null "$O/api/version"; [[ $? == 7 ]]; }
# Rows in Planner's tables of database burrow: "items|attachments|dependencies|history", or "none".
rows() {
    [[ $(pg -d burrow -c "SELECT to_regclass('planner.items') IS NOT NULL") == t ]] || { echo none; return; }
    pg -d burrow -c "SELECT (SELECT count(*) FROM planner.items) || '|' || (SELECT count(*) FROM planner.attachments) || '|' || (SELECT count(*) FROM planner.dependencies) || '|' || (SELECT count(*) FROM planner.status_history)"
}
# The same of the SQLite file, read with python3 (and its write-ahead log with it).
file_rows() {
    python3 - "$DBF" <<'PY'
import sqlite3, sys, urllib.parse
con = sqlite3.connect("file:" + urllib.parse.quote(sys.argv[1]) + "?mode=ro", uri=True)
print("|".join(str(con.execute("SELECT COUNT(*) FROM " + t).fetchone()[0]) for t in ("items", "attachments", "dependencies", "status_history")))
PY
}
# Everything of the SQLite file as it is on disk: the file and its log.
file_sum() { cat "$DBF" "$DBF-wal" 2>/dev/null | sha; }
tables() { pg -d burrow -c "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'planner'"; }
core_users() { pg -d burrow -c "SELECT string_agg(name || CASE WHEN is_admin THEN '*' ELSE '' END || CASE WHEN password_hash IS NULL THEN '' ELSE '+' END, ',' ORDER BY id) FROM core.users"; }
# Planner is on the launcher and answers (the portal looks again by itself).
on_launcher() {
    local up="" _
    for _ in $(seq 40); do up=$(api GET /api/session | J "[a['up'] for a in d['apps'] if a['name'] == 'planner']"); [[ $up == "[True]" ]] && break; sleep 0.3; done
    echo "$up"
}
# What planner.service wrote since it was last started.
last_start() { journalctl -u planner | awk '/ start planner\.service as / {buf = ""} {buf = buf $0 "\n"} END {printf "%s", buf}'; }
show_log() { echo "---- $1"; tail -n "${2:-40}" "$LOG"; echo "----"; }
# REHEARSE_VERBOSE=1 shows what each run of Planner's installer printed.
said() { [[ -z "${REHEARSE_VERBOSE:-}" ]] || show_log "$1" 400; }
login() { api POST /api/auth/login "{\"user_id\":$ADMIN_ID,\"password\":\"$PASSWORD\"}" >/dev/null; }

# same.py MAP OLD NEW [IGNORED_KEY...]: the two JSON answers say the same.
# Planner 1.8's is brought to what 2.0 answers for the same data: users' ids
# as the portal numbers them (MAP), time stamps in whole seconds. Prints the
# number of values compared; a difference is printed and makes it fail.
cat >"$SAVE/same.py" <<'PY'
import json, re, sys
umap = {int(k): v for k, v in json.load(open(sys.argv[1])).items()}
ignored = set(sys.argv[4:])
STAMP = re.compile(r'^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(\.\d+)?Z$')
def norm(x, key=None):
    if isinstance(x, dict):
        return {k: norm(v, k) for k, v in x.items()}
    if isinstance(x, list):
        return [norm(v, key) for v in x]
    if isinstance(x, str):
        m = STAMP.match(x)
        return m.group(1) + 'Z' if m else x
    if key in ('owner_id', 'assignee_id', 'user_id') and isinstance(x, int) and not isinstance(x, bool):
        return umap.get(x, 'unmapped user %d' % x)
    return x
n, diffs = 0, []
def same(a, b, path):
    global n
    if isinstance(a, dict) and isinstance(b, dict):
        for k in sorted(set(a) | set(b)):
            if k in ignored:
                continue
            if k not in a or k not in b:
                diffs.append('%s.%s: only in %s' % (path, k, '1.8' if k in a else '2.0'))
            else:
                same(a[k], b[k], path + '.' + k)
    elif isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            diffs.append('%s: %d entries in 1.8, %d in 2.0' % (path, len(a), len(b)))
        for i, (x, y) in enumerate(zip(a, b)):
            same(x, y, '%s[%d]' % (path, i))
    else:
        n += 1
        if a != b:
            diffs.append('%s: 1.8 %r, 2.0 %r' % (path, a, b))
try:
    a, b = json.load(open(sys.argv[2])), json.load(open(sys.argv[3]))
except Exception as e:
    print('cannot read %s or %s: %s' % (sys.argv[2], sys.argv[3], e)); sys.exit(1)
same(norm(a), b, '')
for d in diffs[:8]:
    print(d)
print(n)
sys.exit(1 if diffs else 0)
PY
VALUES=0
# eq LABEL OLDFILE NEWFILE [IGNORED_KEY...]
eq() {
    local label=$1 a=$2 b=$3 out; shift 3
    if out=$(python3 "$SAVE/same.py" "$SAVE/users.map" "$a" "$b" "$@" 2>&1); then
        VALUES=$((VALUES + $(tail -n 1 <<<"$out"))); pass "$label ($(tail -n 1 <<<"$out") values)"
    else
        fail "$label: $(head -n 8 <<<"$out" | tr '\n' ';')"
    fi
}

# save_old DIR: what Planner 1.8 answers about everything it has.
save_old() {
    local d=$1 id aid
    mkdir -p "$d"
    for what in users items settings scratch; do old GET /api/$what >"$d/$what.json"; done
    for id in $(J "' '.join(str(u['id']) for u in d)" <"$d/users.json"); do
        old GET /api/users/$id/prefs >"$d/prefs-$id.json"
        old GET /api/users/$id/scratch >"$d/scratch-$id.json"
    done
    : >"$d/attachments.sha"
    for id in $(J "' '.join(str(i['id']) for i in d)" <"$d/items.json"); do
        old GET /api/items/$id >"$d/item-$id.json"
        old GET /api/items/$id/history >"$d/history-$id.json"
        old GET /api/items/$id/attachments >"$d/attachments-$id.json"
        for aid in $(J "' '.join(str(a['id']) for a in d)" <"$d/attachments-$id.json"); do
            echo "$aid $(curl -s "$O/api/attachments/$aid" | sha)" >>"$d/attachments.sha"
        done
    done
}
# save_new DIR OLDDIR: the same of Planner 2.0, through the portal: what is
# everyone's with the first user's session, what is each user's own
# (preferences, scratch pad) with the API token, which may ask for anyone's.
save_new() {
    local d=$1 from=$2 id aid new
    mkdir -p "$d"
    for what in users items settings scratch; do api GET /planner/api/$what >"$d/$what.json"; done
    # 1.8's ids -> the portal's, by name, whatever the case.
    python3 - "$from/users.json" "$d/users.json" >"$SAVE/users.map" <<'PY'
import json, sys
old, new = json.load(open(sys.argv[1])), json.load(open(sys.argv[2]))
by = {u['name'].lower(): u['id'] for u in new}
print(json.dumps({str(u['id']): by.get(u['name'].lower(), 'no user %s' % u['name']) for u in old}))
PY
    for id in $(J "' '.join(str(u['id']) for u in d)" <"$from/users.json"); do
        new=$(J "d['$id']" <"$SAVE/users.map")
        tok GET "/planner/api/users/$new/prefs" >"$d/prefs-$id.json"
        tok GET "/planner/api/users/$new/scratch" >"$d/scratch-$id.json"
    done
    : >"$d/attachments.sha"
    for id in $(J "' '.join(str(i['id']) for i in d)" <"$d/items.json"); do
        api GET /planner/api/items/$id >"$d/item-$id.json"
        api GET /planner/api/items/$id/history >"$d/history-$id.json"
        api GET /planner/api/items/$id/attachments >"$d/attachments-$id.json"
        for aid in $(J "' '.join(str(a['id']) for a in d)" <"$d/attachments-$id.json"); do
            echo "$aid $(curl -sk -b "$JAR" "$P/planner/api/attachments/$aid" | sha)" >>"$d/attachments.sha"
        done
    done
}
# same_data OLDDIR NEWDIR: everything 1.8 answered, 2.0 answers.
same_data() {
    local a=$1 b=$2 id f
    eq "items: every one, with every field, its key, its order, what blocks it" "$a/items.json" "$b/items.json"
    # The settings 2.0 has; the ones it dropped are in the import's warnings.
    eq "settings" "$a/settings.json" "$b/settings.json" $(python3 -c 'import json, sys; a, b = (json.load(open(f)) for f in sys.argv[1:3]); print(" ".join(sorted(set(a) - set(b))))' "$a/settings.json" "$b/settings.json")
    eq "the shared scratch pad" "$a/scratch.json" "$b/scratch.json"
    for id in $(J "' '.join(str(u['id']) for u in d)" <"$a/users.json"); do
        # (history: a preference 2.1 added, with its default; 1.8 has none to compare it with.)
        eq "user $id: preferences" "$a/prefs-$id.json" "$b/prefs-$id.json" history
        eq "user $id: scratch pad" "$a/scratch-$id.json" "$b/scratch-$id.json"
    done
    cat "$a"/item-*.json | python3 -c 'import sys, json; d = json.JSONDecoder(); s = sys.stdin.read(); out = []; i = 0
while i < len(s):
    o, i = d.raw_decode(s, i); out.append(o)
    while i < len(s) and s[i].isspace(): i += 1
json.dump(sorted(out, key=lambda o: o["id"]), sys.stdout)' >"$a/item-all.json"
    cat "$b"/item-*.json | python3 -c 'import sys, json; d = json.JSONDecoder(); s = sys.stdin.read(); out = []; i = 0
while i < len(s):
    o, i = d.raw_decode(s, i); out.append(o)
    while i < len(s) and s[i].isspace(): i += 1
json.dump(sorted(out, key=lambda o: o["id"]), sys.stdout)' >"$b/item-all.json"
    eq "each item asked for by itself" "$a/item-all.json" "$b/item-all.json"
    for what in history attachments; do
        for d in "$a" "$b"; do
            python3 - "$d" "$what" >"$d/$what-all.json" <<'PY'
import glob, json, os, re, sys
out = {}
for f in glob.glob(os.path.join(sys.argv[1], sys.argv[2] + '-[0-9]*.json')):
    out[re.search(r'-(\d+)\.json$', f).group(1)] = json.load(open(f))
json.dump(out, sys.stdout, sort_keys=True)
PY
        done
    done
    eq "status changes: every item's history" "$a/history-all.json" "$b/history-all.json"
    eq "attachments: every item's list (name, type, size, when)" "$a/attachments-all.json" "$b/attachments-all.json"
    is "attachments: every file byte for byte (sha256 of $(wc -l <"$a/attachments.sha") downloads)" "$(sort "$b/attachments.sha")" "$(sort "$a/attachments.sha")"
}

# ------------------------------------------------------------------ 1. Planner 1.8
step "1. Planner $OV, with its own installer, filled through its API"
# As someone who chose the port: the one setting 1.x had besides the file's path.
install -D -m 0644 "$OLD/deploy/planner.env.example" "$ENVF"
printf 'PLANNER_ADDR=127.0.0.1:%s\n' "$OLD_PORT" >>"$ENVF"
(cd "$OLD" && deploy/install.sh "$OLD_BIN") >"$LOG" 2>&1; rc=$?
is "the $OV installer exits 0" "$rc" 0
if [[ $rc != 0 ]]; then show_log "the $OV installer" 60; exit 1; fi
ck "Planner $OV answers on its port" wait_for "$O/api/version"
is "what it says it is" "$(old GET /api/version | J "d['version']")" "$OV"

# The people. Evan will meet a portal user "evan", Alex one of exactly that
# name; Sam is new to the portal; the fourth has a name the portal cannot
# hold (it is put right in step 4).
EVAN=$(old POST /api/users '{"name":"Evan","color":"#4e79a7"}' | oid)
SAM=$(old POST /api/users '{"name":"Sam","color":"#f28e2b"}' | oid)
ALEX=$(old POST /api/users '{"name":"Alex","color":"#59a14f"}' | oid)
LONG=$(printf 'Z%.0s' $(seq 150))
ZOE=$(old POST /api/users "{\"name\":\"$LONG\",\"color\":\"#e15759\"}" | oid)
old PATCH /api/users/$EVAN '{"short":"EV","hotkey":"e"}' >/dev/null
old PATCH /api/users/$SAM '{"short":"S","hotkey":"s"}' >/dev/null
is "four users" "$EVAN $SAM $ALEX $ZOE" "1 2 3 4"

# The work: both kinds of parent, tasks under each, every field used somewhere.
MAINT=$(old POST /api/items "{\"type\":\"ongoing\",\"title\":\"Maintenance — «house & yard»\",\"owner_id\":$EVAN,\"description\":\"Recurring **upkeep**.\\n\\n- gutters\\n- HVAC filters\\n\\nZürich, naïve, 日本語, 🙂\"}" | oid)
FIN=$(old POST /api/items "{\"type\":\"ongoing\",\"title\":\"Finance\",\"owner_id\":$SAM,\"assignee_id\":$SAM,\"color\":\"#aa3377\"}" | oid)
KITCHEN=$(old POST /api/items "{\"type\":\"project\",\"title\":\"Kitchen remodel\",\"status\":\"in-progress\",\"owner_id\":$EVAN,\"assignee_id\":$ALEX,\"start_date\":\"2026-11-10\",\"start_firm\":true,\"end_date\":\"2027-01-15\",\"description\":\"See [plans](https://example.com).\"}" | oid)
GARDEN=$(old POST /api/items "{\"type\":\"project\",\"color\":\"#228833\",\"title\":\"Spring garden\",\"status\":\"todo\",\"owner_id\":$ZOE,\"assignee_id\":$ZOE,\"start_date\":\"2027-03-01\",\"end_date\":\"2027-05-01\",\"end_firm\":true}" | oid)
DOOMED=$(old POST /api/items "{\"type\":\"project\",\"title\":\"Doomed project\",\"status\":\"idea\",\"owner_id\":$SAM}" | oid)
T1=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Clean gutters\",\"status\":\"todo\",\"owner_id\":$EVAN,\"assignee_id\":$EVAN,\"end_date\":\"2026-12-05\",\"urgency\":7,\"importance\":4,\"effort\":120}" | oid)
T2=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$MAINT,\"title\":\"Replace HVAC filter\",\"status\":\"backlog\",\"urgency\":9,\"importance\":6,\"description\":\"Filter size: 20x25x1\"}" | oid)
T3=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"Pay insurance\",\"status\":\"todo\",\"owner_id\":$SAM,\"assignee_id\":$SAM,\"end_date\":\"2026-11-29\",\"end_firm\":true,\"urgency\":10,\"importance\":9,\"blocked\":true,\"description\":\"Waiting on the renewal quote.\"}" | oid)
T4=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Order countertops\",\"status\":\"todo\",\"assignee_id\":$SAM,\"urgency\":8,\"importance\":9,\"effort\":60}" | oid)
T5=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Electrical rough-in\",\"status\":\"todo\",\"start_date\":\"2026-12-03\",\"end_date\":\"2026-12-10\",\"assignee_id\":$ALEX}" | oid)
T6=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$KITCHEN,\"title\":\"Paint walls\",\"status\":\"backlog\",\"owner_id\":$ZOE}" | oid)
T7=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$GARDEN,\"title\":\"Buy seeds\",\"status\":\"todo\",\"assignee_id\":$ZOE}" | oid)
T8=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$DOOMED,\"title\":\"Doomed task\",\"status\":\"todo\",\"assignee_id\":$EVAN}" | oid)
T9=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"A task deleted by itself\",\"status\":\"todo\",\"owner_id\":$ALEX}" | oid)
is "fourteen items" "$T9" 14
# Status changes: forward, closed, and open again.
for s in in-progress done; do old PATCH /api/items/$T1 "{\"status\":\"$s\"}" >/dev/null; done
for s in todo in-progress cancelled todo; do old PATCH /api/items/$T2 "{\"status\":\"$s\"}" >/dev/null; done
old PATCH /api/items/$T4 '{"status":"in-progress"}' >/dev/null
old PATCH /api/items/$GARDEN '{"status":"backlog"}' >/dev/null
# Dependencies (blocker -> blocked), between tasks and between projects.
dep() { old POST /api/dependencies "{\"blocker_id\":$1,\"blocked_id\":$2}" >/dev/null; }
dep "$T4" "$T5"; dep "$T5" "$T6"; dep "$T3" "$T7"; dep "$KITCHEN" "$GARDEN"; dep "$T1" "$T2"
# Attachments: text, a name that needs care, and a binary one over 1 MB.
printf 'Quartz, white with grey veining.\n' >"$SAVE/notes.txt"
head -c 1500000 /dev/urandom >"$SAVE/big.bin"
printf '%%PDF-1.4 not really\n\x00\x01\x02' >"$SAVE/résumé façade.pdf"
printf 'to be deleted' >"$SAVE/gone.txt"
up() { curl -s -o /dev/null -w '%{http_code}' -X POST "$O/api/items/$1/attachments" -F "file=@$2;type=$3"; }
is "an attachment is stored" "$(up $T4 "$SAVE/notes.txt" text/plain)" 201
is "a binary one of 1.5 MB" "$(up $T4 "$SAVE/big.bin" application/octet-stream)" 201
is "one whose name needs care" "$(up $KITCHEN "$SAVE/résumé façade.pdf" application/pdf)" 201
is "one that is then deleted" "$(up $T4 "$SAVE/gone.txt" text/plain)" 201
is "one on an item that is then deleted" "$(up $T8 "$SAVE/notes.txt" text/plain)" 201
GONE_ATT=$(old GET /api/items/$T4/attachments | J "[a['id'] for a in d if a['name'] == 'gone.txt'][0]")
old DELETE /api/attachments/$GONE_ATT >/dev/null
# Deleted items: a project with its task, and a task by itself. What they
# were is saved first: 2.0 must be able to bring them back.
old GET /api/items/$DOOMED >"$SAVE/doomed.json"; old GET /api/items/$T8 >"$SAVE/doomed-task.json"; old GET /api/items/$T9 >"$SAVE/t9.json"
old DELETE /api/items/$DOOMED >/dev/null
old DELETE /api/items/$T9 >/dev/null
# Preferences, scratch pads, settings.
old PATCH /api/users/$EVAN/prefs "{\"view\":\"timeline\",\"collapsed\":\"[$MAINT,$KITCHEN]\",\"narrow\":\"1\"}" >/dev/null
old PATCH /api/users/$SAM/prefs '{"view":"matrix","matrix_labels":"title","scratch_width":"480"}' >/dev/null
old PATCH /api/users/$ZOE/prefs '{"multicol":"1","multicol_count":"3"}' >/dev/null
old PUT /api/scratch '{"text":"Shared pad\n- milk\n- «quotes» & <tags>\n\tZürich 日本語"}' >/dev/null
old PUT /api/users/$EVAN/scratch '{"text":"Evan'"'"'s own pad"}' >/dev/null
old PUT /api/users/$SAM/scratch '{"text":"Sam: call the insurer"}' >/dev/null
old PATCH /api/settings '{"week_start":"1","color_task":"#123456","closed_days":"30"}' >/dev/null

save_old "$SAVE/old"
is "1.8 lists its 11 live items" "$(J "len(d)" <"$SAVE/old/items.json")" 11
is "and 3 live attachments" "$(wc -l <"$SAVE/old/attachments.sha")" 3
is "rows in the SQLite file (items|attachments|dependencies|history)" "$(file_rows)" "14|5|5|20"
ck "the file has a write-ahead log beside it" test -s "$DBF-wal"
env_before=$(sha <"$ENVF")

# ------------------------------------------------------------------ 2. Burrow
step "2. Burrow, with its installer, and its users"
install -D -m 0640 "$BURROW_REPO/deploy/burrow.env.example" /etc/burrow/burrow.env
printf 'BURROW_ADDR=127.0.0.1:%s\nBURROW_HTTP_ADDR=off\n' "$PORT" >>/etc/burrow/burrow.env
(cd "$BURROW_REPO" && deploy/install.sh "$BURROW_BIN") >"$LOG" 2>&1; rc=$?
is "Burrow's installer exits 0" "$rc" 0
if [[ $rc != 0 ]]; then show_log "Burrow's installer" 60; journalctl -u burrow -n 30; exit 1; fi
ck "the portal answers on its port" wait_for "$P/api/version"
is "first-user makes an admin (evan, where Planner has Evan)" "$(api POST /api/auth/first-user "{\"name\":\"evan\",\"password\":\"$PASSWORD\"}" | J "d['user']['is_admin']")" True
ADMIN_ID=$(api GET /api/session | J "d['user']['id']")
is "a user of exactly a Planner user's name, with a colour of the portal's" "$(code -b "$JAR" -X POST "$P/api/users" -H "Origin: $P" -H 'Content-Type: application/json' -d '{"name":"Alex","color":"#112233"}')" 201
is "and one Planner has never heard of" "$(code -b "$JAR" -X POST "$P/api/users" -H "Origin: $P" -H 'Content-Type: application/json' -d '{"name":"Robin"}')" 201
is "the portal's users (* admin, + has a password)" "$(core_users)" "evan*+,Alex,Robin"
is "Planner $OV is still serving, untouched by the portal's arrival" "$(old GET /api/items | sha)" "$(sha <"$SAVE/old/items.json")"
is "the launcher is empty" "$(api GET /api/session | J "len(d['apps'])")" 0

# ------------------------------------------------------------------ 3. a move that fails
step "3. deploy/install.sh, with a user the portal cannot hold: the move fails and is undone"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 1)"
out=$(cat "$LOG")
is "install.sh fails" "$rc" 1
has "it found the old installation" "$out" 'this machine has a Planner 1.x installation: moving it behind Burrow'
has "the import says why, and what to do" "$out" 'has a name of 150 characters.*rename them in Planner 1.x first'
has "and that nothing was imported" "$out" 'Nothing was imported'
has "the script says it undid the move" "$out" 'nothing has been moved: /var/lib/planner/planner.db is as it was'
has "and that 1.x serves again" "$out" 'planner.service \(1.x\) has been started again and serves as before'
hasnt "the installer does not claim the move was made" "$out" 'HAS been moved'
ck "planner.service is running" systemctl is-active planner
ck "it is 1.8, on its port" wait_for "$O/api/version"
is "with everything it had" "$(old GET /api/items | sha)" "$(sha <"$SAVE/old/items.json")"
is "the schema is empty again (no tables)" "$(tables)" 0
is "and still role planner's" "$(pg -d burrow -c "SELECT pg_get_userbyid(nspowner) FROM pg_namespace WHERE nspname = 'planner'")" planner
is "nobody was added to the portal (Sam was, in the transaction that was undone)" "$(core_users)" "evan*+,Alex,Robin"
is "evan has no colour yet" "$(pg -d burrow -c "SELECT color IS NULL FROM core.users WHERE name = 'evan'")" t
ck "no note beside the SQLite file" test ! -e "$MARKER"
is "planner.env is as it was" "$(sha <"$ENVF")" "$env_before"
has "the unit is still 1.x's" "$(cat /etc/systemd/system/planner.service)" '^Environment=PLANNER_DB='
has "the binary is still 1.8" "$(/usr/local/bin/planner -version)" "^planner $OV "
ck "the 2.0 binary staged for the move is gone" test ! -e /usr/local/bin/planner.migrating
ck "Planner is not registered with the portal" test ! -e /etc/burrow/apps.d/planner.conf
is "the copy taken before the attempt is kept" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db 2>/dev/null | wc -l)" 1
is "no scratch directory is left" "$(ls -d /var/tmp/planner-move.* 2>/dev/null | wc -l)" 0

# ------------------------------------------------------------------ 4. the move
step "4. the name put right in 1.8, and deploy/install.sh again: Planner 2.0 moves in behind Burrow"
is "the user is renamed, in Planner 1.8" "$(old PATCH /api/users/$ZOE '{"name":"Zoë Ångström"}' | J "d['name']")" "Zoë Ångström"
save_old "$SAVE/old"
# And as a move cut short at its worst moment would leave the schema (the
# power gone between the tables' creation and the import): tables, no items.
install -m 0755 "$NEW_BIN" /usr/local/bin/planner.cut-short
runuser -u planner -- /usr/local/bin/planner.cut-short migrate -backup-dir off >/dev/null 2>&1
rm -f /usr/local/bin/planner.cut-short
ck "the schema has tables and no items, as an interrupted move leaves it" test "$(rows)" = "0|0|0|0"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 2)"
is "install.sh exits 0" "$rc" 0
if [[ $rc != 0 ]]; then show_log "install.sh" 80; journalctl -u planner -n 30; exit 1; fi
out=$(cat "$LOG")
has "it found the old installation" "$out" 'this machine has a Planner 1.x installation: moving it behind Burrow'
has "it starts from the empty schema again" "$out" 'schema planner has tables but no items \(a move that was interrupted\): emptying it first'
has "it says everything arrived" "$out" 'everything arrived: 14 items, 5 attachments, 5 dependencies, 20 status changes, as the file has them'
has "it says who was matched" "$out" '1 +Evan +-> +[0-9]+ +evan +\(matched, colour #4e79a7\)'
has "and who was added" "$out" '2 +Sam +-> +[0-9]+ +Sam +\(added, without a password, colour #f28e2b\)'
has "it says what changes for people" "$out" 'Everyone logs in at the portal'
has "and that two users have a password to choose" "$out" '2 of Planner.s users were not users of Burrow and are now'
has "and for the Android app" "$out" 'Android app: it needs version 1\.2 or later'
has "it converts planner.env" "$out" 'converting /etc/planner/planner.env \(the old one is kept as /etc/planner/planner.env.pre-burrow\)'
has "it reports the new version" "$out" "^planner $NVRE .* is running, behind Burrow"
hasnt "the import's file names are the real file's, not the scratch copy's" "$out" '/var/tmp/planner-move'
ck "planner.service is running" systemctl is-active planner
ck "the portal answers (it was restarted for its new group)" wait_for "$P/api/version"

echo "  -- the users (docs/design.md, section 7)"
is "the portal's users: Evan became evan, Alex Alex; Sam and Zoë are new, without a password" "$(core_users)" "evan*+,Alex,Robin,Sam,Zoë Ångström"
is "evan had no colour and has Evan's now; Alex keeps the portal's; the new ones have Planner's" \
    "$(pg -d burrow -c "SELECT string_agg(name || '=' || coalesce(color, 'none'), ',' ORDER BY id) FROM core.users")" "evan=#4e79a7,Alex=#112233,Robin=none,Sam=#f28e2b,Zoë Ångström=#e15759"
is "what Planner alone knows of them (chip label, key) came along" \
    "$(pg -d burrow -c "SELECT string_agg(u.name || '=' || coalesce(p.short, '') || '/' || coalesce(p.hotkey, ''), ',' ORDER BY u.id) FROM planner.user_profiles p JOIN core.users u ON u.id = p.user_id WHERE u.name IN ('evan', 'Sam')")" "evan=EV/e,Sam=S/s"
is "still one admin" "$(pg -d burrow -c "SELECT count(*) FROM core.users WHERE is_admin")" 1

echo "  -- the data, through the portal"
login
is "Planner is on the launcher and up" "$(on_launcher)" "[True]"
TOKEN=$(runuser -u burrow -- /usr/local/bin/burrow token add -app planner -name phone 2>&1 | tail -n 1)
ck "burrow token add -app planner prints a token" test "${#TOKEN}" -ge 30
save_new "$SAVE/new" "$SAVE/old"
is "every user of 1.8 has a place in the portal (1.8's id -> the portal's)" "$(J "sorted(d.items())" <"$SAVE/users.map")" "[('1', 1), ('2', $(pg -d burrow -c "SELECT id FROM core.users WHERE name = 'Sam'")), ('3', 2), ('4', $(pg -d burrow -c "SELECT id FROM core.users WHERE name = 'Zoë Ångström'"))]"
is "Planner lists the portal's users by name, the one it never had included" "$(J "[u['name'] for u in d]" <"$SAVE/new/users.json")" "['Alex', 'evan', 'Robin', 'Sam', 'Zoë Ångström']"
is "with when Planner first had them, to the second" "$(J "[u['created_at'] for u in sorted(d, key=lambda u: u['name'].lower()) if u['name'] != 'Robin']" <"$SAVE/new/users.json")" \
    "$(J "[u['created_at'][:19] + 'Z' for u in sorted(d, key=lambda u: u['name'].lower())]" <"$SAVE/old/users.json")"
same_data "$SAVE/old" "$SAVE/new"
is "rows in the tables (items|attachments|dependencies|history)" "$(rows)" "14|5|5|20"
# The deleted come back as they were.
api POST /planner/api/items/$DOOMED/restore >"$SAVE/doomed.new.json"
eq "a deleted project is restored as it was" "$SAVE/doomed.json" "$SAVE/doomed.new.json" updated_at
api GET /planner/api/items/$T8 >"$SAVE/doomed-task.new.json"
eq "and its task with it, attachment and all" "$SAVE/doomed-task.json" "$SAVE/doomed-task.new.json" updated_at
is "that attachment's bytes" "$(curl -sk -b "$JAR" "$P/planner/api/attachments/$(J "d['attachments'][0]['id']" <"$SAVE/doomed-task.new.json")" | sha)" "$(sha <"$SAVE/notes.txt")"
is "a deleted attachment is restored" "$(code -b "$JAR" -X POST "$P/planner/api/attachments/$GONE_ATT/restore" -H "Origin: $P")" 200
is "with its bytes" "$(curl -sk -b "$JAR" "$P/planner/api/attachments/$GONE_ATT" | sha)" "$(sha <"$SAVE/gone.txt")"
is "the big one, once more, against the file it was uploaded from" "$(curl -sk -b "$JAR" "$P/planner/api/attachments/$(J "[a['id'] for a in d['$T4'] if a['name'] == 'big.bin'][0]" <"$SAVE/new/attachments-all.json")" | sha)" "$(sha <"$SAVE/big.bin")"
# Put back, so that what 2.0 holds is again what the file holds.
api DELETE /planner/api/items/$DOOMED >/dev/null; api DELETE /planner/api/attachments/$GONE_ATT >/dev/null
# An item of 2.0's own, for the changes made further down: what came from
# the file stays as it came.
is "new items carry on where the keys and ids stopped" "$(api POST /planner/api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"made in 2.0\"}" | J "(d['id'], d['key'])")" "(15, 'T-10')"
OWN=15

echo "  -- the SQLite file"
copy=$(ls /var/lib/planner/backups/planner-pre-burrow-*.db 2>/dev/null | tail -n 1)
is "two copies in the backup directory now (the failed attempt's and this one's)" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db 2>/dev/null | wc -l)" 2
ck "the file is where it was, and is byte for byte the copy taken before the move" cmp "$DBF" "$copy"
ck "and so is its write-ahead log" cmp "$DBF-wal" "$copy-wal"
is "it still has its rows" "$(file_rows)" "14|5|5|20"
is "the copy is the service's alone" "$(mode "$copy")" "planner:planner 600"
has "a note beside the file says where its data went" "$(cat "$MARKER" 2>/dev/null)" 'was moved into PostgreSQL'
file_after_move=$(file_sum)

echo "  -- the service"
is "the unit runs as" "$(ps -o user= -p "$(cat /run/fake-systemd/pid/planner.service)" | tr -d ' ')" planner
is "the socket's directory" "$(mode /run/planner)" "planner:planner 750"
is "the socket" "$(mode /run/planner/planner.sock)" "planner:planner 660"
has "user burrow is in group planner" "$(id -nG burrow)" '(^| )planner( |$)'
has "the service says where it listens" "$(last_start)" "planner $NVRE \\(rehearsal\\) listening on unix:/run/planner/planner\\.sock \\(schema planner\\)"
hasnt "it had nothing to migrate (the move made the tables)" "$(last_start)" 'applied schema migration'
ck "the old port is closed" closed
is "the tables are in schema planner, owned by role planner" "$(pg -d burrow -c "SELECT DISTINCT schemaname || '/' || tableowner FROM pg_tables WHERE schemaname NOT IN ('core', 'pg_catalog', 'information_schema')")" "planner/planner"
is "nothing of Planner's landed in public" "$(pg -d burrow -c "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'")" 0
has "the 1.8 binary is kept for the way back" "$(/usr/local/bin/planner.pre-burrow -version 2>&1)" "^planner $OV "
ck "and is not what a failed start would fall back on" test ! -e /usr/local/bin/planner.prev
ck "the staged binary is gone" test ! -e /usr/local/bin/planner.migrating
is "planner.env is new: root's, readable by the service" "$(mode "$ENVF")" "root:planner 640"
hasnt "and sets nothing of 1.x's" "$(cat "$ENVF")" '^[[:space:]]*PLANNER_(ADDR|DB)='
is "the old one is kept, root's alone" "$(mode "$ENVF.pre-burrow")" "root:root 600"
is "as it was" "$(sha <"$ENVF.pre-burrow")" "$env_before"
has "the registry entry opens the API to tokens" "$(cat /etc/burrow/apps.d/planner.conf)" '^TOKEN_PATHS="/api/"$'
has "and has its place in the launcher" "$(cat /etc/burrow/apps.d/planner.conf)" '^ORDER=20$'
has "and this checkout as the one to update from" "$(cat /etc/burrow/apps.d/planner.conf)" "^REPO=\"$REPO\"$"
ck "the icon is beside it" test -s /etc/burrow/apps.d/planner.svg
is "no scratch directory is left" "$(ls -d /var/tmp/planner-move.* 2>/dev/null | wc -l)" 0

echo "  -- through the portal: a session"
is "/planner/api/me is the logged-in user" "$(api GET /planner/api/me | J "(d['user']['name'], d['user']['is_admin'])")" "('evan', True)"
is "/planner/api/version" "$(api GET /planner/api/version | J "d['version']")" "$NV"
page=$(api GET /planner/)
has "the page" "$page" '<title>[^<]*Planner'
[[ -z "${REHEARSE_VERBOSE:-}" ]] || { echo "---- the page"; head -n 40 <<<"$page" | cut -c1-160; echo "----"; }
is "the page's status" "$(code -b "$JAR" "$P/planner/")" 200
for f in _ui/css/tokens.css _ui/css/base.css _ui/js/shell.js; do
    is "/planner/$f" "$(code -b "$JAR" "$P/planner/$f")" 200
done
# Every file the page names (its own and Burrow's, by their versioned addresses).
named=$(grep -Eo '(href|src)="[^":]+\.(css|js)(\?v=[0-9a-f]+)?"' <<<"$page" | cut -d'"' -f2 | sed 's|^\./||' | sort -u)
bad=""
for f in $named; do [[ $(code -b "$JAR" "$P/planner/$f") == 200 ]] || bad+=" $f"; done
ck "the page names its files, Burrow's among them" test "$(wc -w <<<"$named")" -ge 10 -a "$(grep -c '^_ui/' <<<"$named")" -ge 3
is "every one of the $(wc -w <<<"$named") files the page names is served" "$bad" ""
is "the launcher has its title, its place and its icon" "$(api GET /api/session | J "[(a['title'], a['href'], a['icon'][:4]) for a in d['apps']]")" "[('Planner', '/planner/', '<svg')]"
is "another user's preferences are not a session's to read" "$(code -b "$JAR" "$P/planner/api/users/2/prefs")" 403
is "the users are the portal's to add" "$(code -b "$JAR" -X POST "$P/planner/api/users" -H "Origin: $P" -H 'Content-Type: application/json' -d '{"name":"x"}')" 405

echo "  -- through the portal: an API token (the Android app)"
is "the token on /planner/api/items" "$(tok GET /planner/api/items | J "len(d)")" 12
is "a token is nobody: /planner/api/me" "$(code "$P/planner/api/me" -H "Authorization: Bearer $TOKEN")" 401
is "it writes too" "$(tok PATCH "/planner/api/items/$OWN" '{"description":"from the phone"}' | J "d['description']")" "from the phone"
tok PATCH "/planner/api/items/$OWN" '{"description":""}' >/dev/null
is "it uploads an attachment" "$(curl -sk -o /dev/null -w '%{http_code}' -X POST "$P/planner/api/items/$OWN/attachments" -H "Authorization: Bearer $TOKEN" -F "file=@$SAVE/notes.txt;type=text/plain")" 201
tok DELETE "/planner/api/attachments/$(tok GET /planner/api/items/$OWN/attachments | J "d[0]['id']")" >/dev/null
# The event stream: open with the token, then a change made by the session.
(curl -sk -N -m 4 -D "$SAVE/events.head" -o "$SAVE/events.body" "$P/planner/api/events" -H "Authorization: Bearer $TOKEN" &) ; sleep 1.5
api PATCH "/planner/api/items/$OWN" '{"description":"seen on the stream"}' >/dev/null
api PATCH "/planner/api/items/$OWN" '{"description":""}' >/dev/null
sleep 3
has "the token opens the event stream" "$(head -n 1 "$SAVE/events.head")" ' 200'
has "as a stream" "$(cat "$SAVE/events.head")" '^[Cc]ontent-[Tt]ype: text/event-stream'
has "which starts at once" "$(head -n 1 "$SAVE/events.body")" '^retry: 2000'
has "and carries the change as it happens" "$(cat "$SAVE/events.body")" '^data: .*item'
is "the token opens no page" "$(code "$P/planner/" -H 'Accept: text/html' -H "Authorization: Bearer $TOKEN")" 303
is "nor the page's files" "$(code "$P/planner/js/app.js" -H "Authorization: Bearer $TOKEN")" 401
is "nor the portal's own API" "$(code "$P/api/users" -H "Authorization: Bearer $TOKEN")" 401

echo "  -- through the portal: nobody"
is "the API without a session or token" "$(code "$P/planner/api/items")" 401
is "the event stream" "$(code -m 3 "$P/planner/api/events")" 401
is "an attachment" "$(code "$P/planner/api/attachments/1")" 401
is "a token that is not one" "$(code "$P/planner/api/items" -H 'Authorization: Bearer 0123456789abcdef0123456789abcdef')" 401
is "the page goes to the login" "$(curl -sk -o /dev/null -w '%{http_code} %{redirect_url}' "$P/planner/" -H 'Accept: text/html')" "303 $P/?next=%2Fplanner%2F"
is "the socket is not for everyone" "$(runuser -u postgres -- curl -s -o /dev/null -w '%{http_code}' --unix-socket /run/planner/planner.sock http://x/api/items 2>/dev/null)" 000

echo "  -- a new user's first password"
SAM_NEW=$(J "d['$SAM']" <"$SAVE/users.map")
is "the login page shows Sam as having none" "$(curl -sk "$P/api/session" | J "[u['has_password'] for u in d['users'] if u['name'] == 'Sam']")" "[False]"
is "logging in without one is refused" "$(code -c "$JAR2" -X POST "$P/api/auth/login" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"user_id\":$SAM_NEW,\"password\":\"\"}")" 401
is "Sam chooses one, and is logged in" "$(curl -sk -b "$JAR2" -c "$JAR2" -X POST "$P/api/auth/first-password" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"user_id\":$SAM_NEW,\"password\":\"sams-own-password\"}" | J "d['user']['name']")" Sam
is "in Planner too" "$(curl -sk -b "$JAR2" "$P/planner/api/me" | J "(d['user']['id'], d['user']['name'], d['user']['is_admin'])")" "($SAM_NEW, 'Sam', False)"
curl -sk -b "$JAR2" "$P/planner/api/users/$SAM_NEW/prefs" >"$SAVE/sam-prefs.json"
eq "with the preferences Sam had in 1.8" "$SAVE/old/prefs-$SAM.json" "$SAVE/sam-prefs.json" history
is "and the scratch pad" "$(curl -sk -b "$JAR2" "$P/planner/api/users/$SAM_NEW/scratch" | J "d['text']")" "Sam: call the insurer"
api DELETE /planner/api/items/$OWN >/dev/null
is "nobody chooses it a second time" "$(code -X POST "$P/api/auth/first-password" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"user_id\":$SAM_NEW,\"password\":\"someone-elses\"}")" 409
is "the portal's users now" "$(core_users)" "evan*+,Alex,Robin,Sam+,Zoë Ångström"

# ------------------------------------------------------------------ 5. again
step "5. both installers a second time"
before_rows=$(rows)
(cd "$BURROW_REPO" && deploy/install.sh "$BURROW_BIN") >"$LOG" 2>&1
is "Burrow's installer exits 0" "$?" 0
ck "the portal answers" wait_for "$P/api/version"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 3)"
is "install.sh exits 0" "$rc" 0
[[ $rc == 0 ]] || show_log "install.sh, second run" 60
out=$(cat "$LOG")
hasnt "nothing is moved a second time" "$out" 'moving it behind Burrow|importing the data|converting /etc'
is "migrate-to-burrow.sh --check finds nothing" "$(cd "$REPO" && deploy/migrate-to-burrow.sh --check >/dev/null 2>&1; echo $?)" 1
has "run by hand, it says so" "$(cd "$REPO" && deploy/migrate-to-burrow.sh 2>&1)" 'Nothing to migrate'
ck "planner.service is running" systemctl is-active planner
is "the rows are all there" "$(rows)" "$before_rows"
is "the SQLite file is untouched" "$(file_sum)" "$file_after_move"
is "still two copies in the backup directory" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db | wc -l)" 2
is "one planner.env.pre-burrow" "$(ls "$ENVF".pre-burrow* | wc -l)" 1
has "the 1.8 binary is still kept" "$(/usr/local/bin/planner.pre-burrow -version 2>&1)" "^planner $OV "
ck "the same binary again leaves no .prev" test ! -e /usr/local/bin/planner.prev
login
is "Planner is on the launcher and up" "$(on_launcher)" "[True]"
is "the session's items" "$(api GET /planner/api/items | J "len(d)")" 11
is "the token still works" "$(tok GET /planner/api/items | J "len(d)")" 11
is "Sam's password still does" "$(code -X POST "$P/api/auth/login" -H "Origin: $P" -H 'Content-Type: application/json' -d "{\"user_id\":$SAM_NEW,\"password\":\"sams-own-password\"}")" 200
save_new "$SAVE/new2" "$SAVE/old"
same_data "$SAVE/old" "$SAVE/new2"

step "5b. the SQLite file written to since the move (another program opened it): the installer carries on"
# What stopped an upgrade of a machine in use, up to 2.1.2: the file newer than the note beside it.
touch "$DBF"
ck "the file is newer than the note beside it" test "$DBF" -nt "$MARKER"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 4)"
is "install.sh exits 0" "$rc" 0
[[ $rc == 0 ]] || show_log "install.sh, the file touched" 60
out=$(cat "$LOG")
hasnt "it does not stop to ask which data" "$out" 'written to after|can carry on with one or the other'
hasnt "nothing is moved" "$out" 'moving it behind Burrow|importing the data|converting /etc'
ck "planner.service is running" systemctl is-active planner
is "the rows are all there" "$(rows)" "$before_rows"
is "still two copies in the backup directory" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db | wc -l)" 2

# ------------------------------------------------------------------ 6. back and forth
# back: the way back to 1.8, as the README has it.
back() {
    (cd "$REPO" && deploy/uninstall.sh) >"$LOG" 2>&1
    is "uninstall.sh (without --purge) exits 0" "$?" 0
    has "it says what it kept" "$(cat "$LOG")" 'Kept: Planner.s data \(schema "planner" of the PostgreSQL database "burrow"\)'
    ck "the unit is gone" test ! -e /etc/systemd/system/planner.service
    ck "the binaries are gone" bash -c '! ls /usr/local/bin/planner* 2>/dev/null | grep -q .'
    ck "Planner is off the portal's registry" bash -c '! ls /etc/burrow/apps.d/planner.* 2>/dev/null | grep -q .'
    is "the schema is kept, with its rows" "$(rows)" "$1"
    ck "the configuration is kept" test -f "$ENVF"
    ck "the SQLite file is kept" test -f "$DBF"
    ck "the system user is kept" getent passwd planner
    install -m 0644 "$(ls "$ENVF".pre-burrow* | head -n 1)" "$ENVF"
    (cd "$OLD" && deploy/install.sh "$OLD_BIN") >"$LOG" 2>&1; rc=$?
    is "the $OV installer exits 0" "$rc" 0
    [[ $rc == 0 ]] || { show_log "the $OV installer, on the way back" 40; journalctl -u planner -n 20; }
    ck "Planner $OV answers on its old port" wait_for "$O/api/version"
    is "it is $OV" "$(old GET /api/version | J "d['version']")" "$OV"
}
step "6a. the way back: uninstall.sh, the old planner.env, the $OV installer"
back "$before_rows"
is "1.8 serves what it had at the move" "$(old GET /api/items | sha)" "$(sha <"$SAVE/old/items.json")"
is "the users it had" "$(old GET /api/users | J "[u['name'] for u in d]")" "['Alex', 'Evan', 'Sam', 'Zoë Ångström']"
is "an attachment, from the file" "$(curl -s "$O/api/attachments/$(J "[a['id'] for a in d['$T4'] if a['name'] == 'big.bin'][0]" <"$SAVE/old/attachments-all.json")" | sha)" "$(sha <"$SAVE/big.bin")"
login
is "the portal's launcher no longer has Planner" "$(api GET /api/session | J "[a['name'] for a in d['apps']]")" "[]"
is "and passes nothing on to it" "$(code -b "$JAR" "$P/planner/api/items")" 404

step "6b. forward again, after 1.8 was used: with what Burrow's database has (the file was moved, and is not looked at again)"
BACK1=$(old POST /api/items "{\"type\":\"task\",\"parent_id\":$FIN,\"title\":\"made in 1.8, after going back\",\"owner_id\":$SAM}" | oid)
is "an item is made in 1.8" "$BACK1" 15
ck "the file is newer than the note beside it" test "$DBF" -nt "$MARKER" -o "$DBF-wal" -nt "$MARKER"
note_before=$(sha <"$MARKER")
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 5)"
is "install.sh exits 0" "$rc" 0
[[ $rc == 0 ]] || { show_log "install.sh, forward again" 60; journalctl -u planner -n 30; }
out=$(cat "$LOG")
hasnt "it does not stop to ask which data" "$out" 'written to after|can carry on with one or the other'
hasnt "no data is moved" "$out" 'importing the data'
is "the note is as it was" "$(sha <"$MARKER")" "$note_before"
has "planner.env is converted again, the first copy kept" "$out" 'the old one is kept as /etc/planner/planner.env.pre-burrow\.[0-9TZ]+\)'
is "two kept planner.env now" "$(ls "$ENVF".pre-burrow* | wc -l)" 2
ck "planner.service is running" systemctl is-active planner
ck "the old port is closed again" closed
has "it is 2.0" "$(last_start)" "planner $NVRE \\(rehearsal\\) listening on unix:/run/planner/planner\\.sock"
has "the 1.8 binary is kept again" "$(/usr/local/bin/planner.pre-burrow -version 2>&1)" "^planner $OV "
ck "and is not the fallback" test ! -e /usr/local/bin/planner.prev
login
is "Planner is back on the launcher" "$(on_launcher)" "[True]"
is "with what the first move brought (not what 1.8 was given since)" "$(api GET /planner/api/items | J "(len(d), [i['id'] for i in d if i['id'] == $BACK1])")" "(11, [])"
is "the token works again" "$(tok GET /planner/api/items | J "len(d)")" 11
is "the rows" "$(rows)" "$before_rows"

step "6c. back once more, and forward with the file as 1.8 left it (empty the schema, remove the note)"
back "$before_rows"
is "1.8 has what it was given since" "$(old GET /api/items | J "[i['title'] for i in d if i['id'] == $BACK1]")" "['made in 1.8, after going back']"
old PATCH /api/items/$BACK1 '{"status":"in-progress"}' >/dev/null
old PUT /api/users/$ALEX/scratch '{"text":"Alex, back in 1.8"}' >/dev/null
save_old "$SAVE/old3"
# As the README has it: the schema emptied, the note removed, then the installer.
pg -d burrow -c 'DROP SCHEMA planner CASCADE' -c 'CREATE SCHEMA planner AUTHORIZATION planner' >/dev/null 2>&1
rm -f "$MARKER"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 6)"
is "install.sh exits 0" "$rc" 0
[[ $rc == 0 ]] || { show_log "install.sh, importing again" 80; journalctl -u planner -n 30; }
out=$(cat "$LOG")
has "the file is imported again" "$out" 'everything arrived: 15 items, 5 attachments, 5 dependencies, 2[0-9] status changes, as the file has them'
has "everyone is matched this time" "$out" '2 +Sam +-> +[0-9]+ +Sam +\(matched\)'
hasnt "nobody is added, and nobody is told to choose a password" "$out" 'added, without a password'
is "the portal's users are who they were (Sam with the password chosen)" "$(core_users)" "evan*+,Alex,Robin,Sam+,Zoë Ångström"
is "Alex still has the portal's colour" "$(pg -d burrow -c "SELECT color FROM core.users WHERE name = 'Alex'")" "#112233"
ck "planner.service is running" systemctl is-active planner
ck "the old port is closed" closed
login
is "Planner is on the launcher" "$(on_launcher)" "[True]"
save_new "$SAVE/new3" "$SAVE/old3"
is "the item made in 1.8 after going back is there" "$(J "[i['title'] for i in d if i['id'] == $BACK1]" <"$SAVE/new3/items.json")" "['made in 1.8, after going back']"
same_data "$SAVE/old3" "$SAVE/new3"
is "three copies in the backup directory" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db | wc -l)" 3
ck "the file is byte for byte the newest copy" cmp "$DBF" "$(ls /var/lib/planner/backups/planner-pre-burrow-*.db | tail -n 1)"
ck "the note is beside the file again" test -s "$MARKER"
is "migrate-to-burrow.sh --check finds nothing" "$(cd "$REPO" && deploy/migrate-to-burrow.sh --check >/dev/null 2>&1; echo $?)" 1

step "6d. a file never moved, and a schema with items: the installer will not choose"
rm -f "$MARKER"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 7)"
out=$(cat "$LOG")
is "install.sh stops" "$rc" 1
has "it says why" "$out" 'is a Planner 1.x database that was never moved, and schema planner of database burrow already holds 15 item'
ck "Planner 2.0 goes on running" systemctl is-active planner
is "with its rows" "$(rows | cut -d'|' -f1)" 15
is "and its answers" "$(api GET /planner/api/items | J "len(d)")" 12
touch "$MARKER"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 8)"
is "with the choice made (the note), install.sh exits 0" "$rc" 0
is "and nothing was moved" "$(rows | cut -d'|' -f1)" 15

# ------------------------------------------------------------------ 7. purge
step "7. deploy/uninstall.sh --purge"
out=$(cd "$REPO" && echo no | deploy/uninstall.sh --purge 2>&1); rc=$?
is "not confirmed: it stops" "$rc" 1
has "and says so" "$out" 'not confirmed; nothing more was deleted'
has "having said what it would delete, and what not" "$out" 'The Planner 1.x SQLite file /var/lib/planner/planner.db is NOT deleted'
is "the schema is still there, with its rows" "$(rows | cut -d'|' -f1)" 15
ck "and /etc/planner" test -d /etc/planner
out=$(cd "$REPO" && echo planner | deploy/uninstall.sh --purge 2>&1); rc=$?
is "confirmed: it exits 0" "$rc" 0
[[ $rc == 0 ]] || echo "$out" | tail -n 20
is "the schema is gone" "$(pg -d burrow -c "SELECT count(*) FROM pg_namespace WHERE nspname = 'planner'")" 0
is "the database role is gone" "$(pg -c "SELECT count(*) FROM pg_roles WHERE rolname = 'planner'")" 0
ck "/etc/planner is gone" test ! -e /etc/planner
ck "the system user is gone" bash -c '! getent passwd planner'
ck "and its group" bash -c '! getent group planner'
hasnt "user burrow is in no group planner" "$(id -nG burrow)" '(^| )planner( |$)'
ck "the unit and the binaries are gone" bash -c '! ls /etc/systemd/system/planner.service /usr/local/bin/planner* 2>/dev/null | grep -q .'
is "the 1.x SQLite file is kept, root's" "$(mode "$DBF")" "root:root 600"
is "with its rows" "$(file_rows)" "15|5|5|$(cut -d'|' -f4 <<<"$(file_rows)")"
ck "the backups are gone" test ! -e /var/lib/planner/backups
is "Burrow's users are all still there" "$(core_users)" "evan*+,Alex,Robin,Sam+,Zoë Ångström"
ck "the portal is still running" systemctl is-active burrow
login
is "with an empty launcher" "$(api GET /api/session | J "[a['name'] for a in d['apps']]")" "[]"
is "the token opens nothing any more" "$(code "$P/planner/api/items" -H "Authorization: Bearer $TOKEN")" 404

step "7b. a new installation, on the machine the purge left"
(cd "$REPO" && deploy/install.sh "$NEW_BIN") >"$LOG" 2>&1; rc=$?
said "deploy/install.sh (run 9)"
is "install.sh exits 0" "$rc" 0
[[ $rc == 0 ]] || { show_log "install.sh, new installation" 60; journalctl -u planner -n 30; }
out=$(cat "$LOG")
hasnt "the file left behind is not imported (its note says it was moved)" "$out" 'moving it behind Burrow'
ck "planner.service is running" systemctl is-active planner
has "the service made its tables itself" "$(last_start)" 'applied schema migration'
is "planner.env is the example: root's, readable by the service" "$(mode "$ENVF")" "root:planner 640"
is "the state directory is the service's alone" "$(mode /var/lib/planner)" "planner:planner 700"
login
is "Planner is on the launcher" "$(on_launcher)" "[True]"
is "and empty" "$(api GET /planner/api/items)" "[]"
is "it lists the portal's users" "$(api GET /planner/api/users | J "[u['name'] for u in d]")" "['Alex', 'evan', 'Robin', 'Sam', 'Zoë Ångström']"
is "an item is made" "$(api POST /planner/api/items '{"type":"project","title":"A new start"}' | J "(d['id'], d['key'])")" "(1, 'P-1')"
out=$(cd "$REPO" && echo planner | deploy/uninstall.sh --purge 2>&1)
is "and purged again" "$?" 0
is "the schema is gone" "$(pg -d burrow -c "SELECT count(*) FROM pg_namespace WHERE nspname = 'planner'")" 0
ck "the 1.x SQLite file is still kept" test -f "$DBF"

echo
echo "$CHECKS checks, $VALUES values compared between 1.8 and 2.0; $FAILS failed"
exit $((FAILS > 250 ? 250 : FAILS))
