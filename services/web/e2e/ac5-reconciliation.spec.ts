import { expect, test, type Locator, type Page } from "@playwright/test";
import { fileURLToPath } from "node:url";

// AC-5 (reconcile imported holdings and cash to a broker snapshot and see unresolved differences), FR-4, D-11, D-44.
// User I imports testdata/questrade/synthetic_reconciliation: an activity export, then the broker's Investment
// Summary of the same account with one planted difference (QZRB 55 at the broker, 50 in the ledger). Every number is
// worked by hand in the fixture's README. The stack's clock is fixed at 2025-11-27.

test.describe.configure({ mode: "serial" });

const DIR = "../../../testdata/questrade/synthetic_reconciliation/";
const ACTIVITIES = fileURLToPath(new URL(DIR + "activities.csv", import.meta.url));
const SUMMARY = fileURLToPath(new URL(DIR + "InvestmentSummary_20251127.xlsx", import.meta.url));

let user = { email: "", password: "" };
test.beforeEach(({}, testInfo) => {
  user = { email: `e2e-i-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_I ?? "" };
});

async function signIn(page: Page, who = user, path = "/#/reconciliation") {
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

async function upload(page: Page, file: string) {
  await nav(page, "Imports");
  const form = page.getByRole("form", { name: "Upload export" });
  await form.getByLabel("Broker").selectOption({ label: "Questrade" });
  await form.getByLabel("File").setInputFiles(file);
  await form.getByRole("button", { name: "Upload and preview" }).click();
}

async function commit(page: Page) {
  await page.getByRole("button", { name: "Commit…" }).click();
  await page.getByRole("button", { name: "Commit now" }).click();
}

test("setup: the account and its activity history", async ({ page }) => {
  await signIn(page, user, "/#/accounts");
  await expect(page.getByRole("heading", { name: "Accounts" })).toBeVisible();
  const res = await page.request.post("/api/accounts", {
    data: { broker: "questrade", name: "E2E I TFSA", type: "TFSA", external_number: "96000001" },
  });
  expect(res.status()).toBe(201);
  await upload(page, ACTIVITIES);
  await expect(page.getByLabel("Row counts")).toContainText("3 ok");
  await commit(page);
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText("Committed: 3 added");
});

test("AC-5: a holdings file is previewed and saved as a snapshot, never as ledger rows", async ({ page }) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Reconciliation" })).toBeVisible();
  await expect(page.getByText("No snapshots yet.")).toBeVisible();

  await upload(page, SUMMARY);
  await expect(page.getByRole("heading", { name: "InvestmentSummary_20251127.xlsx" })).toBeVisible();
  await expect(page.getByText("holdings snapshot")).toBeVisible();
  await expect(page.getByLabel("Row counts")).toHaveText("4 ok");
  await expect(page.getByRole("status").filter({ hasText: "lines will be saved" })).toHaveText(
    "4 lines will be saved as a broker snapshot for reconciliation. Nothing is written to the ledger.",
  );
  const rows = table(page, "Import rows").locator("tbody tr");
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toContainText("Cash");
  await expect(rows.nth(0)).toContainText("2500 CAD");
  await expect(rows.nth(3)).toContainText("QZRB (TSX)");
  await expect(rows.nth(3)).toContainText("55");
  await commit(page);
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText(
    "Committed: 4 lines saved in 1 snapshot(s); nothing was written to the ledger.",
  );
});

test("AC-5: the planted difference stays visible until accepted with a note", async ({ page }) => {
  await signIn(page);
  const snapshots = table(page, "Snapshots");
  await expect(snapshots.locator("tbody tr")).toHaveCount(1);
  const row = snapshots.locator("tbody tr").first();
  await expect(row.getByRole("rowheader")).toHaveText("2025-11-27");
  await expect(row.getByRole("cell")).toHaveText([
    "E2E I TFSA",
    "InvestmentSummary_20251127.xlsx",
    "1 differenceunresolved",
    "3",
  ]);

  await row.getByRole("link", { name: "2025-11-27" }).click();
  await expect(page.getByRole("heading", { name: "E2E I TFSA · 2025-11-27" })).toBeVisible();
  await expect(page.getByRole("status", { name: "Result" })).toHaveText(
    "1 unresolved difference, 3 matched. Import the missing history, add a correction, or accept a difference with a note.",
  );
  const lines = table(page, "Reconciliation lines").locator("tbody tr");
  await expect(lines.getByRole("rowheader")).toHaveText([/^QZRB/, /^QZRC/, "Cash CAD", "Cash USD"]);
  await expect(lines.nth(0).getByRole("cell").nth(0)).toHaveText("55");
  await expect(lines.nth(0).getByRole("cell").nth(1)).toHaveText("50");
  await expect(lines.nth(0).getByRole("cell").nth(2)).toHaveText("-5");
  await expect(lines.nth(0).getByRole("cell").nth(3)).toHaveText("Quantity differs");
  for (const i of [1, 2, 3]) await expect(lines.nth(i).getByRole("cell").nth(3)).toHaveText("Matched");

  // Accept with a note: reconciled, and the note is kept.
  const form = page.getByRole("form", { name: "Accept difference of QZRB" });
  await form.getByLabel("Note for QZRB").fill("Five shares bought before the export starts");
  await form.getByRole("button", { name: "Accept" }).click();
  await expect(page.getByRole("status", { name: "Result" })).toHaveText(
    "Reconciled: every line matches or is accepted (1).",
  );
  await expect(lines.nth(0)).toContainText("Accepted: Five shares bought before the export starts");
  await expect(table(page, "Accepted differences").locator("tbody tr")).toHaveCount(1);

  await nav(page, "Reconciliation");
  await expect(table(page, "Snapshots").locator("tbody tr").first().getByRole("cell").nth(2)).toHaveText(
    "Reconciled (1 accepted)",
  );

  // Removing the acceptance brings the difference back; the acceptance stays in the history.
  await page.getByRole("link", { name: "2025-11-27" }).click();
  await page.getByRole("button", { name: "Remove acceptance of QZRB" }).click();
  await expect(page.getByRole("status", { name: "Result" })).toContainText("1 unresolved difference");
  await expect(table(page, "Accepted differences").locator("tbody tr").first()).toContainText("removed");
});

test("FR-1: another user sees none of this", async ({ page }, testInfo) => {
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Reconciliation" })).toBeVisible();
  const ids = (await (await page.request.get("/api/reconciliation")).json()).snapshots.map((s: { id: string }) => s.id);
  expect(ids).toHaveLength(1);
  await page.context().clearCookies();

  const other = { email: `e2e-b-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_B ?? "" };
  await signIn(page, other, "/");
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await nav(page, "Reconciliation");
  await expect(page.getByText("No snapshots yet.")).toBeVisible();
  expect((await page.request.get(`/api/reconciliation/snapshots/${ids[0]}`)).status()).toBe(404);
});
