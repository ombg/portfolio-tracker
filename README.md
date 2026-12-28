# Portfolio Tracker

A self-hosted, private portfolio tracker for Canadian brokerage accounts (Questrade, Wealthsimple). You import the
brokers' export files; it keeps them as an unchangeable ledger and shows holdings, performance (TWR, XIRR), dividend
income, diversification and how your records compare with the broker's holdings files. It runs on your own computer
with Docker. No broker passwords are needed, and your data stays on your machine. The only outside requests are for
prices and exchange rates (Yahoo and the Bank of Canada), and they carry only ticker symbols and currency pairs.

## Quick install

You need **Docker Desktop** (or Docker Engine with the compose plugin), **git** and **make**. On a Mac, `make` comes
with the Xcode command line tools (`xcode-select --install`).

```sh
git clone https://github.com/ombg/portfolio-tracker.git
cd portfolio-tracker
git checkout ver-0.8.0           # the latest release; see CHANGELOG.md

# Create .env with fresh random secrets (it is git-ignored and never leaves your machine).
cp .env.example .env
for k in POSTGRES_PASSWORD IMPORTER_DB_PASSWORD MARKET_DB_PASSWORD SERVICE_TOKEN SESSION_SECRET; do
  sed -i.bak "s|^$k=change-me|$k=$(openssl rand -hex 32)|" .env
done
rm .env.bak

make up                          # builds and starts everything; the first build takes a few minutes
docker compose exec api ptctl user create --email you@example.com --name "Your Name"   # asks for a password
```

Open <http://localhost:8080> and sign in. Then:
1. **Accounts:** add your brokerage accounts. Or upload an export straight away: the import preview offers to
   create the accounts it finds.
2. **Imports:** upload the activity exports from Questrade and Wealthsimple, check the preview and commit.
3. Optionally, upload the brokers' holdings files, so **Reconciliation** can compare them with your records.

Keep `.env` safe and private: it holds the secrets of your installation.

## Starting it again after a break

1. Start Docker Desktop and wait until it says it is running.
2. In the `portfolio-tracker` folder, run:
   ```sh
   make up
   ```
3. Open <http://localhost:8080> and sign in.

Prices and exchange rates catch up by themselves after a start. The dashboard's market data card shows when the
catch-up is done.

To bring your records up to date, download new exports from the brokers and upload them on **Imports**. Overlap
with earlier files is fine: rows already in the ledger are recognised and skipped.

**Forgot your password?**
```sh
docker compose exec api ptctl user set-password --email you@example.com
```

## Stopping it

```sh
make down
```

Your data stays in Docker volumes and is there again on the next `make up`. **Never run `docker compose down -v`**:
the `-v` deletes those volumes, and with them the database and the uploaded files.

## Backups

While the app is running, it backs itself up every night at 02:00 into `./backups/YYYY-MM-DD` and keeps 30 days.
There is no backup while it's stopped, so run one by hand before a long break or an update:

```sh
make backup                      # one backup now
make restore DATE=YYYY-MM-DD     # puts the database and files back as they were on that day
```

Copy `./backups` to another disk now and then: a backup on the same disk does not survive that disk.

## Updating to a new release

```sh
make backup
git fetch --tags
git checkout ver-x.y.z           # the new release, from CHANGELOG.md
make up                          # rebuilds; database changes are applied on start
```

## For developers

The code and the plan live in this repository:
- `specs/` describes how everything works (start with `specs/README.md`); decisions are in `specs/decisions.md`.
- `CONTRIBUTING.md` covers branches, pull requests and releases. Development happens on `dev`; releases are tagged
  on `main`.
- `make test` runs the Go, Python and web checks plus the backup test; `make e2e` runs the Playwright tests in
  Chromium, Firefox and WebKit on a separate throwaway stack. Both need Docker.
- Running the app on another machine in the home network over HTTPS is possible but not yet tried with a real
  certificate: `specs/architecture.md`, "On the LAN" (D-45).

Never put real broker exports or account details into the repository. They belong in `data/`, which is
git-ignored. Test files are synthetic (`specs/testing.md`).
