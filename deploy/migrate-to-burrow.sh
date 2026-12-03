#!/usr/bin/env bash
# Move a Planner 1.x installation behind Burrow (Planner 2.0).
#
# Planner 1.x kept everything in one SQLite file (/var/lib/planner/planner.db),
# served plain HTTP itself on a port, to anyone who could reach it, and had a
# list of names of its own for users. From 2.0 its tables are a schema of
# Burrow's PostgreSQL database, its users are Burrow's, and the portal does
# the HTTPS and the logging in.
#
# deploy/install.sh runs this once, when it finds a 1.x installation; it can
# also be run by hand, as root. It does whatever of the following is still
# to do, and nothing when there is nothing left:
#
#   The data (with the service stopped)
#     1. copies the SQLite file (with its write-ahead log, which holds what
#        the service had not yet written into the file) to
#        /var/lib/planner/backups/planner-pre-burrow-<UTC time>.db. The file
#        itself is never changed or moved: it is the way back.
#     2. creates Planner 2.0's tables in schema "planner" of database
#        "burrow" (`planner migrate`, as the service's own user), and copies
#        the file's data into them (`planner import-sqlite`, as PostgreSQL's
#        superuser, in one transaction): users are matched to Burrow's by
#        name, whatever the case, and the ones Burrow lacks are added, with
#        their colour and no password; every row keeps its id.
#     3. checks that what arrived is what the file has, and leaves a note
#        beside the file (planner.db.moved-to-burrow) saying where its data
#        went.
#     If anything fails, the schema in "burrow" is emptied again, nobody has
#     been added to Burrow, the old service is started as it was, and
#     nothing has changed. The script says which of these it did, and what
#     is left to do by hand if one could not be done.
#
#   The configuration
#     4. writes a new /etc/planner/planner.env (the old one is kept as
#        planner.env.pre-burrow). Nothing is carried over: 1.x had two
#        settings, the port and the SQLite file's path, and neither means
#        anything to 2.0.
#
# Usage (as root):
#   deploy/migrate-to-burrow.sh --binary PATH   # do what is still to do, with the Planner 2 binary at PATH
#   deploy/migrate-to-burrow.sh                 # the same, with /usr/local/bin/planner (when that is 2.x already)
#   deploy/migrate-to-burrow.sh --check         # exit 0 if there is something to do (and say what), 1 if not,
#                                               # 3 if it will not choose (see below)
#
# What it will not do is choose between two sets of data. When the SQLite
# file and Planner's schema in Burrow's database could both be the one in
# use (the file was never moved and the schema already holds items), it
# changes nothing, says so and how to pick one, and exits 3.
#
# Once the note is beside the file, the file is done with: the data in use
# is what Burrow's database has, whatever happens to the file afterwards (it
# is not looked at again; a 1.x that was gone back to and wrote to it, or
# another program that opened it, changes nothing here). To import it a
# second time instead, empty Planner's schema and remove the note (README,
# "Upgrading from 1.x").
#
# Going back to 1.x afterwards: README, "Upgrading from 1.x". In short:
# deploy/uninstall.sh, put planner.env.pre-burrow back as planner.env if
# there is one, and run the installer of a v1.8.0 checkout. The SQLite file
# is as it was at the moment of the move.
#
# MIGRATE_LEGACY_FILE names the SQLite file when it is not where the 1.x
# configuration says (PLANNER_DB in planner.env or in the unit; by default
# /var/lib/planner/planner.db).
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY_DIR="$REPO_DIR/deploy"

SVC_USER=planner
UNIT=planner.service
UNIT_FILE=/etc/systemd/system/planner.service
ENV_DIR=/etc/planner
ENV_DST=$ENV_DIR/planner.env
ENV_OLD=$ENV_DIR/planner.env.pre-burrow
BIN=/usr/local/bin/planner
STAGED=$BIN.migrating                           # the 2.0 binary, where both users below can run it
STATE_DIR=/var/lib/planner

TARGET_DB=${MIGRATE_TARGET_DB:-burrow}          # Burrow's
SCHEMA=${MIGRATE_SCHEMA:-planner}               # Planner's schema in it
ROLE=${MIGRATE_ROLE:-planner}                   # who owns Planner's schema
BACKUP_DIR=${MIGRATE_BACKUP_DIR:-$STATE_DIR/backups}
DB_URL="postgres:///$TARGET_DB?host=/var/run/postgresql"

MODE=all
NEW_BIN=""
while [[ $# -gt 0 ]]; do
    case $1 in
        --check) MODE=check ;;
        --binary) [[ $# -ge 2 ]] || { echo "migrate-to-burrow.sh: --binary takes the path of the Planner 2 binary" >&2; exit 2; }
                  NEW_BIN=$2; shift ;;
        *) echo "usage: $0 [--check] [--binary PATH]" >&2; exit 2 ;;
    esac
    shift
done

log()  { echo "==> $*"; }
warn() { echo "migrate-to-burrow.sh: warning: $*" >&2; }
die()  { echo "migrate-to-burrow.sh: $*" >&2; exit 1; }

# These names are written into SQL as they are: plain identifiers only.
for name in "$TARGET_DB" "$SCHEMA" "$ROLE"; do
    [[ "$name" =~ ^[a-z_][a-z0-9_]{0,62}$ ]] || die "'$name' is not a plain lower-case database, schema or role name"
done

# PostgreSQL's tools as its superuser.
as_pg() { runuser -u postgres -- "$@"; }
q() { as_pg env PGOPTIONS='-c client_min_messages=warning' psql -X -v ON_ERROR_STOP=1 -tA "$@"; }

# env_get FILE KEY: the last uncommented KEY= line's value, quotes removed.
env_get() {
    [[ -f "$1" ]] || return 0
    grep -E "^[[:space:]]*$2=" "$1" 2>/dev/null | tail -n1 | cut -d= -f2- | tr -d '"'"'" || true
}

# ---------------------------------------------------------------- what is there to do

# Where Planner 1.x keeps its SQLite file: what its configuration says, else
# what its unit says, else the default. (A relative path is relative to the
# 1.x unit's working directory.)
legacy_file() {
    local f=${MIGRATE_LEGACY_FILE:-}
    [[ -n "$f" ]] || f=$(env_get "$ENV_DST" PLANNER_DB)
    if [[ -z "$f" && -f "$UNIT_FILE" ]]; then
        f=$(sed -n 's/^Environment=PLANNER_DB=//p' "$UNIT_FILE" | tail -n1 | tr -d '"'"'")
    fi
    [[ -n "$f" ]] || f=$STATE_DIR/planner.db
    [[ "$f" == /* ]] || f=$STATE_DIR/$f
    printf '%s\n' "$f"
}
LEGACY_FILE=$(legacy_file)
# " (1.x)" when the installed unit is Planner 1.x's (it names the SQLite
# file), for the messages about stopping and starting it.
OLD=""
if grep -qs '^Environment=PLANNER_DB=' "$UNIT_FILE"; then OLD=" (1.x)"; fi
MARKER=$LEGACY_FILE.moved-to-burrow

# A SQLite database, by the 16 bytes every one begins with.
is_sqlite() { [[ -f "$1" && ! -L "$1" ]] && [[ "$(head -c 15 "$1" 2>/dev/null | tr -d '\0')" == "SQLite format 3" ]]; }

pg_reachable() { command -v psql >/dev/null && q -d postgres -c 'SELECT 1' >/dev/null 2>&1; }

# How many items Planner's schema in Burrow's database holds: "" when it has
# no Items table (or there is no such database, or no PostgreSQL to ask).
target_items() {
    pg_reachable || return 0
    [[ $(q -d postgres -c "SELECT 1 FROM pg_database WHERE datname = '$TARGET_DB'") == 1 ]] || return 0
    [[ $(q -d "$TARGET_DB" -c "SELECT to_regclass('$SCHEMA.items') IS NOT NULL") == t ]] || return 0
    q -d "$TARGET_DB" -c "SELECT count(*) FROM $SCHEMA.items"
}

# The 1.x SQLite file is there and its data is not in Burrow's database yet:
# no note beside it says it was moved, and Planner's schema holds no items.
need_database() {
    is_sqlite "$LEGACY_FILE" || return 1
    [[ ! -e "$MARKER" ]] || return 1
    local n; n=$(target_items)
    [[ -z "$n" || "$n" == 0 ]]
}

# The file and the schema could both be the data in use; which, is not this
# script's to decide. Prints why (nothing when there is no such doubt: a
# file with the note beside it was moved, and is not looked at again).
conflict() {
    is_sqlite "$LEGACY_FILE" || return 0
    [[ ! -e "$MARKER" ]] || return 0
    local n; n=$(target_items)
    [[ -n "$n" && "$n" != 0 ]] || return 0
    echo "$LEGACY_FILE is a Planner 1.x database that was never moved, and schema $SCHEMA of database $TARGET_DB already holds $n item(s)."
}

# refuse WHY: say it, and the two ways on; exit 3 with nothing changed.
refuse() {
    cat >&2 <<EOF
migrate-to-burrow.sh: $1
    Planner 2 can carry on with one or the other, not both, and nothing has been changed. Choose:
      - what is in Burrow's database (the file's data is left behind, the file kept):
            sudo touch $MARKER
      - the file as it is now (what is in Planner's schema in Burrow's database is DELETED):
            sudo -u postgres psql $TARGET_DB -c 'DROP SCHEMA $SCHEMA CASCADE' -c 'CREATE SCHEMA $SCHEMA AUTHORIZATION $ROLE'
            sudo rm -f $MARKER
    then run deploy/install.sh again.
EOF
    exit 3
}

# The environment file is 1.x's: it has the SQLite file's path (set, or
# commented out as 1.x's example had it, which is what an installation
# nobody configured has), or a TCP address to listen on.
need_env() {
    [[ -f "$ENV_DST" ]] || return 1
    local addr
    grep -qE '^[[:space:]]*#?[[:space:]]*PLANNER_DB=' "$ENV_DST" && return 0
    addr=$(env_get "$ENV_DST" PLANNER_ADDR)
    [[ -z "$addr" || "$addr" == unix:* ]] || return 0
    return 1
}

why=$(conflict)
[[ -z "$why" ]] || refuse "$why"

if [[ $MODE == check ]]; then
    found=1
    if need_database; then echo "to move: the Planner 1.x database $LEGACY_FILE (into schema $SCHEMA of database $TARGET_DB)"; found=0; fi
    if need_env; then echo "to convert: $ENV_DST (it is Planner 1.x's: a port to listen on, a SQLite path)"; found=0; fi
    exit $found
fi

[[ $EUID -eq 0 ]] || die "must be run as root (try: sudo $0)"

# ---------------------------------------------------------------- the data

WORK=""
was_active=0   # 1 when this script stopped the running 1.x service
moving=0       # 1 while Planner's schema in the target database may be half filled
db_started=0   # 1 once the move of the data has begun ...
db_done=0      # ... and 1 once it is complete (the import committed and checked)
config_started=0   # 1 once the configuration (the environment file) is being converted

# Every way out of this script goes through here. Whatever went wrong, what
# is said last is true of the machine as it is left.
cleanup() {
    local rc=$?
    trap - EXIT
    set +e
    rm -f "$STAGED"
    if [[ $rc -ne 0 && $db_started == 1 && $db_done == 0 ]]; then
        # The move did not complete. The SQLite file was never written to,
        # and the import is one transaction (nobody was added to Burrow);
        # put back what was touched: the target schema, the service.
        local undone=1
        echo "migrate-to-burrow.sh: the move of the data did not complete; undoing it" >&2
        if [[ $moving == 1 ]]; then
            # Planner's schema back to empty, as the installer made it.
            if ! q -d "$TARGET_DB" -c "DROP SCHEMA IF EXISTS $SCHEMA CASCADE" -c "CREATE SCHEMA $SCHEMA AUTHORIZATION $ROLE" >/dev/null 2>&1; then
                undone=0
                echo "migrate-to-burrow.sh: could not empty schema $SCHEMA in database $TARGET_DB again. Before running the installer again, do it by hand:" >&2
                echo "    sudo -u postgres psql $TARGET_DB -c 'DROP SCHEMA $SCHEMA CASCADE' -c 'CREATE SCHEMA $SCHEMA AUTHORIZATION $ROLE'" >&2
            fi
        fi
        if [[ $undone == 1 ]]; then
            echo "migrate-to-burrow.sh: nothing has been moved: $LEGACY_FILE is as it was, and Burrow's database has none of it" >&2
        else
            echo "migrate-to-burrow.sh: $LEGACY_FILE is as it was" >&2
        fi
        if [[ $was_active == 1 ]]; then
            if systemctl start "$UNIT"; then
                echo "migrate-to-burrow.sh: $UNIT$OLD has been started again and serves as before" >&2
            else
                echo "migrate-to-burrow.sh: $UNIT$OLD was stopped for the move and could NOT be started again: systemctl start $UNIT; journalctl -u $UNIT" >&2
            fi
        fi
    elif [[ $rc -ne 0 && $db_done == 1 ]]; then
        # The data is over; the configuration is not (all of it). Starting
        # 1.x again now would let people enter into a file that is no longer
        # the one in use.
        echo "migrate-to-burrow.sh: the data HAS been moved into Burrow's database, but converting the configuration did not finish." >&2
        echo "    $UNIT is not running, and is deliberately left stopped: what 1.x would write now would be left behind." >&2
        echo "    Fix what the message above says and run deploy/install.sh again: it carries on from here." >&2
    elif [[ $rc -ne 0 && $config_started == 1 ]]; then
        echo "migrate-to-burrow.sh: converting Planner 1.x's configuration did not finish (the data was not touched by this run)." >&2
        echo "    Fix what the message above says and run deploy/install.sh again: it carries on from here." >&2
    fi
    [[ -z "$WORK" ]] || rm -rf "$WORK"
    exit $rc
}
trap cleanup EXIT

# The Planner 2 binary to migrate and import with.
find_binary() {
    local version
    [[ -n "$NEW_BIN" ]] || NEW_BIN=$BIN
    [[ -f "$NEW_BIN" && -x "$NEW_BIN" ]] || die "no Planner 2 binary at $NEW_BIN: pass one (--binary dist/planner), or run deploy/install.sh, which does"
    version=$("$NEW_BIN" -version 2>/dev/null || true)
    [[ "$version" =~ ^planner\ ([2-9]|[1-9][0-9]+)\. ]] \
        || die "$NEW_BIN is ${version:-not a planner binary}: moving the data takes Planner 2.0 or later (--binary PATH)"
}

# copy_db FROM TO: the SQLite file and, when there is one, its write-ahead
# log, under the same name with -wal after it (which is how SQLite finds it).
# The -shm file beside them is only an index of the log; SQLite makes it anew.
copy_db() {
    cp --no-preserve=all "$1" "$2"
    if [[ -f "$1-wal" ]]; then cp --no-preserve=all "$1-wal" "$2-wal"; fi
}

# file_counts FILE: "items|attachments|dependencies|status_history|users" of
# a copy of the SQLite file, read by something other than Planner (python3's
# sqlite3), or nothing when this machine has none.
file_counts() {
    command -v python3 >/dev/null || return 0
    python3 - "$1" 2>/dev/null <<'PY' || true
import sqlite3, sys, urllib.parse
con = sqlite3.connect("file:" + urllib.parse.quote(sys.argv[1]) + "?mode=ro", uri=True)
def n(t):
    try:
        return con.execute("SELECT COUNT(*) FROM " + t).fetchone()[0]
    except sqlite3.Error:
        return 0
print("|".join(str(n(t)) for t in ("items", "attachments", "dependencies", "status_history", "users")))
PY
}

migrate_database() {
    local ts copy before after n report

    [[ $(q -d postgres -c "SELECT 1 FROM pg_database WHERE datname = '$TARGET_DB'") == 1 ]] \
        || die "database $TARGET_DB does not exist: install Burrow first"
    [[ $(q -d "$TARGET_DB" -c "SELECT to_regclass('core.users') IS NOT NULL") == t ]] \
        || die "Burrow's Core schema is not there yet in database $TARGET_DB: the portal creates it when it first starts (systemctl start burrow; journalctl -u burrow)"
    [[ $(q -d "$TARGET_DB" -c "SELECT 1 FROM pg_namespace WHERE nspname = '$SCHEMA'") == 1 ]] \
        || die "schema $SCHEMA does not exist in database $TARGET_DB (deploy/install.sh creates it before calling this)"
    [[ $(q -d postgres -c "SELECT 1 FROM pg_roles WHERE rolname = '$ROLE'") == 1 ]] || die "database role $ROLE does not exist"
    getent passwd "$SVC_USER" >/dev/null || die "system user $SVC_USER does not exist"
    find_binary

    log "moving the Planner 1.x database $LEGACY_FILE into schema $SCHEMA of database $TARGET_DB"

    # Scratch space: root's own, and inside it a place PostgreSQL's user can
    # read and write (the copy it imports from, and the importer's own
    # working copy of that).
    # On disk (/var/tmp), not in /tmp, which on Debian 13 is memory: the file
    # holds every attachment, and two copies of it are here for a while.
    WORK=$(mktemp -d -p /var/tmp planner-move.XXXXXXXX 2>/dev/null || mktemp -d)
    # mktemp makes it root's alone, and PostgreSQL's user has to pass through
    # it to reach its own directory: passing through is all anyone else may
    # do (no listing, and root's files in it are root's alone).
    chmod 0711 "$WORK"
    mkdir -m 0700 "$WORK/pg"
    chown postgres "$WORK/pg"

    # Where the way back is kept. The directory is the service user's, so
    # nothing in it is trusted: it is not followed if it is a link, and the
    # copy is made elsewhere and only then put there.
    [[ ! -L "$BACKUP_DIR" && ! -L "$(dirname "$BACKUP_DIR")" ]] || die "$BACKUP_DIR (or the directory it is in) is a symbolic link; refusing to write the copy through it"
    [[ -d "$(dirname "$BACKUP_DIR")" ]] || install -d -m 0700 -o "$SVC_USER" -g "$SVC_USER" "$(dirname "$BACKUP_DIR")"
    [[ -d "$BACKUP_DIR" ]] || install -d -m 0700 -o "$SVC_USER" -g "$SVC_USER" "$BACKUP_DIR"
    ts=$(date -u +%Y%m%dT%H%M%SZ)
    copy=$BACKUP_DIR/planner-pre-burrow-$ts.db
    n=1
    while [[ -e "$copy" || -L "$copy" || -e "$copy-wal" || -L "$copy-wal" ]]; do
        n=$((n + 1)); copy=$BACKUP_DIR/planner-pre-burrow-$ts-$n.db
    done

    db_started=1
    if systemctl is-active --quiet "$UNIT"; then
        was_active=1
        log "stopping $UNIT$OLD; if the move does not complete it is started again"
        systemctl stop "$UNIT"
    fi

    # --- 1. the way back --------------------------------------------------------
    # One copy is taken, with the service stopped, and everything after works
    # from that copy: the file and its log are read once, together.
    log "copying $LEGACY_FILE to $copy"
    (umask 077; copy_db "$LEGACY_FILE" "$WORK/planner.db") || die "could not copy $LEGACY_FILE"
    is_sqlite "$WORK/planner.db" || die "the copy of $LEGACY_FILE is not a SQLite database"
    install -T -m 0600 -o "$SVC_USER" -g "$SVC_USER" "$WORK/planner.db" "$copy"
    if [[ -f "$WORK/planner.db-wal" ]]; then
        install -T -m 0600 -o "$SVC_USER" -g "$SVC_USER" "$WORK/planner.db-wal" "$copy-wal"
    fi
    cmp -s "$WORK/planner.db" "$copy" || die "$copy is not what was copied"
    # What the file has, counted by other means than Planner's (read-only),
    # for the check after the import.
    before=$(file_counts "$WORK/planner.db")
    rm -f "$WORK/planner.db-shm"
    # PostgreSQL's user imports from the scratch copy, which becomes its own.
    mv "$WORK/planner.db" "$WORK/pg/planner.db"
    if [[ -f "$WORK/planner.db-wal" ]]; then mv "$WORK/planner.db-wal" "$WORK/pg/planner.db-wal"; fi
    chown postgres "$WORK/pg/planner.db"*
    chmod 0600 "$WORK/pg/planner.db"*

    # --- 2. the tables, and the data into them -------------------------------------
    # The binary, where the service's user and PostgreSQL's can both run it
    # (the one handed over may be in a directory only root can enter).
    install -T -m 0755 -o root -g root "$NEW_BIN" "$STAGED"
    if [[ $(q -d "$TARGET_DB" -c "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$SCHEMA'") != 0 ]]; then
        # Tables but no items (need_database saw to that): what an earlier
        # move left when it was cut short. Start from the empty schema again.
        log "schema $SCHEMA has tables but no items (a move that was interrupted): emptying it first"
        q -d "$TARGET_DB" -c "DROP SCHEMA $SCHEMA CASCADE" -c "CREATE SCHEMA $SCHEMA AUTHORIZATION $ROLE" >/dev/null
    fi
    moving=1
    log "creating Planner 2's tables in schema $SCHEMA (planner migrate, as user $SVC_USER)"
    (cd / && runuser -u "$SVC_USER" -- "$STAGED" migrate -db "$DB_URL" -schema "$SCHEMA" -backup-dir off) \
        || die "creating the tables failed"
    [[ $(q -d "$TARGET_DB" -c "SELECT pg_get_userbyid(c.relowner) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$SCHEMA' AND c.relname = 'items'") == "$ROLE" ]] \
        || die "the tables were not created in schema $SCHEMA as role $ROLE"

    log "importing the data (planner import-sqlite, as PostgreSQL's superuser)"
    report=$WORK/import.out
    if ! (cd / && runuser -u postgres -- env TMPDIR="$WORK/pg" \
            "$STAGED" import-sqlite -from "$WORK/pg/planner.db" -db "$DB_URL" -schema "$SCHEMA" -backup-dir off) >"$report" 2>&1; then
        sed 's/^/    /' "$report" >&2
        die "the import failed"
    fi
    # What it says of files is of the scratch copy: say it of the real one.
    sed -e "s|$WORK/pg/planner.db|$LEGACY_FILE|g" -e 's/^/    /' "$report"
    added=$(grep -c '(added, without a password' "$report" || true)

    # --- 3. everything arrived ---------------------------------------------------
    # The importer's own count of what it wrote against what is in the
    # tables, and what the file has (read by other means) against both.
    after=$(q -d "$TARGET_DB" -c "SELECT (SELECT count(*) FROM $SCHEMA.items) || '|' || (SELECT count(*) FROM $SCHEMA.attachments) || '|' || (SELECT count(*) FROM $SCHEMA.dependencies) || '|' || (SELECT count(*) FROM $SCHEMA.status_history)")
    n=$(awk '$1 == "Items" || $1 == "Attachments" || $1 == "Dependencies" || $1 == "Status_History" { c[$1] = $2 }
             END { print c["Items"] "|" c["Attachments"] "|" c["Dependencies"] "|" c["Status_History"] }' "$report")
    [[ "$after" == "$n" ]] || die "the import reported items|attachments|dependencies|history as $n, but the tables hold $after"
    if [[ -z "$before" ]]; then
        log "the tables hold what the import wrote ($after: items|attachments|dependencies|history); python3 is not here to count the file's rows independently"
    else
        [[ "${before%%|*}" == "${after%%|*}" ]] \
            || die "the file has ${before%%|*} items and ${after%%|*} arrived"
        if [[ "$(cut -d'|' -f1-4 <<<"$before")" == "$after" ]]; then
            log "everything arrived: ${after%%|*} items, $(cut -d'|' -f2 <<<"$after") attachments, $(cut -d'|' -f3 <<<"$after") dependencies, $(cut -d'|' -f4 <<<"$after") status changes, as the file has them"
        else
            warn "the file has items|attachments|dependencies|history $(cut -d'|' -f1-4 <<<"$before") and $after arrived: the import's warnings above say what was left out, and why"
        fi
    fi

    moving=0
    db_done=1
    # The note beside the file: what keeps it from being moved a second time
    # (when it had no items at all, nothing else would), and tells whoever
    # finds the file what it is.
    if ! { [[ ! -L "$MARKER" ]] && cat >"$MARKER" <<EOF
The data of this Planner 1.x database was moved into PostgreSQL (database
"$TARGET_DB", schema "$SCHEMA") on $(date -u +%Y-%m-%dT%H:%M:%SZ) by Planner's
deploy/migrate-to-burrow.sh. Planner 2 does not open this file. It is kept as
the way back to 1.x (README, "Upgrading from 1.x"); a copy of it as it was
then is $copy.
EOF
    }; then
        warn "could not write $MARKER (nothing depends on it now that the items are in Burrow's database)"
    fi
    log "the data is moved. $LEGACY_FILE is untouched and no longer used; once all is well it can go:"
    echo "        sudo rm $LEGACY_FILE $LEGACY_FILE-wal $LEGACY_FILE-shm $MARKER      (a copy of it: $copy)"
}

# ---------------------------------------------------------------- the configuration

migrate_env() {
    local keep
    keep=$ENV_OLD
    [[ ! -e "$keep" ]] || keep=$ENV_OLD.$(date -u +%Y%m%dT%H%M%SZ)
    log "converting $ENV_DST (the old one is kept as $keep)"
    # The new file is made whole beside the old one, the old one copied
    # aside, and only then replaced: stopped anywhere before that last step,
    # the old file is still what is there, and a second run starts over.
    install -m 0640 -o root -g "$SVC_USER" "$DEPLOY_DIR/planner.env.example" "$ENV_DST.new"
    install -m 0600 -o root -g root "$ENV_DST" "$keep"
    install -m 0644 "$DEPLOY_DIR/planner.env.example" "$ENV_DST.example"
    mv -f "$ENV_DST.new" "$ENV_DST"
}

# ---------------------------------------------------------------- do it

did=0
moved=0
added=0        # how many users the import added to Burrow

pg_reachable || die "cannot connect to PostgreSQL as the postgres user"
if need_database; then migrate_database; did=1; moved=1; fi
if need_env; then config_started=1; migrate_env; did=1; fi

if [[ $did == 0 ]]; then
    echo "Nothing to migrate: this is not a Planner 1.x installation (any more)."
    exit 0
fi

echo
echo "Planner's move behind Burrow is prepared; deploy/install.sh now installs and starts 2.0. Afterwards:"
echo "  - Planner is at https://<the portal's name>/planner/ and on the portal's launcher. It no longer"
echo "    listens on a port of its own (a firewall rule that opened 8080 can go; old bookmarks to"
echo "    http://<server>:8080/ need the new address)."
echo "  - Everyone logs in at the portal, and is in Planner who they are there: there is no account"
echo "    to pick any more. Everyone's layout preferences and scratch pad came along with them."
if [[ $added -gt 0 ]]; then
    echo "  - $added of Planner's users were not users of Burrow and are now (the list above: \"added, without a"
    echo "    password\"). Each chooses a password at their first login. Until they have, anyone who can"
    echo "    reach the portal can do it for them: have each of them log in soon."
fi
if [[ $moved == 1 ]]; then
    echo "  - Users are added, renamed, recoloured and deleted on the portal's Users page now; Planner's"
    echo "    Settings keeps only the chip label and the assignment key."
fi
echo "  - The Android app: it needs version 1.2 or later, the new address https://<the portal's name>/planner,"
echo "    and an API token (the portal's API tokens page, for app \"planner\"; or, here:"
echo "    sudo -u burrow burrow token add -app planner -name phone). Changing the address makes the app"
echo "    start afresh from the server, so edits it had not yet sent to the old one are lost: it should"
echo "    have been synchronised BEFORE this upgrade. If it was not, see README, \"Upgrading from 1.x\"."
