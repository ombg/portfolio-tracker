#!/usr/bin/env bash
# make restore DATE=YYYY-MM-DD (D-18, specs/architecture.md "Backups"): stops the services that write, restores the
# database and the files volume from ./backups/DATE, and starts them again.
set -euo pipefail
DATE="${1:-}"
if [[ ! "$DATE" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
  echo "usage: make restore DATE=YYYY-MM-DD" >&2
  exit 2
fi
dc() { docker compose "$@"; }
WRITERS="web api importer market-data"
echo "Stopping $WRITERS"
dc stop $WRITERS
status=0
dc run --rm --no-deps backup restore "$DATE" || status=$?
echo "Starting $WRITERS"
dc start $WRITERS
exit "$status"
