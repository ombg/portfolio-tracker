import { fileURLToPath } from "node:url";
import { expect, test, type Locator, type Page } from "@playwright/test";

// PRD AC-12: see the last and next refresh, the market-data status and when each value was observed (FR-6).
// PRD AC-13 (price, FX): override a missing or wrong price or FX rate without losing the provider's data (FR-5).
// User E imports testdata/questrade/synthetic_market; market-data answers from testdata/market/e2e with the clock
// fixed at 2025-11-27 22:00 UTC (D-39). Both READMEs show the expected numbers worked by hand (D-20).

const FILE = fileURLToPath(new URL("../../../testdata/questrade/synthetic_market/activities.csv", import.meta.url));
const TABLE = "Holdings in E2E E TFSA";

let user = { email: "", password: "" };
let other = { email: "", password: "" };

test.describe.configure({ mode: "serial" });
// Times are shown in the browser's zone and locale; pin them so the expected text is the same everywhere.
test.use({ timezoneId: "America/Toronto", locale: "en-US" });

test.beforeAll(({}, testInfo) => {
  user = { email: `e2e-e-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_E ?? "" };
  other = { email: `e2e-d-${testInfo.project.name}@example.test`, password: process.env.E2E_PASSWORD_D ?? "" };
  expect(user.password, "run through make e2e").not.toBe("");
});

async function signIn(page: Page, who = user) {
  await page.goto("/#/accounts");
  await page.getByLabel("Email").fill(who.email);
  await page.getByLabel("Password").fill(who.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Accounts" })).toBeVisible();
}

function nav(page: Page, name: string) {
  return page.getByRole("navigation", { name: "Main" }).getByRole("link", { name }).click();
}

async function expectRows(table: Locator, rows: (string | RegExp)[][]) {
  await expect(table.locator("tbody tr")).toHaveCount(rows.length);
  for (let i = 0; i < rows.length; i++) {
    await expect(table.locator("tbody tr").nth(i).getByRole("cell")).toHaveText(rows[i]);
  }
}

const QZMK = "QZMK (TSX)SYNTHETIC MARKET ETF";
const QZNP = "QZNP (TSX)SYNTHETIC NOPRICE CORP";
const QZST = "QZST (TSX)SYNTHETIC STALE TRUST";
const ZZMU = "ZZMU (US)ZEDCO MARKET SYNTHETIC INC";
// A time as the pinned browser shows it: WebKit writes "Nov 27, 2025 at 5:00 PM", the others a comma, and some
// engines put a narrow no-break space before PM.
const TIME = (day: string, time: string) => `${day}, 2025(?:,| at) ${time}\\sPM`;
const at = (day: string, time: string) => new RegExp(TIME(day, time));

function holdings(page: Page) {
  return page.getByRole("table", { name: TABLE });
}

test("setup: the synthetic account committed and its history fetched from the recorded provider", async ({ page }) => {
  await signIn(page);
  const res = await page.request.post("/api/accounts", {
    data: { broker: "questrade", name: "E2E E TFSA", type: "TFSA", external_number: "92000001" },
  });
  expect(res.status()).toBe(201);
  await nav(page, "Imports");
  const form = page.getByRole("form", { name: "Upload export" });
  await form.getByLabel("Broker").selectOption({ label: "Questrade" });
  await form.getByLabel("File").setInputFiles(FILE);
  await form.getByRole("button", { name: "Upload and preview" }).click();
  await expect(page.getByLabel("Row counts")).toHaveText("7 ok");
  await page.getByRole("button", { name: "Commit…" }).click();
  await page.getByRole("button", { name: "Commit now" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Committed:" })).toContainText("Committed: 7 added");

  // The commit asks market-data for the new securities' history; it arrives in the background.
  await nav(page, "Holdings");
  await expect(async () => {
    await page.reload();
    await expect(holdings(page).getByRole("row", { name: /QZMK/ })).toContainText("550.00", { timeout: 1000 });
  }).toPass({ timeout: 30_000 });
});

test("AC-12: the status card says when prices were refreshed, what is next and what is missing", async ({ page }) => {
  await signIn(page);
  await nav(page, "Holdings");
  const card = page.getByRole("region", { name: "Market data status" });
  await expect(card.locator(".market-state")).toHaveText("Partial: some prices could not be refreshed");
  await expect(card).toContainText(at("Nov 27", "5:00")); // the last successful run, at the fixed clock
  await expect(card).toContainText("Market closed - last close 2025-11-27");
  await expect(card).toContainText("None scheduled"); // a fixed clock schedules nothing
  await expect(card).toContainText("1 stale");
  await expect(card).toContainText("1 without a price");

  // Each value with what it is based on; the stale one amber and tagged; the unknown one never 0 (NFR-4).
  await expectRows(holdings(page), [
    [QZMK, "20", "25.00 CAD", "500.00 CAD", "500.00", "550.00", "50.00", "56.82%", "0.00", "0.00"],
    [QZNP, "4", "50.00 CAD", "200.00 CAD", "200.00", "No price", "–", "–", "0.00", "0.00"],
    [QZST, "10", "10.00 CAD", "100.00 CAD", "100.00", "110.00Stale", "10.00", "11.36%", "0.00", "0.00"],
    [ZZMU, "2", "100.00 USD", "200.00 USD", "274.00", "308.00", "34.00", "31.82%", "0.00", "0.00"],
  ]);
  const value = (name: RegExp) => holdings(page).getByRole("row", { name }).locator("td").nth(5).locator("span").first();
  await expect(value(/QZMK/)).toHaveAttribute("title", at("Nov 27", "4:00"));
  await expect(value(/QZMK/)).toHaveAttribute("title", /^price 27\.5 CAD from yahoo at /);
  await expect(value(/QZST/)).toHaveAttribute("title", new RegExp(`^price 11 CAD from yahoo at ${TIME("Nov 21", "4:00")} \\(stale\\)$`));
  await expect(value(/ZZMU/)).toHaveAttribute("title", /^price 110 USD from yahoo at .*; FX 1\.4 USD\/CAD from boc at /);
  await expect(page.getByLabel("Totals")).toContainText("Market value968.00 CADexcludes 1 position without a value");

  // The details page lists what is stale and what has no price.
  await card.getByRole("link", { name: "Market data details" }).click();
  await expect(page.getByRole("heading", { name: "Market data" })).toBeVisible();
  await expectRows(page.getByRole("table", { name: "Stale prices" }), [
    ["QZST (TSX)", "11 CAD", at("Nov 21", "4:00"), "yahoo"],
  ]);
  await expect(page.getByRole("list", { name: "Without a price" })).toHaveText("QZNP (TSX) SYNTHETIC NOPRICE CORP");

  // The USD buy without a broker rate shows the Bank of Canada rate of its day (D-6).
  await nav(page, "Holdings");
  await holdings(page).getByRole("link", { name: "ZZMU (US)" }).click();
  await expect(page.getByRole("table", { name: "Ledger rows" }).locator("tbody tr").first()).toContainText(
    "-200.00 USD@ 1.37 BoC",
  );
});

test("AC-13: a price override values a security the provider does not know, until it is removed", async ({ page }) => {
  await signIn(page);
  await nav(page, "Holdings");
  await holdings(page).getByRole("link", { name: "QZNP (TSX)" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("QZNP (TSX) SYNTHETIC NOPRICE CORP");
  await expect(page.getByText("No price overrides.")).toBeVisible();

  const form = page.getByRole("form", { name: "Override price" });
  await form.getByRole("button", { name: "Override price" }).click(); // the browser asks for the fields first
  await expect(page.getByRole("table", { name: "Price overrides" })).toHaveCount(0);
  await form.getByLabel("Date").fill("2025-11-27");
  await form.getByLabel("Price (CAD)").fill("52.50");
  await form.getByLabel("Reason").fill("Broker statement, synthetic");
  await form.getByRole("button", { name: "Override price" }).click();
  await expectRows(page.getByRole("table", { name: "Price overrides" }), [
    ["2025-11-27", "52.5 CAD", "Broker statement, synthetic", /2026|2025|20\d\d/, "Remove"],
  ]);
  await expect(page.getByLabel("Combined position")).toContainText("210.00Override");
  await expect(page.getByLabel("Valuation basis")).toHaveText(
    'Valued with price 52.5 CAD from your override of 2025-11-27 ("Broker statement, synthetic").',
  );

  await nav(page, "Holdings");
  await expectRows(holdings(page), [
    [QZMK, "20", "25.00 CAD", "500.00 CAD", "500.00", "550.00", "50.00", "46.69%", "0.00", "0.00"],
    [QZNP, "4", "50.00 CAD", "200.00 CAD", "200.00", "210.00Override", "10.00", "17.83%", "0.00", "0.00"],
    [QZST, "10", "10.00 CAD", "100.00 CAD", "100.00", "110.00Stale", "10.00", "9.34%", "0.00", "0.00"],
    [ZZMU, "2", "100.00 USD", "200.00 USD", "274.00", "308.00", "34.00", "26.15%", "0.00", "0.00"],
  ]);
  const card = page.getByRole("region", { name: "Market data status" });
  await expect(card.locator(".market-state")).toHaveText("Some prices are stale");
  await expect(card).not.toContainText("without a price");

  // Removing it keeps the record (superseded, NFR-3) and the provider's state returns.
  await nav(page, "Market data");
  const list = page.getByRole("table", { name: "Price overrides" });
  await expectRows(list, [["QZNP", "2025-11-27", "52.5 CAD", "Broker statement, synthetic", /\d/, "Remove"]]);
  await list.getByRole("button", { name: "Remove" }).click();
  await expect(page.getByText("No price overrides.")).toBeVisible(); // the Market data page lists active ones
  await expect(page.getByRole("list", { name: "Without a price" })).toHaveText("QZNP (TSX) SYNTHETIC NOPRICE CORP");
  await page.getByRole("list", { name: "Without a price" }).getByRole("link").click();
  await expect(page.getByRole("table", { name: "Price overrides" }).locator("tbody tr")).toContainText(
    /2025-11-27.*52\.5 CAD.*Removed/,
  );
  await nav(page, "Holdings");
  await expect(holdings(page).getByRole("row", { name: /QZNP/ }).getByRole("cell").nth(5)).toHaveText("No price");
  await expect(page.getByRole("region", { name: "Market data status" }).locator(".market-state")).toHaveText(
    "Partial: some prices could not be refreshed",
  );
});

test("AC-13: an FX override replaces the current rate, not the trade-date rates, until it is removed", async ({ page }) => {
  await signIn(page);
  await nav(page, "Market data");
  const form = page.getByRole("form", { name: "Override FX rate" });
  await form.getByLabel("Currency").selectOption("USD");
  await form.getByLabel("Date").fill("2025-11-27");
  await form.getByLabel("Rate (CAD per 1 USD)").fill("1.5");
  await form.getByLabel("Reason").fill("Bank wire rate, synthetic");
  await form.getByRole("button", { name: "Override FX rate" }).click();
  const list = page.getByRole("table", { name: "FX overrides" });
  await expectRows(list, [["USD/CAD", "2025-11-27", "1.5", "Bank wire rate, synthetic", /\d/, "Remove"]]);

  await nav(page, "Holdings");
  const zzmu = holdings(page).getByRole("row", { name: /ZZMU/ });
  await expect(zzmu.getByRole("cell")).toHaveText([ZZMU, "2", "100.00 USD", "200.00 USD", "274.00", "330.00Override",
    "56.00", /%$/, "0.00", "0.00"]);
  await expect(zzmu.locator("td").nth(5).locator("span").first()).toHaveAttribute(
    "title",
    /; FX 1\.5 USD\/CAD from your override of 2025-11-27 \("Bank wire rate, synthetic"\)$/,
  );
  // The June buy keeps the Bank of Canada rate of its own day.
  await holdings(page).getByRole("link", { name: "ZZMU (US)" }).click();
  await expect(page.getByRole("table", { name: "Ledger rows" }).locator("tbody tr").first()).toContainText("@ 1.37 BoC");

  await nav(page, "Market data");
  await list.getByRole("button", { name: "Remove" }).click();
  await expect(list.locator("tbody tr").first()).toContainText(/Removed/);
  await nav(page, "Holdings");
  await expect(holdings(page).getByRole("row", { name: /ZZMU/ }).getByRole("cell").nth(5)).toHaveText("308.00");
});

test("FR-1: another user sees none of these overrides and values nothing with them", async ({ page }) => {
  await signIn(page, other);
  for (const path of ["/api/overrides/prices", "/api/overrides/fx"]) {
    const res = await page.request.get(path);
    expect(res.status()).toBe(200);
    expect((await res.json()).overrides, path).toEqual([]);
  }
  await nav(page, "Market data");
  await expect(page.getByText("No price overrides.")).toBeVisible();
  await expect(page.getByText("No FX overrides.")).toBeVisible();
  await expect(page.getByText(/QZ(MK|NP|ST)|ZZMU/)).toHaveCount(0);
});
