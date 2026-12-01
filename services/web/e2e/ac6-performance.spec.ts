import { expect, test, type Locator, type Page } from "@playwright/test";
import { fileURLToPath } from "node:url";

// AC-6 and AC-7 (FR-9, D-40): the dashboard shows all-account, registered, non-registered and per-account values and
// returns, YTD and annual time-weighted returns and the money-weighted return, in CAD. User F imports
// testdata/questrade/synthetic_performance (a TFSA since 2024 and a margin account since 2025, one synthetic ETF
// whose recorded closes step from 10.00 to 11.00 to 12.10); every number below is worked by hand in its README.
// The stack's clock is fixed at 2025-11-27 22:00 UTC.

test.describe.configure({ mode: "serial" });

const FILE = fileURLToPath(new URL("../../../testdata/questrade/synthetic_performance/activities.csv", import.meta.url));

let user = { email: "", password: "" };
test.beforeEach(({}, testInfo) => {
  user = { email: `e2e-f-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_F ?? "" };
});

async function signIn(page: Page, who = user, path = "/") {
  await page.goto(path);
  await page.getByLabel("Email").fill(who.email);
  await page.getByLabel("Password").fill(who.password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

function nav(page: Page, name: string) {
  return page.getByRole("navigation", { name: "Main" }).getByRole("link", { name }).click();
}

function summary(page: Page, scope: string): Locator {
  return page.getByRole("region", { name: `${scope} summary`, exact: true });
}

/** Each row: its header (the scope) and its cells, compared in order. */
async function expectRows(table: Locator, rows: [string | RegExp, ...string[]][]) {
  await expect(table.locator("tbody tr")).toHaveCount(rows.length);
  for (let i = 0; i < rows.length; i++) {
    const [head, ...cells] = rows[i];
    const row = table.locator("tbody tr").nth(i);
    await expect(row.getByRole("rowheader")).toHaveText(head);
    await expect(row.getByRole("cell")).toHaveText(cells);
  }
}

const TFSA = /^E2E F TFSA TFSA/;
const MARGIN = /^E2E F Margin Non-registered/;

test("setup: two accounts committed and the ETF's history fetched from the recorded provider", async ({ page }) => {
  await signIn(page, user, "/#/accounts");
  await expect(page.getByRole("heading", { name: "Accounts" })).toBeVisible();
  for (const a of [
    { name: "E2E F TFSA", type: "TFSA", external_number: "93000001" },
    { name: "E2E F Margin", type: "NON_REGISTERED", external_number: "93000002" },
  ]) {
    const res = await page.request.post("/api/accounts", { data: { broker: "questrade", ...a } });
    expect(res.status()).toBe(201);
  }
  await nav(page, "Imports");
  const form = page.getByRole("form", { name: "Upload export" });
  await form.getByLabel("Broker").selectOption({ label: "Questrade" });
  await form.getByLabel("File").setInputFiles(FILE);
  await form.getByRole("button", { name: "Upload and preview" }).click();
  await expect(page.getByLabel("Row counts")).toHaveText("7 ok");
  await page.getByRole("button", { name: "Commit…" }).click();
  await page.getByRole("button", { name: "Commit now" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText("Committed: 7 added");

  // The commit asks market-data for the history; the cache picks the closes up on the next request.
  await nav(page, "Dashboard");
  await expect(async () => {
    await page.reload();
    // Today's value and the cached history must both include the closes.
    await expect(summary(page, "All accounts")).toContainText("3,425.00 CAD", { timeout: 2000 });
    await expect(summary(page, "All accounts")).toContainText("9.21% /yr", { timeout: 2000 });
  }).toPass({ timeout: 60_000 });
});

test("AC-6: the dashboard opens on all accounts with registered and non-registered alongside", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await expect(page.getByText("CAD, as of 2025-11-27")).toBeVisible();

  // Value = 150 x 12.10 (TFSA) + 100 x 12.10 + cash 400 (margin); net contributions 1000 + 550 + 2000 - 500.
  const all = summary(page, "All accounts");
  await expect(all.getByRole("definition")).toHaveText([
    "3,425.00 CAD",
    "3,050.00",
    "375.00",
    "7.53%",
    "9.21% /yr",
    "9.75% /yr",
  ]);
  await expect(summary(page, "Registered").getByRole("definition")).toHaveText([
    "1,815.00 CAD",
    "1,550.00",
    "265.00",
    "10.00%",
    "10.51% /yr",
    "11.05% /yr",
  ]);
  await expect(summary(page, "Non-registered").getByRole("definition")).toHaveText([
    "1,610.00 CAD",
    "1,500.00",
    "110.00",
    "5.50%",
    "5.50%",
    "6.09%",
  ]);
  // Nothing is stale or estimated: no data-quality tag anywhere.
  await expect(page.getByText("Data quality")).toHaveCount(0);

  await expectRows(page.getByRole("table", { name: "Values" }), [
    ["All accounts", "3,425.00", "3,050.00", "375.00", "0.00", "0.00", "2024-01-02"],
    ["Registered", "1,815.00", "1,550.00", "265.00", "0.00", "0.00", "2024-01-02"],
    ["Non-registered", "1,610.00", "1,500.00", "110.00", "0.00", "0.00", "2025-02-03"],
    [MARGIN, "1,610.00", "1,500.00", "110.00", "0.00", "0.00", "2025-02-03"],
    [TFSA, "1,815.00", "1,550.00", "265.00", "0.00", "0.00", "2024-01-02"],
  ]);

  const chart = page.getByRole("figure").filter({ hasText: "Value over time" });
  await expect(chart.getByRole("img", { name: "Value from 2024-01-02 to 2025-11-27" })).toBeVisible();
  await expect(chart).toContainText("2024-01-02 to 2025-11-27: 3,425.00 and 3,050.00.");
  // The chart can show one account.
  await page.getByLabel("Chart").selectOption({ label: "E2E F Margin" });
  await expect(chart).toContainText("2025-02-03 to 2025-11-27: 1,610.00 and 1,500.00.");
});

test("AC-7: YTD and annual time-weighted returns and the money-weighted return, per scope", async ({ page }) => {
  await signIn(page);
  // TWR: 2024 +10% (10.00 -> 11.00); 2025 the TFSA +10% (11.00 -> 12.10), the margin account 2110 / 2000 (its cash
  // does not grow), all accounts 3925 / 3650 on 2025-06-02. Since inception over 696 days, annualised.
  await expectRows(page.getByRole("table", { name: "Time-weighted return" }), [
    ["All accounts", "7.53%", "10.00%", "9.21% /yr"],
    ["Registered", "10.00%", "10.00%", "10.51% /yr"],
    ["Non-registered", "5.50%", "–", "5.50%"],
    [MARGIN, "5.50%", "–", "5.50%"],
    [TFSA, "10.00%", "10.00%", "10.51% /yr"],
  ]);
  // Money-weighted: the flows' own rate; annualised only since inception beyond a year (D-40).
  await expectRows(page.getByRole("table", { name: "Money-weighted return" }), [
    ["All accounts", "8.69%", "10.00%", "9.75% /yr"],
    ["Registered", "10.69%", "10.00%", "11.05% /yr"],
    ["Non-registered", "6.09%", "–", "6.09%"],
    [MARGIN, "6.09%", "–", "6.09%"],
    [TFSA, "10.69%", "10.00%", "11.05% /yr"],
  ]);
  const head = page.getByRole("table", { name: "Time-weighted return" }).locator("thead th");
  await expect(head).toHaveText(["Scope", "YTD", "2024", "Since inception"]);
  // Each return names its period on hover.
  await expect(
    page.getByRole("table", { name: "Time-weighted return" }).locator("tbody tr").first().getByText("7.53%"),
  ).toHaveAttribute("title", "2025-01-01 to 2025-11-27");
});

test("FR-9: the security page shows the ETF's returns per account and combined", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  const holdings = await (await page.request.get("/api/holdings")).json();
  const etf = holdings.securities.find((s: { security: { symbol: string } }) => s.security.symbol === "QZPF");
  await page.goto(`/#/securities/${etf.security.id}`);
  // Per security: buys at the day's close, so each price step is +10%; the TFSA's since 2024-01-02 (21% over 696
  // days, annualised), the margin account's since 2025-02-03. Money-weighted: -1000, -1100, -550, +3025 (11.41% a
  // year); the TFSA's flows are its account's (11.05%); the margin account's -1100, +1210 (10.00%).
  await expectRows(page.getByRole("table", { name: "Security returns" }), [
    ["All accounts", "10.00%", "10.00%", "10.51% /yr", "11.41% /yr"],
    [MARGIN, "10.00%", "–", "10.00%", "10.00%"],
    [TFSA, "10.00%", "10.00%", "10.51% /yr", "11.05% /yr"],
  ]);
});

test("FR-1: another user sees none of these values", async ({ page }, testInfo) => {
  const mine = await (async () => {
    await signIn(page);
    await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
    const res = await page.request.get("/api/performance");
    const body = await res.json();
    return body.scopes.filter((s: { account: unknown }) => s.account).map((s: { scope: string }) => s.scope);
  })();
  expect(mine).toHaveLength(2);
  await page.context().clearCookies();

  const other = { email: `e2e-b-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_B ?? "" };
  await signIn(page, other);
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await expect(page.getByText("Nothing in the ledger yet.")).toHaveCount(3);
  await expect(page.getByRole("table", { name: "Values" }).locator("tbody tr")).toHaveCount(3);
  for (const scope of mine) {
    const res = await page.request.get(`/api/performance?scope=${scope}`);
    expect(res.status()).toBe(404);
  }
});
