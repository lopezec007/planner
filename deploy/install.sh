#!/usr/bin/env bash
# Install or upgrade Planner as a systemd service on Debian 13, behind the
# Burrow portal.
#
# Burrow has to be installed first (from its own checkout: sudo
# deploy/install.sh there): it does the HTTPS and the logging in, holds the
# database Planner's tables are a schema of, and supplies the functions
# this script is made of (/usr/local/lib/burrow/install-lib.sh).
#
# Usage (as root):
#   deploy/install.sh                  # build with the local Go toolchain
#   deploy/install.sh dist/planner     # install a prebuilt binary (e.g. from `make dist`)
#
# What it does:
#   1. creates the system user "planner", and in Burrow's database the role
#      and schema of the same name (the service logs in over the local socket
#      by peer authentication, so there is no database password);
#   2. on a machine that runs Planner 1.x (a SQLite file and a port of its
#      own): moves it behind Burrow with deploy/migrate-to-burrow.sh, once.
#      The SQLite file is copied first and left untouched;
#   3. installs the binary, the systemd unit and /etc/planner/planner.env,
#      and registers Planner with the portal (/etc/burrow/apps.d);
#   4. starts the service, which creates or upgrades its schema itself (an
#      existing one is first dumped to /var/lib/planner/backups).
#
# It installs no packages: PostgreSQL and its client tools (pg_dump, for the
# dump before a schema upgrade) came with Burrow.
#
# Idempotent: re-running upgrades the binary and unit and restarts the
# service; /etc/planner/planner.env and the data are left untouched. If the
# new binary does not start, the previous one is put back. This is also what
# Burrow's Updates page runs.
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY_DIR="$REPO_DIR/deploy"

LIB=/usr/local/lib/burrow/install-lib.sh
if [[ ! -r "$LIB" ]]; then
    echo "install.sh: Burrow is not installed on this machine ($LIB is missing)." >&2
    echo "Planner runs behind the Burrow portal from 2.0: install that first, from a checkout of the" >&2
    echo "burrow repository (sudo deploy/install.sh), then run this again. (A Planner 1.x that is" >&2
    echo "running here has not been touched.)" >&2
    exit 1
fi
# shellcheck source=/dev/null
. "$LIB"

NAME=planner
SVC_USER=planner
BIN_DST=/usr/local/bin/planner
ENV_DIR=/etc/planner
ENV_DST=$ENV_DIR/planner.env

burrow_require_root "$@"
burrow_require_burrow
for f in planner.service planner.env.example planner.conf planner.svg migrate-to-burrow.sh; do
    [[ -f "$DEPLOY_DIR/$f" ]] || die "deploy files not found in $DEPLOY_DIR (missing $f)"
done
case "$REPO_DIR" in
    *\"*|*$'\n'*) die "this checkout's path ($REPO_DIR) contains a quote or a newline; move it" ;;
esac

# --- 1. Obtain the binary ---------------------------------------------------
# First, so a build failure leaves the machine untouched.
TMP=$(mktemp -d)
migrated=0
# Stopping part-way after a 1.x installation was moved must not pass for
# "nothing happened": say where things stand.
finish() {
    local rc=$?
    rm -rf "$TMP"
    if [[ $rc -ne 0 && $migrated == 1 ]]; then
        echo "install.sh: Planner 1.x HAS been moved behind Burrow (its data is in Burrow's database, its SQLite file untouched)," >&2
        echo "    but installing 2.0 did not finish: see above. Planner may not be running. Fix the cause and run this" >&2
        echo "    installer again; it carries on from here. (Going back to 1.x instead: README, Upgrading from 1.x.)" >&2
    fi
    exit $rc
}
trap finish EXIT

if [[ $# -ge 1 ]]; then
    BIN_SRC=$1
    [[ -f "$BIN_SRC" ]] || die "prebuilt binary not found: $BIN_SRC"
    [[ -x "$BIN_SRC" ]] || die "prebuilt binary is not executable: $BIN_SRC"
    log "using prebuilt binary $BIN_SRC"
else
    BIN_SRC="$TMP/planner"
    burrow_build "$REPO_DIR" "$NAME" "$BIN_SRC"
fi
"$BIN_SRC" -version >/dev/null || die "$BIN_SRC does not run on this machine"

# The binary that is installed now, if it is Planner 1.x: it cannot run
# under the new unit, so it is not what to fall back on (see 4).
was_1x=0
if [[ -x "$BIN_DST" && "$("$BIN_DST" -version 2>/dev/null || true)" == "planner 1."* ]]; then was_1x=1; fi

# --- 2. System user, database role and schema --------------------------------
# (A machine that ran Planner 1.x has the user already, with /var/lib/planner
# as its home; that is left as it is.)
burrow_system_user "$SVC_USER" "planner service"
burrow_db_schema "$NAME"

# --- 3. A Planner 1.x installation moves in ---------------------------------
# Its SQLite file's data into the schema just made, its users into Burrow's,
# its configuration into the new shape. Done once: afterwards there is
# nothing left for --check to find.
# (Status 3: the SQLite file and the schema could both be the data in use.
# The script has said so and how to choose; nothing is installed until then.)
rc=0
"$DEPLOY_DIR/migrate-to-burrow.sh" --check || rc=$?
case $rc in
    0)  log "this machine has a Planner 1.x installation: moving it behind Burrow"
        "$DEPLOY_DIR/migrate-to-burrow.sh" --binary "$BIN_SRC"
        migrated=1 ;;
    1)  ;;
    *)  die "Planner 2 was not installed, and what was running is still running (see above)" ;;
esac

# --- 4. Binary ---------------------------------------------------------------
burrow_install_binary "$BIN_SRC" "$BIN_DST"
# The binary from before, when it is 1.x, cannot run under the new unit and
# configuration, so it is not what to fall back on if 2.0 does not start.
# It is kept, under another name.
if [[ $was_1x == 1 && -f "$BIN_DST.prev" ]]; then
    mv -f "$BIN_DST.prev" "$BIN_DST.pre-burrow"
    log "kept the Planner 1.x binary as $BIN_DST.pre-burrow"
fi

# --- 5. Unit and environment file --------------------------------------------
# Planner 1.x's unit may be running still (a 1.x whose data was moved
# earlier and that was then gone back to): burrow_restart below stops it
# when it starts the new one.
burrow_install_unit "$DEPLOY_DIR/planner.service"
burrow_install_env "$DEPLOY_DIR/planner.env.example" "$ENV_DST" "$SVC_USER"

# --- 6. The portal's registry --------------------------------------------------
# REPO is this checkout: what Burrow's Updates page fetches and installs.
conf=$(<"$DEPLOY_DIR/planner.conf")
printf '%s\n' "${conf//@REPO@/"$REPO_DIR"}" >"$TMP/planner.conf"
burrow_register_app "$TMP/planner.conf" "$DEPLOY_DIR/planner.svg"

# --- 7. Service --------------------------------------------------------------
burrow_restart planner.service "$BIN_DST"

# --- 8. Report ---------------------------------------------------------------
sock=$(burrow_env_get "$ENV_DST" PLANNER_ADDR)
sock=${sock:-unix:/run/planner/planner.sock}
portal=$(burrow_env_get /etc/burrow/burrow.env BURROW_ADDR)
portal=${portal:-0.0.0.0:443}
host=${portal%:*}
port=${portal##*:}
if [[ -z "$host" || "$host" == "0.0.0.0" || "$host" == "[::]" || "$host" == "::" ]]; then
    host=$(hostname -I 2>/dev/null | awk '{print $1}')
    host=${host:-$(hostname)}
fi
url="https://$host"
[[ "$port" == 443 ]] || url="$url:$port"

echo
echo "$("$BIN_DST" -version) is running, behind Burrow."
echo "  URL:       $url/planner/   (or the portal's name, if it has one: Planner is on its launcher)"
echo "  Listening: $sock   (the portal's alone; no port of its own)"
echo "  Login:     at the portal, with Burrow's users: everyone who can log in sees and edits everything."
echo "  Android:   server address $url/planner (the portal's name, if it has one), with an API token for"
echo "             app \"planner\" from the portal's API tokens page; app version 1.2 or later."
echo "  Config:    $ENV_DST   (edit, then: systemctl restart planner)"
echo "  Database:  schema \"planner\" of PostgreSQL database \"$BURROW_DB\"   (sudo -u planner psql $BURROW_DB)"
echo "  Backup:    sudo -u postgres pg_dump -Fc $BURROW_DB > burrow-\$(date +%F).dump   (the portal and every app)"
echo "             (an upgrade that changes Planner's schema first dumps it to /var/lib/planner/backups)"
echo "  Logs:      journalctl -u planner -f"
if [[ $migrated == 1 ]]; then
    echo "  Moved:     this was a Planner 1.x installation; what changes for the people using it, and for"
    echo "             the Android app, is listed above, after the migration's own output."
fi
