import { expect, test, type Locator, type Page } from "@playwright/test";
import { fileURLToPath } from "node:url";

// AC-10 (sector allocation in a chart and table, with targets and drift), AC-11 (currency and initial regional
// allocation) and AC-13 (override a missing or incorrect classification without losing the original), FR-11, D-42.
// User H imports testdata/questrade/synthetic_diversification: an ETF and a bank stock on the TSX, a US stock, a
// position without a price, and CAD and USD cash; the closes and each security's instrumentType are recorded in
// testdata/market/e2e. Every number below is worked by hand in the fixture's README. The stack's clock is fixed at
// 2025-11-27 22:00 UTC.

test.describe.configure({ mode: "serial" });

const FILE = fileURLToPath(
  new URL("../../../testdata/questrade/synthetic_diversification/activities.csv", import.meta.url),
);

let user = { email: "", password: "" };
test.beforeEach(({}, testInfo) => {
  user = { email: `e2e-h-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_H ?? "" };
});

async function signIn(page: Page, who = user, path = "/#/diversification") {
  await page.goto(path);
  await page.getByLabel("Email").fill(who.email);
  await page.getByLabel("Password").fill(who.password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

function nav(page: Page, name: string) {
  return page.getByRole("navigation", { name: "Main" }).getByRole("link", { name }).click();
}

function table(page: Page, name: string): Locator {
  return page.getByRole("table", { name, exact: true });
}

/** Each row: its header and its cells (the bar cell is hidden from assistive technology), compared in order. */
async function expectRows(t: Locator, rows: [string | RegExp, ...string[]][]) {
  await expect(t.locator("tbody tr")).toHaveCount(rows.length);
  for (let i = 0; i < rows.length; i++) {
    const [head, ...cells] = rows[i];
    const row = t.locator("tbody tr").nth(i);
    await expect(row.getByRole("rowheader")).toHaveText(head);
    await expect(row.getByRole("cell")).toHaveText(cells);
  }
}

async function dimension(page: Page, name: string) {
  await page.getByRole("group", { name: "Dimension" }).getByRole("button", { name, exact: true }).click();
}

async function openSecurity(page: Page, symbol: string) {
  await nav(page, "Diversification");
  await dimension(page, "Security");
  await table(page, "Allocation by security").getByRole("link", { name: symbol, exact: true }).click();
  await expect(page.getByRole("heading", { name: new RegExp(`^${symbol}`) })).toBeVisible();
}

async function classificationRow(page: Page, field: string): Promise<Locator> {
  return table(page, "Classification").locator("tbody tr").filter({ has: page.getByRole("rowheader", { name: field }) });
}

test("setup: two accounts committed, closes and security types fetched from the recorded provider", async ({ page }) => {
  await signIn(page, user, "/#/accounts");
  await expect(page.getByRole("heading", { name: "Accounts" })).toBeVisible();
  for (const a of [
    { name: "E2E H TFSA", type: "TFSA", external_number: "95000001" },
    { name: "E2E H Margin", type: "NON_REGISTERED", external_number: "95000002" },
  ]) {
    const res = await page.request.post("/api/accounts", { data: { broker: "questrade", ...a } });
    expect(res.status()).toBe(201);
  }
  await nav(page, "Imports");
  const form = page.getByRole("form", { name: "Upload export" });
  await form.getByLabel("Broker").selectOption({ label: "Questrade" });
  await form.getByLabel("File").setInputFiles(FILE);
  await form.getByRole("button", { name: "Upload and preview" }).click();
  await expect(page.getByLabel("Row counts")).toContainText("6 ok");
  await page.getByRole("button", { name: "Commit…" }).click();
  await page.getByRole("button", { name: "Commit now" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText("Committed: 6 added");

  // The commit asks market-data for the history; it brings the closes and classifies QZDV as an ETF (D-42).
  await nav(page, "Diversification");
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("region", { name: "Diversification summary" })).toContainText("9,400.00 CAD", {
      timeout: 2000,
    });
    await expect(table(page, "Allocation by sector")).toContainText("Multi-sector fund", { timeout: 2000 });
  }).toPass({ timeout: 60_000 });
});

test("AC-10, AC-11: sector, region and currency allocation, concentration, and what is left out", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Diversification", exact: true })).toBeVisible();
  await expect(page.getByText("CAD market value, as of 2025-11-27")).toBeVisible();

  // QZDV 2,500 + QZBN 2,000 + ZZDV 10 x 150 x 1.40 = 2,100 + CAD cash 1,400 + USD cash 1,000 x 1.40 = 9,400.
  await expect(page.getByRole("region", { name: "Diversification summary" }).getByRole("definition")).toHaveText([
    "9,400.00 CADexcludes 1",
    "QZDV 26.60%",
    "70.21% of 3",
  ]);
  // The stocks have no sector yet: one flagged bucket, last, never dropped.
  await expectRows(table(page, "Allocation by sector"), [
    ["Cash", "2,800.00", "29.79%"],
    ["Multi-sector fund", "2,500.00", "26.60%"],
    [/^Unclassified/, "4,100.00", "43.62%"],
  ]);
  await expect(table(page, "Allocation by sector").locator("tbody tr").last()).toContainText("missing");

  await dimension(page, "Region");
  await expectRows(table(page, "Allocation by region"), [
    ["Canada", "5,900.00", "62.77%"],
    ["United States", "3,500.00", "37.23%"],
  ]);
  await dimension(page, "Currency");
  await expectRows(table(page, "Allocation by currency"), [
    ["CAD", "5,900.00", "62.77%"],
    ["USD", "3,500.00", "37.23%"],
  ]);
  await dimension(page, "Account type");
  await expectRows(table(page, "Allocation by account type"), [
    ["TFSA", "5,900.00", "62.77%"],
    ["Non-registered", "3,500.00", "37.23%"],
  ]);

  await expectRows(table(page, "Left out"), [["QZDX", "E2E H TFSA", "No price"]]);
});

test("AC-13: a classification override moves the value and keeps the original", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Diversification", exact: true })).toBeVisible();

  await openSecurity(page, "QZBN");
  await expect(page.getByText("STOCK · trades in CAD")).toBeVisible(); // classified from instrumentType
  await expect((await classificationRow(page, "Sector")).getByRole("cell")).toHaveText([
    "Unclassifiedmissing",
    "Unclassified",
    "–",
  ]);
  const form = page.getByRole("form", { name: "Override classification" });
  await form.getByLabel("Field").selectOption({ label: "Sector" });
  await form.getByLabel("Value").selectOption({ label: "Financials" });
  await form.getByLabel("Reason").fill("Annual report: a bank");
  await form.getByRole("button", { name: "Override classification" }).click();
  await expect((await classificationRow(page, "Sector")).getByRole("cell")).toHaveText([
    "Financials",
    "Your override",
    "Unclassified",
  ]);
  await expect(table(page, "Classification overrides").locator("tbody tr")).toHaveCount(1);

  // An exposure region for the ETF, then removed: the default comes back and the override stays listed.
  await openSecurity(page, "QZDV");
  await expect(page.getByText("ETF · trades in CAD")).toBeVisible();
  const f2 = page.getByRole("form", { name: "Override classification" });
  await f2.getByLabel("Field").selectOption({ label: "Region" });
  await f2.getByLabel("Value").selectOption({ label: "International developed" });
  await f2.getByLabel("Reason").fill("Holds EAFE stocks");
  await f2.getByRole("button", { name: "Override classification" }).click();
  await expect((await classificationRow(page, "Region")).getByRole("cell")).toHaveText([
    "International developed",
    "Your override",
    "Canada",
  ]);

  await nav(page, "Diversification");
  await expectRows(table(page, "Allocation by sector"), [
    ["Cash", "2,800.00", "29.79%"],
    ["Multi-sector fund", "2,500.00", "26.60%"],
    ["Financials", "2,000.00", "21.28%"],
    [/^Unclassified/, "2,100.00", "22.34%"],
  ]);
  await dimension(page, "Region");
  await expectRows(table(page, "Allocation by region"), [
    ["United States", "3,500.00", "37.23%"],
    ["Canada", "3,400.00", "36.17%"],
    ["International developed", "2,500.00", "26.60%"],
  ]);

  await openSecurity(page, "QZDV");
  await table(page, "Classification overrides").getByRole("button", { name: "Remove" }).click();
  await expect((await classificationRow(page, "Region")).getByRole("cell")).toHaveText(["Canada", "Default", "–"]);
  await expect(table(page, "Classification overrides").locator("tbody tr").first()).toContainText("Removed");
});

test("AC-10: targets and drift, flagged when they do not add up to 100%", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Diversification", exact: true })).toBeVisible();

  const editor = page.getByRole("form", { name: "Edit targets" });
  await expect(page.getByRole("group", { name: "Targets for" }).getByRole("button", { name: "Sector" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  for (const [bucket, pct] of [
    ["Financials", "30"],
    ["Multi-sector fund", "40"],
    ["Cash", "20"],
  ]) {
    await editor.getByRole("button", { name: "Add target" }).click();
    await editor.getByLabel("Sector").last().selectOption({ label: bucket });
    await editor.getByLabel("Target %").last().fill(pct);
  }
  await expect(editor.getByLabel("Target sum")).toHaveText("Sum: 90%");
  await editor.getByRole("button", { name: "Save targets" }).click();

  await expect(page.getByRole("note")).toHaveText(
    "Targets for sector add up to 90%, not 100%. They are shown as entered.",
  );
  // Variance = share - target, and value - target x 9,400.
  await expectRows(table(page, "Allocation by sector"), [
    ["Cash", "2,800.00", "29.79%", "20.00%", "+9.79 pp", "+920.00"],
    ["Multi-sector fund", "2,500.00", "26.60%", "40.00%", "-13.40 pp", "-1,260.00"],
    ["Financials", "2,000.00", "21.28%", "30.00%", "-8.72 pp", "-820.00"],
    [/^Unclassified/, "2,100.00", "22.34%", "0.00%", "+22.34 pp", "+2,100.00"],
  ]);
  await page.reload();
  await expect(table(page, "Allocation by sector").locator("tbody tr").first()).toContainText("+920.00");

  // Saving again: the rows read back carry updated_at, which must not be sent (the API refuses unknown fields).
  await editor.getByRole("button", { name: "Add target" }).click();
  await editor.getByLabel("Sector").last().selectOption({ label: "Energy" });
  await editor.getByLabel("Target %").last().fill("10");
  await expect(editor.getByLabel("Target sum")).toHaveText("Sum: 100%");
  await editor.getByRole("button", { name: "Save targets" }).click();
  await expect(page.getByText("Targets for sector add up to 90%, not 100%.")).toHaveCount(0);
  await expect(editor.getByRole("alert")).toHaveCount(0);
  const saved = (await (await page.request.get("/api/targets")).json()).targets.sector;
  expect(saved.map((t: { bucket: string; target_pct: string }) => `${t.bucket} ${t.target_pct}`).sort()).toEqual([
    "Cash 20",
    "Energy 10",
    "Financials 30",
    "Multi-sector fund 40",
  ]);
});

test("D-43: classifications by hand in the bulk editor and from a CSV file", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Diversification", exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Edit classifications" }).click();
  await expect(page.getByRole("heading", { name: "Classifications" })).toBeVisible();
  const grid = table(page, "Classifications");
  await expect(grid.getByRole("rowheader")).toHaveText([/^QZBN/, /^QZDV/, /^QZDX/, /^ZZDV/]);
  await expect(grid.getByLabel("Sector of QZBN")).toHaveValue("Financials"); // the AC-13 override
  await expect(grid.getByLabel("Country of ZZDV")).toHaveValue("US"); // the listing's default

  // Two cells of the US stock, saved together under one reason.
  await grid.getByLabel("Sector of ZZDV").selectOption({ label: "Information Technology" });
  await grid.getByLabel("Industry of ZZDV").fill("Software");
  await expect(grid.getByLabel("Sector of ZZDV")).toHaveClass(/edited/);
  const form = page.getByRole("form", { name: "Edit classifications" });
  await form.getByLabel("Reason (applies to every change)").fill("Annual report");
  await form.getByRole("button", { name: "Save 2 changes" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Saved:" })).toHaveText("Saved: 2 set, 0 removed.");
  await expect(grid.getByLabel("Sector of ZZDV")).toHaveClass(/basis-override/);

  // The export holds the saved values, one row per security.
  const exported = await (await page.request.get("/api/classifications/csv")).text();
  expect(exported.trim().split("\n")).toHaveLength(5);
  expect(exported).toContain(",ZZDV,");
  expect(exported).toContain(",stock,Information Technology,Software,Equity,US,United States,");

  // A file edited in a spreadsheet: the bank's sector emptied (its override goes), an unknown symbol, a note column.
  await page.getByLabel("Import CSV").setInputFiles({
    name: "classifications.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("symbol,sector,notes\nQZBN,,check later\nQZZZ,Energy,\n"),
  });
  const summary = page.getByRole("status").filter({ hasText: "Read 2 rows" });
  await expect(summary).toContainText("1 change loaded into the table for review. 1 problem: those lines were skipped.");
  await expect(summary).toContainText("Line 3, symbol: QZZZ is not a symbol in your ledger");
  await expect(summary).toContainText("Ignored columns: notes");
  await expect(grid.getByLabel("Sector of QZBN")).toHaveClass(/edited/);
  await form.getByLabel("Reason (applies to every change)").fill("Not sure yet");
  await form.getByRole("button", { name: "Save 1 change" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Saved:" })).toHaveText("Saved: 0 set, 1 removed.");

  // ZZDV moves to Information Technology; the bank is unclassified again.
  await nav(page, "Diversification");
  const sector = table(page, "Allocation by sector");
  await expect(sector.locator("tbody tr").filter({ hasText: "Information Technology" })).toContainText("2,100.00");
  await expect(sector.locator("tbody tr").filter({ hasText: "Unclassified" })).toContainText("2,000.00");
});

test("FR-1: another user sees none of this", async ({ page }, testInfo) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Diversification", exact: true })).toBeVisible();
  const accounts = (await (await page.request.get("/api/allocation")).json()).accounts.map((a: { id: string }) => a.id);
  expect(accounts).toHaveLength(2);
  await page.context().clearCookies();

  const other = { email: `e2e-b-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_B ?? "" };
  await signIn(page, other, "/");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await nav(page, "Diversification");
  await expect(page.getByText("Nothing with a market value in this scope yet.")).toBeVisible();
  const targets = await (await page.request.get("/api/targets")).json();
  expect(targets.targets.sector).toHaveLength(0);
  for (const id of accounts) {
    expect((await page.request.get(`/api/allocation?scope=account:${id}`)).status()).toBe(404);
  }
});
