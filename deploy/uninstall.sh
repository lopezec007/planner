#!/usr/bin/env bash
# Remove the Planner service from this machine.
#
# Usage (as root):
#   deploy/uninstall.sh            # stop and remove the service, unit and binary, and take
#                                  # Planner off the portal's launcher; KEEP its data (its
#                                  # schema in Burrow's database), /etc/planner,
#                                  # /var/lib/planner and the system user
#   deploy/uninstall.sh --purge    # also DROP Planner's schema and database role, and remove
#                                  # /etc/planner, /var/lib/planner and the system user (asks first)
#
# The database itself is Burrow's and stays, as do Burrow's users (the ones
# a move from Planner 1.x added included). A Planner 1.x SQLite file left
# from before the move behind Burrow (/var/lib/planner/planner.db) is not
# deleted either: --purge leaves it where it is, root's, and says so.
#
# PostgreSQL and Burrow are left installed either way.
set -euo pipefail

NAME=planner
SVC_USER=planner
DB_NAME=burrow
STATE_DIR=/var/lib/planner
LEGACY_FILE=$STATE_DIR/planner.db
APPS_DIR=/etc/burrow/apps.d
PURGE=0
[[ "${1:-}" == "--purge" ]] && PURGE=1

die() { echo "uninstall.sh: $*" >&2; exit 1; }
log() { echo "==> $*"; }
pg() { runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -tA "$@"; }

[[ $EUID -eq 0 ]] || die "must be run as root (try: sudo $0 $*)"

if systemctl list-unit-files planner.service >/dev/null 2>&1; then
    log "stopping and disabling planner.service"
    systemctl disable --now planner.service >/dev/null 2>&1 || true
fi
rm -f /etc/systemd/system/planner.service
systemctl daemon-reload
systemctl reset-failed planner.service >/dev/null 2>&1 || true
log "removing /usr/local/bin/planner"
rm -f /usr/local/bin/planner /usr/local/bin/planner.prev /usr/local/bin/planner.pre-burrow /usr/local/bin/planner.migrating

# Off the portal's launcher; the portal notices by itself.
if [[ -e "$APPS_DIR/$NAME.conf" || -e "$APPS_DIR/$NAME.svg" ]]; then
    log "unregistering planner from Burrow ($APPS_DIR/$NAME.conf)"
    rm -f "$APPS_DIR/$NAME.conf" "$APPS_DIR/$NAME.svg"
fi
rm -rf /var/lib/burrow/update/status/$NAME.json /var/lib/burrow/update/log/$NAME.log

legacy=0
[[ -f "$LEGACY_FILE" && ! -L "$LEGACY_FILE" ]] && legacy=1

if [[ $PURGE -eq 0 ]]; then
    echo
    echo "Service removed. Kept: Planner's data (schema \"$NAME\" of the PostgreSQL database \"$DB_NAME\"),"
    echo "/etc/planner, /var/lib/planner (backups$([[ $legacy == 1 ]] && echo ", and the Planner 1.x SQLite file")) and the system user."
    echo "Re-run with --purge to delete those too."
    exit 0
fi

echo
echo "--purge will permanently DELETE the schema \"$NAME\" of the PostgreSQL database"
echo "\"$DB_NAME\": every item, attachment, scratch pad and setting, and the copies and"
echo "dumps in /var/lib/planner/backups. There is no undo. (Burrow's users are not touched.)"
if [[ $legacy == 1 ]]; then
    echo "The Planner 1.x SQLite file $LEGACY_FILE is NOT deleted."
fi
read -r -p "Type the schema name to confirm: " answer
[[ "$answer" == "$NAME" ]] || die "not confirmed; nothing more was deleted"

if command -v psql >/dev/null && runuser -u postgres -- psql -X -tAc 'SELECT 1' >/dev/null 2>&1; then
    if [[ $(pg -c "SELECT 1 FROM pg_database WHERE datname = '$DB_NAME'") == 1 ]]; then
        log "dropping schema $NAME from database $DB_NAME"
        pg -d "$DB_NAME" -c "DROP SCHEMA IF EXISTS $NAME CASCADE"
        if [[ $(pg -c "SELECT 1 FROM pg_roles WHERE rolname = '$SVC_USER'") == 1 ]]; then
            pg -d "$DB_NAME" -c "DROP OWNED BY $SVC_USER"
        fi
    fi
    if [[ $(pg -c "SELECT 1 FROM pg_roles WHERE rolname = '$SVC_USER'") == 1 ]]; then
        log "dropping database role $SVC_USER"
        pg -c "DROP ROLE $SVC_USER"
    fi
else
    echo "uninstall.sh: warning: PostgreSQL is not reachable; schema and role not dropped" >&2
fi

log "removing /etc/planner"
rm -rf /etc/planner
if [[ $legacy == 1 ]]; then
    # Everything in the state directory but the 1.x file and what belongs to
    # it (its write-ahead log, the note saying where its data went).
    log "removing /var/lib/planner, except the Planner 1.x SQLite file"
    find "$STATE_DIR" -mindepth 1 -maxdepth 1 \
        ! -name planner.db ! -name planner.db-wal ! -name planner.db-shm ! -name planner.db.moved-to-burrow \
        -exec rm -rf --one-file-system {} +
    chown -R root:root "$STATE_DIR"
    chmod 0700 "$STATE_DIR"
    echo "        kept: $LEGACY_FILE (now root's). To delete it too: sudo rm -r $STATE_DIR"
else
    log "removing /var/lib/planner"
    rm -rf --one-file-system "$STATE_DIR"
fi
if getent passwd burrow >/dev/null && getent group "$SVC_USER" >/dev/null; then
    gpasswd -d burrow "$SVC_USER" >/dev/null 2>&1 || true
fi
if getent passwd "$SVC_USER" >/dev/null; then
    log "removing system user $SVC_USER"
    userdel "$SVC_USER" || true
fi
getent group "$SVC_USER" >/dev/null && groupdel "$SVC_USER" >/dev/null 2>&1 || true
echo "Purged."
