#!/bin/bash
# Copy agent-hub's database and vault key to iCloud Drive, keeping the last
# 14 days of the database. Run daily by the local.agent-hub.backup launchd
# job (install-backup.sh).
#
# The vault key is copied too, so the backup restores the vault on its own;
# anyone who can read the backup folder can therefore read the vault.
set -euo pipefail

DB="${AGENT_HUB_DB:-$HOME/.local/share/agent-hub/hub.db}"
DEST="${AGENT_HUB_BACKUP_DIR:-$HOME/Library/Mobile Documents/com~apple~CloudDocs/agent-hub-backups}"
KEEP="${AGENT_HUB_BACKUP_KEEP:-14}"

mkdir -p "$DEST"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# VACUUM INTO makes a consistent copy while the service keeps writing;
# copying hub.db itself would miss what still sits in the WAL file.
sqlite3 "$DB" "VACUUM INTO '$tmp/hub.db'"
check="$(sqlite3 "$tmp/hub.db" 'PRAGMA integrity_check')"
if [ "$check" != "ok" ]; then
	echo "$(date '+%F %T') backup copy failed its integrity check: $check" >&2
	exit 1
fi

name="hub-$(date +%F).db.gz"
gzip -9 -c "$tmp/hub.db" > "$tmp/$name"
mv -f "$tmp/$name" "$DEST/$name"

# The key never changes once made; one copy, readable only by you.
KEY="$(dirname "$DB")/vault.key"
if [ -f "$KEY" ] && ! cmp -s "$KEY" "$DEST/vault.key"; then
	install -m 600 "$KEY" "$DEST/vault.key"
fi

# Keep the newest $KEEP backups. Only this script's own files are touched.
ls -1 "$DEST" | grep -E '^hub-[0-9]{4}-[0-9]{2}-[0-9]{2}\.db\.gz$' | sort -r | tail -n +"$((KEEP + 1))" |
	while read -r old; do rm -f "$DEST/$old"; done

echo "$(date '+%F %T') backed up to $DEST/$name ($(du -h "$DEST/$name" | cut -f1))"
