import { expect, test, type Locator, type Page } from "@playwright/test";
import { fileURLToPath } from "node:url";

// AC-9 (FR-10, D-41): gross and net dividend income, withholding tax, trailing income and yield metrics, with the
// estimates labelled as such. User G imports testdata/questrade/synthetic_income (a TFSA with a quarterly CAD payer
// and a margin account with a quarterly USD payer whose tax is withheld); the provider's dividends and closes are
// recorded in testdata/market/e2e. Every number below is worked by hand in the fixture's README. The stack's clock
// is fixed at 2025-11-27 22:00 UTC. DRIP rows cannot be imported from either broker yet (D-41); the golden fixture
// synthetic/income covers them.

test.describe.configure({ mode: "serial" });

const FILE = fileURLToPath(new URL("../../../testdata/questrade/synthetic_income/activities.csv", import.meta.url));

let user = { email: "", password: "" };
test.beforeEach(({}, testInfo) => {
  user = { email: `e2e-g-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_G ?? "" };
});

async function signIn(page: Page, who = user, path = "/#/income") {
  await page.goto(path);
  await page.getByLabel("Email").fill(who.email);
  await page.getByLabel("Password").fill(who.password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

function nav(page: Page, name: string) {
  return page.getByRole("navigation", { name: "Main" }).getByRole("link", { name }).click();
}

function region(page: Page, name: string): Locator {
  return page.getByRole("region", { name, exact: true });
}

/** Each row: its header and its cells, compared in order. */
async function expectRows(table: Locator, rows: [string | RegExp, ...string[]][]) {
  await expect(table.locator("tbody tr")).toHaveCount(rows.length);
  for (let i = 0; i < rows.length; i++) {
    const [head, ...cells] = rows[i];
    const row = table.locator("tbody tr").nth(i);
    await expect(row.getByRole("rowheader")).toHaveText(head);
    await expect(row.getByRole("cell")).toHaveText(cells);
  }
}

test("setup: two accounts committed and the payers' dividends fetched from the recorded provider", async ({ page }) => {
  await signIn(page, user, "/#/accounts");
  await expect(page.getByRole("heading", { name: "Accounts" })).toBeVisible();
  for (const a of [
    { name: "E2E G TFSA", type: "TFSA", external_number: "94000001" },
    { name: "E2E G Margin", type: "NON_REGISTERED", external_number: "94000002" },
  ]) {
    const res = await page.request.post("/api/accounts", { data: { broker: "questrade", ...a } });
    expect(res.status()).toBe(201);
  }
  await nav(page, "Imports");
  const form = page.getByRole("form", { name: "Upload export" });
  await form.getByLabel("Broker").selectOption({ label: "Questrade" });
  await form.getByLabel("File").setInputFiles(FILE);
  await form.getByRole("button", { name: "Upload and preview" }).click();
  await expect(page.getByLabel("Row counts")).toHaveText("14 ok");
  await page.getByRole("button", { name: "Commit…" }).click();
  await page.getByRole("button", { name: "Commit now" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText("Committed: 14 added");

  // The commit asks market-data for the history (closes and dividends); the page reads them on the next request.
  await nav(page, "Income");
  await expect(async () => {
    await page.reload();
    await expect(region(page, "Forward income summary")).toContainText("148.00 CAD", { timeout: 2000 });
  }).toPass({ timeout: 60_000 });
});

test("AC-9: gross, withholding and net income, trailing 12 months and yields", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Income", exact: true })).toBeVisible();
  await expect(page.getByText("CAD, as of 2025-11-27")).toBeVisible();

  // Trailing 12 months: QZIN 25 + 25 + 25 + 30; ZZIN 5.00 USD gross, 0.75 withheld, at 1.37 (06-10) and 1.401
  // (11-26); the 09-10 payment has no Bank of Canada rate within a week, so it is left out and counted.
  await expect(region(page, "Income summary").getByRole("definition")).toHaveText([
    "118.86 CAD excludes 1 payment",
    "2.08",
    "116.78",
    "116.78 excludes 1 payment",
  ]);
  // Estimates: QZIN 100 x 0.30 x 4 = 120; ZZIN 10 x 0.50 x 4 = 20 USD x 1.40 = 28. Yield over market value 2200 +
  // 1540; yield on cost over book value 2000 + 1380.
  const fwd = region(page, "Forward income summary");
  await expect(fwd.getByRole("heading")).toHaveText("Forward income estimate");
  await expect(fwd.getByRole("definition")).toHaveText(["148.00 CAD", "3.96%", "4.38% historical personal metric"]);

  await expectRows(page.getByRole("table", { name: "Income by period" }), [
    ["2025", "93.86", "2.08", "91.78 excludes 1 payment", "6"],
    ["2024", "25.00", "0.00", "25.00", "1"],
  ]);
  await page.getByRole("group", { name: "Period" }).getByRole("button", { name: "Quarter" }).click();
  await expect(page.getByRole("table", { name: "Income by period" }).locator("tbody tr")).toHaveCount(4); // 2024-Q4, 2025-Q2, Q3, Q4

  await expectRows(page.getByRole("table", { name: "Top income holdings" }), [
    ["QZIN", "105.00", "89.92%", "105.00"],
    ["ZZIN", "11.78", "10.08%", "11.78 excludes 1 payment"],
  ]);

  // Per position, by account name: trailing yield = the last year's dividends per share over today's price.
  await expectRows(page.getByRole("table", { name: "Forward income by position" }), [
    ["ZZIN", "E2E G Margin", "10", "4", "0.50 USD", "28.00", "1.82%", "1.36%", "2.03%"],
    ["QZIN", "E2E G TFSA", "100", "4", "0.30 CAD", "120.00", "5.45%", "4.77%", "6.00%"],
  ]);

  // Upcoming: every 3 months from the latest ex-date; pay dates 18 (QZIN) and 19 (ZZIN) days later, as paid before.
  const upcoming = page.getByRole("table", { name: "Upcoming payments" });
  await expect(upcoming.locator("tbody tr")).toHaveCount(8);
  await expect(upcoming.locator("tbody tr").nth(0).locator("td, th")).toHaveText([
    "2025-12-12",
    "2025-12-30",
    "QZIN",
    "E2E G TFSA",
    "30.00 CAD",
    "30.00",
  ]);
  await expect(upcoming.locator("tbody tr").nth(1).locator("td, th")).toHaveText([
    "2026-02-07",
    "2026-02-26",
    "ZZIN",
    "E2E G Margin",
    "5.00 USD",
    "7.00",
  ]);

  // Payments, newest first: the withholding tax per dividend and the one without an FX rate.
  const pays = page.getByRole("table", { name: "Payments", exact: true });
  await expect(pays.locator("tbody tr")).toHaveCount(7);
  await expect(pays.locator("tbody tr").nth(0).locator("td, th")).toHaveText([
    "2025-11-26",
    "ZZIN",
    "E2E G Margin",
    "Dividend",
    "5.00 USD",
    "0.75",
    "4.25",
    "5.95",
    "–",
  ]);
  await expect(pays.locator("tbody tr").filter({ hasText: "2025-09-10" }).getByRole("cell").nth(6)).toHaveText(
    "No FX rate",
  );
});

test("FR-1: another user sees none of this income", async ({ page }, testInfo) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Income", exact: true })).toBeVisible();
  const accounts = (await (await page.request.get("/api/income")).json()).accounts.map((a: { id: string }) => a.id);
  expect(accounts).toHaveLength(2);
  await page.context().clearCookies();

  const other = { email: `e2e-b-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_B ?? "" };
  await signIn(page, other, "/"); // a fresh load: the same hash URL would not reload the page
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await nav(page, "Income");
  await expect(page.getByRole("heading", { name: "Income", exact: true })).toBeVisible();
  await expect(page.getByText("No income in this scope yet.")).toBeVisible();
  await expect(page.getByRole("table", { name: "Payments", exact: true })).toHaveCount(0);
  for (const id of accounts) {
    const res = await page.request.get(`/api/income?scope=account:${id}`);
    expect(res.status()).toBe(404);
  }
});
