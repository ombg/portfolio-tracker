#!/usr/bin/env bash
# Backups (D-18, specs/architecture.md "Backups"): pg_dump -Fc of the database and a copy of the files volume into
# /backups/YYYY-MM-DD/ (the host's ./backups, git-ignored), 30 days kept.
#   backup schedule      run nightly at BACKUP_AT (default 02:00) in TZ (default America/Toronto)
#   backup now           one backup now
#   backup restore DATE  restore /backups/DATE: database (pg_restore --clean) and files; the caller stops the
#                        services that write first (scripts/restore.sh)
# The connection comes from PGHOST, PGUSER, PGPASSWORD, PGDATABASE. Prints counts and paths only, never data.
set -euo pipefail

BACKUPS=/backups
FILES=/data/files
KEEP_DAYS="${BACKUP_KEEP_DAYS:-30}"

log() { echo "$(date '+%Y-%m-%dT%H:%M:%S%z') backup: $*"; }

run_backup() {
  local day dir tmp
  day="$(date +%F)"
  dir="$BACKUPS/$day"
  tmp="$BACKUPS/.tmp-$day-$$"
  rm -rf "$tmp"
  mkdir -p "$tmp/files"
  pg_dump -Fc --no-password -f "$tmp/portfolio.dump"
  if [ -d "$FILES" ]; then
    cp -a "$FILES/." "$tmp/files/"
  fi
  local nfiles
  nfiles="$(find "$tmp/files" -type f | wc -l | tr -d ' ')"
  {
    echo "created_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "dump_sha256=$(sha256sum "$tmp/portfolio.dump" | cut -d' ' -f1)"
    echo "files=$nfiles"
  } > "$tmp/MANIFEST"
  # Replace today's backup only once the new one is complete.
  rm -rf "$dir.old"
  if [ -d "$dir" ]; then mv "$dir" "$dir.old"; fi
  mv "$tmp" "$dir"
  rm -rf "$dir.old"
  log "wrote $dir ($(du -sh "$dir" | cut -f1), $nfiles files)"
  prune
}

# Folders named YYYY-MM-DD older than KEEP_DAYS days; anything else in /backups is left alone.
prune() {
  local cutoff
  cutoff="$(date -d "-$KEEP_DAYS days" +%F)"
  for d in "$BACKUPS"/????-??-??; do
    [ -d "$d" ] || continue
    local name="${d##*/}"
    if [[ "$name" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ && "$name" < "$cutoff" ]]; then
      rm -rf "$d"
      log "removed $name (older than $KEEP_DAYS days)"
    fi
  done
}

restore() {
  local day="${1:-}"
  if [[ ! "$day" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
    echo "usage: backup restore YYYY-MM-DD" >&2
    exit 2
  fi
  local dir="$BACKUPS/$day"
  if [ ! -f "$dir/portfolio.dump" ] || [ ! -f "$dir/MANIFEST" ]; then
    echo "no complete backup in $dir" >&2
    exit 1
  fi
  local want got
  want="$(sed -n 's/^dump_sha256=//p' "$dir/MANIFEST")"
  got="$(sha256sum "$dir/portfolio.dump" | cut -d' ' -f1)"
  if [ "$want" != "$got" ]; then
    echo "the dump in $dir does not match its MANIFEST; not restoring" >&2
    exit 1
  fi
  pg_restore --clean --if-exists --single-transaction --no-password -d "$PGDATABASE" "$dir/portfolio.dump"
  find "$FILES" -mindepth 1 -delete
  cp -a "$dir/files/." "$FILES/"
  log "restored $day ($(find "$FILES" -type f | wc -l | tr -d ' ') files)"
}

schedule() {
  local at="${BACKUP_AT:-02:00}"
  log "nightly at $at ($TZ), keeping $KEEP_DAYS days"
  while true; do
    local next now
    next="$(date -d "today $at" +%s)"
    now="$(date +%s)"
    if [ "$next" -le "$now" ]; then next="$(date -d "tomorrow $at" +%s)"; fi
    sleep $((next - now))
    run_backup || log "backup failed"
  done
}

case "${1:-schedule}" in
  schedule) schedule ;;
  now) run_backup ;;
  restore) restore "${2:-}" ;;
  *) echo "usage: backup [schedule|now|restore YYYY-MM-DD]" >&2; exit 2 ;;
esac
