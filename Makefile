.PHONY: up down test backup restore backup-test web-check importer-test importer-lock market-data-test market-data-lock market-probe e2e smoke-private generate sqlc-check migrate logs

SQLC = docker run --rm -v "$(CURDIR)":/src -w /src/services/api sqlc/sqlc:1.31.1

up: .env
	docker compose up -d --build

down:
	docker compose down

# Parser, calculation, database and API tests. Database tests start Postgres with testcontainers (needs Docker).
test: sqlc-check web-check importer-test market-data-test backup-test
	cd services/api && go vet ./... && go test -count=1 ./...

# One backup now into ./backups/YYYY-MM-DD (D-18); the backup service also runs nightly.
backup: .env
	docker compose run --rm --no-deps backup now

# Restores ./backups/$(DATE): stops the services that write, restores the database and files, starts them (D-18).
restore: .env
	./scripts/restore.sh $(DATE)

# A backup and its restore, end to end, on a throwaway stack (scripts/backup-test.sh).
backup-test:
	./scripts/backup-test.sh

# Importer tests (pytest in Docker) against a throwaway migrated Postgres (scripts/importer-test.sh).
importer-test:
	./scripts/importer-test.sh

# Re-lock importer dependencies with hashes, ignoring releases from the last 14 days.
# market-data tests against recorded provider responses, without network (scripts/market-data-test.sh).
market-data-test:
	./scripts/market-data-test.sh

# Live provider check, by hand only: sends the given Yahoo symbols (public tickers) and the BoC USD series (D-39).
market-probe:
	docker build -q --target runtime -t pt-market-data "$(CURDIR)/services/market-data" >/dev/null
	docker run --rm pt-market-data python -m marketdata.probe $(SYMBOLS)

market-data-lock:
	docker run --rm -v "$(CURDIR)/services/market-data":/w -w /w python:3.12.16-slim ./lock.sh

importer-lock:
	docker run --rm -v "$(CURDIR)/services/importer":/w -w /w python:3.12.16-slim ./lock.sh

# Type-checks the web app and its Playwright tests.
web-check:
	cd services/web && npm ci --ignore-scripts --no-audit --no-fund && npm run typecheck

# Parsers on the real exports in data/; prints counts only (scripts/smoke-private.sh, D-20). Local only, not in CI.
smoke-private:
	./scripts/smoke-private.sh

# Playwright acceptance tests against a throwaway stack on localhost:8090 (scripts/e2e.sh).
e2e:
	cd services/web && npm ci --ignore-scripts --no-audit --no-fund && npx playwright install chromium firefox webkit
	./scripts/e2e.sh

# Regenerate typed Go from services/api/internal/db/queries/*.sql and db/migrations.
generate:
	$(SQLC) generate

# Fails when the generated code does not match the queries and migrations (run `make generate`).
sqlc-check:
	$(SQLC) diff

migrate: .env
	docker compose run --rm --build api migrate

logs:
	docker compose logs -f api importer

.env:
	@echo "Missing .env: copy .env.example to .env and set the values." >&2
	@exit 1
