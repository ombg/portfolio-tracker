#!/usr/bin/env bash
# make backup-test: a backup and its restore, end to end (D-18, #45), on a throwaway stack with its own Compose
# project, volumes and backup folder. Synthetic data only (D-20): a user with an account, a ledger row and an
# uploaded original. After the backup the data is changed (row deleted, row added, file removed and another added);
# the restore must bring back exactly what the backup holds. Prints counts and checksums only.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PROJECT=pt-backup-test
TMP="$(mktemp -d)"
ENV_FILE="$TMP/test.env"
BACKUP_DIR="$TMP/backups"
mkdir -p "$BACKUP_DIR"

dc() { BACKUP_DIR="$BACKUP_DIR" docker compose -p "$PROJECT" --env-file "$ENV_FILE" -f "$ROOT/docker-compose.yml" "$@"; }

cleanup() {
  status=$?
  dc down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$TMP"
  [ "$status" -eq 0 ] || echo "backup-test failed" >&2
  exit "$status"
}
trap cleanup EXIT

{
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)"
  echo "SESSION_SECRET=$(openssl rand -base64 48)"
  echo "IMPORTER_DB_PASSWORD=$(openssl rand -hex 24)"
  echo "MARKET_DB_PASSWORD=$(openssl rand -hex 24)"
  echo "SERVICE_TOKEN=$(openssl rand -hex 32)"
} > "$ENV_FILE"

psql() { dc exec -T db psql -U portfolio -d portfolio -v ON_ERROR_STOP=1 -qtA "$@"; }
# A fingerprint of the user data and the files: counts and a checksum over the rows, never the rows themselves.
fingerprint() {
  psql -c "SELECT (SELECT count(*) FROM core.users) || ' users, ' ||
                  (SELECT count(*) FROM core.accounts) || ' accounts, ' ||
                  (SELECT count(*) FROM core.transactions) || ' transactions, ' ||
                  md5(coalesce((SELECT string_agg(t::text, '|' ORDER BY t.id) FROM core.transactions t), ''))"
  dc run --rm --no-deps --entrypoint sh backup -c \
    'cd /data/files && find . -type f | sort | xargs -r sha256sum | sha256sum | cut -c1-16; find . -type f | wc -l'
}

echo "Starting stack $PROJECT (db, api for migrations, backup)"
dc up -d --wait --quiet-pull db >/dev/null 2>&1
dc run --rm --build --quiet-pull api migrate >/dev/null 2>&1 || dc run --rm api migrate
dc build -q backup >/dev/null

psql <<'SQL'
INSERT INTO core.users (id, email, password_hash, display_name)
  VALUES ('00000000-0000-0000-0000-0000000000b7', 'backup@example.test', 'x', 'Backup Test');
INSERT INTO core.portfolios (id, user_id, name)
  VALUES ('10000000-0000-0000-0000-0000000000b7', '00000000-0000-0000-0000-0000000000b7', 'Main');
INSERT INTO core.accounts (id, user_id, portfolio_id, broker_id, external_number, name, type, is_registered, base_currency)
  SELECT '20000000-0000-0000-0000-0000000000b7', '00000000-0000-0000-0000-0000000000b7',
         '10000000-0000-0000-0000-0000000000b7', id, '97000001', 'Synthetic Backup TFSA', 'TFSA', true, 'CAD'
  FROM core.brokers WHERE code = 'questrade';
INSERT INTO core.transactions (user_id, account_id, type, trade_date, net_amount, currency, origin, natural_key)
  VALUES ('00000000-0000-0000-0000-0000000000b7', '20000000-0000-0000-0000-0000000000b7', 'DEPOSIT', '2025-01-02',
          1234.56, 'CAD', 'manual', repeat('b', 64));
SQL
dc run --rm --no-deps --entrypoint sh backup -c \
  'mkdir -p /data/files/ab && printf "synthetic original\n" > /data/files/ab/abcd.csv && chmod 0440 /data/files/ab/abcd.csv'

before="$(fingerprint)"
echo "before:   $(echo "$before" | tr '\n' ' ')"

dc run --rm --no-deps backup now
DAY="$(ls "$BACKUP_DIR" | grep -E '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' | head -1)"
test -n "$DAY" && test -s "$BACKUP_DIR/$DAY/portfolio.dump" && grep -q '^files=1$' "$BACKUP_DIR/$DAY/MANIFEST"
# Retention: a folder older than 30 days goes, other names stay.
mkdir -p "$BACKUP_DIR/2000-01-01" "$BACKUP_DIR/keep-me"
dc run --rm --no-deps backup now >/dev/null
test ! -e "$BACKUP_DIR/2000-01-01" && test -d "$BACKUP_DIR/keep-me"

# Change everything the backup covers.
psql <<'SQL'
DELETE FROM core.transactions;
INSERT INTO core.transactions (user_id, account_id, type, trade_date, net_amount, currency, origin, natural_key)
  VALUES ('00000000-0000-0000-0000-0000000000b7', '20000000-0000-0000-0000-0000000000b7', 'DEPOSIT', '2025-02-03',
          9, 'CAD', 'manual', repeat('c', 64));
SQL
dc run --rm --no-deps --entrypoint sh backup -c 'rm -f /data/files/ab/abcd.csv && printf "later\n" > /data/files/ab/later.csv'
changed="$(fingerprint)"
echo "changed:  $(echo "$changed" | tr '\n' ' ')"
[ "$changed" != "$before" ]

# A damaged dump is refused.
cp "$BACKUP_DIR/$DAY/MANIFEST" "$TMP/MANIFEST"
sed -i.bak 's/^dump_sha256=.*/dump_sha256=0/' "$BACKUP_DIR/$DAY/MANIFEST"
if dc run --rm --no-deps backup restore "$DAY" >/dev/null 2>&1; then echo "a damaged backup was restored" >&2; exit 1; fi
cp "$TMP/MANIFEST" "$BACKUP_DIR/$DAY/MANIFEST"

dc run --rm --no-deps backup restore "$DAY"
after="$(fingerprint)"
echo "restored: $(echo "$after" | tr '\n' ' ')"
if [ "$after" != "$before" ]; then
  echo "the restore did not bring back the backup" >&2
  exit 1
fi
# The restored database still works for the API: its migrations are up to date.
dc run --rm api migrate >/dev/null 2>&1
echo "backup-test: ok"
