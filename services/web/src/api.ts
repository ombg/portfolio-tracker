// Thin client for portfolio-api (specs/architecture.md). Same origin: Caddy serves the app and proxies /api.

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public field?: string,
    // The whole error body, for errors that carry more than a message (duplicate_file, unresolved_securities).
    public data: Record<string, unknown> = {},
  ) {
    super(message);
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    // Writes must be JSON (D-33); GETs carry no body.
    headers: method === "GET" ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? (method === "GET" ? undefined : "{}") : JSON.stringify(body),
  });
  return decode<T>(res);
}

async function decode<T>(res: Response): Promise<T> {
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new ApiError(res.status, data.error ?? "unknown", data.message ?? res.statusText, data.field, data);
  }
  return data as T;
}

// Uploads are multipart; the header is the CSRF guard for this one non-JSON write (D-36). The browser sets the
// multipart Content-Type with its boundary.
async function upload(file: File, broker: string, accountId: string | null): Promise<UploadResult> {
  const form = new FormData();
  form.append("broker", broker);
  if (accountId) form.append("account_id", accountId);
  form.append("file", file);
  const res = await fetch("/api/imports", {
    method: "POST",
    credentials: "same-origin",
    headers: { "X-Requested-With": "portfolio-tracker" },
    body: form,
  });
  return decode<UploadResult>(res);
}

export interface Profile {
  id: string;
  email: string;
  display_name: string;
  reporting_currency: string;
}

export interface Broker {
  code: string;
  name: string;
}

export interface Currency {
  code: string;
  name: string;
  minor_units: number;
}

export const ACCOUNT_TYPES = ["TFSA", "FHSA", "RRSP", "RESP", "NON_REGISTERED", "OTHER"] as const;
export type AccountType = (typeof ACCOUNT_TYPES)[number];
export type AccountStatus = "open" | "closed" | "archived";
export type Management = "self_directed" | "robo";

export interface Account {
  id: string;
  name: string;
  broker: Broker;
  external_number: string | null;
  type: AccountType;
  is_registered: boolean;
  base_currency: string;
  status: AccountStatus;
  management: Management;
  analysis_level: "security" | "account";
  opened_on: string | null;
  closed_on: string | null;
  notes: string | null;
  created_at: string;
  updated_at: string;
}

export type AccountInput = Partial<{
  broker: string;
  name: string;
  type: AccountType;
  is_registered: boolean;
  base_currency: string;
  external_number: string | null;
  management: Management;
  status: AccountStatus;
  opened_on: string | null;
  closed_on: string | null;
  notes: string | null;
}>;

export type ImportStatus = "parsed" | "needs_review" | "committed" | "discarded" | "failed";
export type RowStatus = "ok" | "warning" | "error" | "duplicate" | "skipped" | "excluded";
export const ROW_STATUSES: RowStatus[] = ["error", "warning", "ok", "duplicate", "skipped", "excluded"];

// Row counts per status; a failed batch carries `failure` instead; committed batches add inserted/duplicate.
export type ImportCounts = Partial<Record<RowStatus | "inserted" | "snapshots" | "lines" | "replaced", number>> & {
  failure?: string;
  not_in_snapshot?: string[]; // snapshot batches: tracked accounts the file does not list (D-44)
};

export interface ImportSummary {
  id: string;
  status: ImportStatus;
  kind: "activities" | "snapshot" | "opening"; // snapshot: a broker holdings file; opening: opening positions (D-44)
  broker: Broker;
  target_account_id: string | null;
  accounts: { id: string; name: string }[];
  file: { id: string; name: string; size: number; sha256: string; uploaded_at: string };
  parser: string;
  parser_version: string;
  counts: ImportCounts;
  can_commit: boolean;
  created_at: string;
  committed_at: string | null;
}

export interface RowMessage {
  level: "info" | "warning" | "error";
  code: string;
  text: string;
}

// The parser's proposal for one ledger row (specs/data-model.md, "Normalized import row"). Decimals are strings.
export interface NormalizedRow {
  account_id?: string;
  type?: string;
  trade_date?: string;
  security?: {
    symbol?: string | null;
    exchange?: string | null;
    broker_code?: string | null;
    security_id?: string | null;
    proposed?: { symbol: string; exchange: string | null; from_row: number } | null;
    name?: string | null;
    security_type?: string | null;
  } | null;
  quantity?: string | null;
  price?: string | null;
  net_amount?: string;
  currency?: string;
  untracked_account?: UntrackedProposal;
  // Snapshot lines (import-snapshots.md, Staged line).
  as_of?: string;
  line?: "position" | "cash";
  cash?: string | null;
  broker_market_value?: string | null;
  value_currency?: string | null;
}

export interface UntrackedProposal {
  number: string;
  account_type?: string;
  proposed_type?: AccountType;
  proposed_management?: Management;
  proposed_base_currency?: string;
}

export interface ImportRow {
  row_no: number;
  status: RowStatus;
  raw: Record<string, unknown>;
  normalized: NormalizedRow | null;
  messages: RowMessage[] | null;
  user_edits: { excluded?: boolean } | null;
  transaction_id?: string;
  outcome?: "inserted" | "duplicate";
}

export interface ImportDetail extends ImportSummary {
  rows: ImportRow[];
  untracked_accounts: { number: string; proposal: UntrackedProposal; rows: number }[];
}

export interface UploadResult {
  batch_id: string;
  source_file_id: string;
  status: ImportStatus;
  counts: ImportCounts;
}

export interface CommitResult {
  inserted: number;
  duplicate: number;
  linked_transfers: number;
  snapshots?: number;
  lines?: number;
  replaced?: number; // opening batch: earlier opening rows it voided (D-24)
}

// Reconciliation (FR-4, AC-5, D-11, D-44): a broker snapshot against the ledger replayed to its day.
export type ReconcileStatus = "matched" | "quantity_difference" | "cash_difference" | "missing_in_ledger" | "missing_in_snapshot";
export interface ReconcileCounts {
  matched: number;
  accepted: number;
  unresolved: number;
}
export interface SnapshotSummary {
  id: string;
  account: { id: string; name: string };
  as_of: string;
  source: "import" | "manual";
  file_name: string | null;
  import_id: string | null;
  note: string | null;
  created_at: string;
  superseded_at: string | null;
  counts: ReconcileCounts;
  status: "reconciled" | "differences";
}
export interface Acceptance {
  id: string;
  security: { id: string; symbol: string | null; name: string } | null;
  currency: string;
  accepted_delta: string;
  note: string;
  created_at: string;
  superseded_at: string | null;
}
export interface ReconcileLine {
  kind: "position" | "cash";
  security: { id: string; symbol: string | null; name: string } | null;
  currency: string | null;
  snapshot: string | null;
  ledger: string;
  delta: string;
  status: ReconcileStatus;
  accepted: boolean;
  acceptance: Acceptance | null;
  stale_acceptance: boolean;
  broker_market_value: string | null;
  value_currency: string | null;
  source_row_no: number | null;
}
// History checks (D-24): an export that starts long after the account opened, and a position the history cannot
// explain.
export interface QualityIssue {
  kind: "history_gap_start" | "negative_holding";
  account: { id: string; name: string };
  security: { id: string; name: string; symbol?: string } | null;
  opened_on?: string;
  first_transaction?: string;
  days?: number;
  since?: string;
  quantity?: string;
}
export interface ManualSnapshotLine {
  security_id?: string;
  quantity?: string;
  currency?: string;
  cash?: string;
}

export interface SnapshotDetail extends SnapshotSummary {
  tolerances: { quantity: string; cash: string };
  lines: ReconcileLine[];
  acceptances: Acceptance[];
}

export type RowEdit = Partial<{
  type: string;
  security: { symbol: string; exchange: string };
  excluded: boolean;
  account_id: string;
}>;

// Same lists as the importer (services/importer/importer/parsers/base.py).
export const LEDGER_TYPES = [
  "BUY", "SELL", "DIVIDEND", "DISTRIBUTION", "DRIP", "DEPOSIT", "WITHDRAWAL", "TRANSFER_IN", "TRANSFER_OUT", "FEE",
  "INTEREST", "FX_CONVERSION", "SPLIT", "SYMBOL_CHANGE", "JOURNAL", "MERGER", "SPIN_OFF", "RETURN_OF_CAPITAL",
  "WITHHOLDING_TAX", "GRANT", "CORRECTION_ADJUSTMENT",
] as const;
export const EXCHANGES = ["TSX", "TSXV", "NEO", "CSE", "US"] as const;

// Holdings (FR-7, D-38). Decimals are strings; null is unknown, never 0 (NFR-4).
export interface HeldSecurity {
  id: string;
  symbol: string | null; // null for a GIC
  exchange: string | null;
  name: string;
  type: string | null; // null: not classified yet
  trading_currency: string;
}

export interface Money {
  currency: string;
  amount: string;
}

export interface PositionFlag {
  code: string;
  date: string;
  transaction_id: string;
}

/** The override a value comes from (FR-5): its id, day and the user's reason. */
export interface OverrideRef {
  id: string;
  date: string;
  reason: string;
}

export interface Valuation {
  price: string;
  price_currency: string;
  price_source: string; // yahoo | override | principal
  price_kind: string; // intraday | close | principal
  price_observed_at: string | null;
  price_override: OverrideRef | null;
  stale: boolean | null; // null: market-data could not say
  fx_rate: string | null;
  fx_source?: string;
  fx_observed_at: string | null;
  fx_override: OverrideRef | null;
}

export type MarketValueReason = "" | "no_price" | "no_fx" | "missing_history";

export interface Position {
  security: HeldSecurity;
  quantity: string;
  book_currency: string;
  avg_cost: string | null;
  book_value: string | null;
  avg_cost_cad: string | null;
  book_value_cad: string | null;
  realized_gain: string | null;
  realized_gain_cad: string | null;
  income: Money[];
  income_cad: string | null;
  market_value: string | null;
  market_value_reason: MarketValueReason;
  unrealized_gain_cad: string | null;
  weight: string | null;
  valuation: Valuation | null;
  flags: PositionFlag[];
  open: boolean;
}

export interface HoldingsAccount {
  id: string;
  name: string;
  type: AccountType;
  broker: Broker;
  is_registered: boolean;
  management: Management;
  status: AccountStatus;
}

export interface AccountHoldings {
  account: HoldingsAccount;
  positions: Position[];
  cash: Money[];
}

export interface CombinedPosition {
  security: HeldSecurity;
  quantity: string;
  book_currency: string | null;
  avg_cost: string | null;
  book_value: string | null;
  avg_cost_cad: string | null;
  book_value_cad: string | null;
  realized_gain_cad: string | null;
  income_cad: string | null;
  market_value: string | null;
  market_value_reason: MarketValueReason;
  unrealized_gain_cad: string | null;
  weight: string | null;
  valuation: Valuation | null;
  accounts: number;
  flags: string[];
  open: boolean;
}

export interface ExcludedAccount {
  account_id: string;
  name: string;
  reason: "managed_account";
}

export interface Total {
  amount: string | null;
  excludes: number;
  reason?: string;
}

export interface HoldingsReport {
  scope: string;
  as_of: string | null;
  accounts: AccountHoldings[];
  securities: CombinedPosition[];
  excluded: ExcludedAccount[];
  totals: {
    book_value_cad: Total;
    realized_gain_cad: Total;
    income_cad: Total;
    market_value: Total;
    unrealized_gain_cad: Total;
    cash: Money[];
  };
}

export interface LedgerRow {
  id: string;
  account: { id: string; name: string };
  type: string;
  trade_date: string;
  quantity: string | null;
  split_ratio: string | null;
  price: string | null;
  commission: string;
  gross_amount: string | null;
  net_amount: string;
  currency: string;
  fx_rate_to_cad: string | null;
  fx_rate: string | null; // the rate the row is converted with
  fx_source?: "broker" | "boc" | "override";
  origin: "import" | "manual" | "opening_balance";
  corrected: boolean;
  source: { file_id: string | null; file_name: string | null; row_no: number | null; import_id: string | null };
}

export interface SecurityDetail {
  security: HeldSecurity;
  symbols: { symbol: string; exchange: string; valid_from: string | null; valid_to: string | null }[];
  positions: { account: HoldingsAccount; position: Position }[];
  combined: CombinedPosition | null;
  excluded: ExcludedAccount[];
  transactions: LedgerRow[];
  classification: Classification;
}

// Classification (FR-5, FR-11, D-9, D-10, D-42): each field's value for this user, its basis and the value without
// the user's override (the provider's or the default). A null value is unclassified.
export const CLASS_FIELDS = ["type", "sector", "industry", "asset_class", "country", "region", "market_cap_group"] as const;
export type ClassField = (typeof CLASS_FIELDS)[number];
export type ClassBasis = "override" | "provider" | "default" | "none";
export interface ClassValue {
  value: string | null;
  basis: ClassBasis;
  without_override: string | null;
  override_id: string | null;
}
export type Classification = Record<ClassField, ClassValue>;

export const CLASS_FIELD_LABELS: Record<ClassField, string> = {
  type: "Type",
  sector: "Sector",
  industry: "Industry",
  asset_class: "Asset class",
  country: "Country (issuer or fund domicile)",
  region: "Region",
  market_cap_group: "Market-cap group",
};

/** The values an override may take; country (two-letter code) and industry are free text. */
export const CLASS_OPTIONS: Partial<Record<ClassField, string[]>> = {
  type: ["stock", "etf", "fund", "reit", "cash_equivalent"],
  sector: [
    "Communication Services", "Consumer Discretionary", "Consumer Staples", "Energy", "Financials", "Health Care",
    "Industrials", "Information Technology", "Materials", "Real Estate", "Utilities", "Multi-sector fund",
    "Fixed income", "Commodity", "Cash",
  ],
  asset_class: ["Equity", "Fixed income", "Cash", "Commodity", "Real estate", "Multi-asset"],
  region: ["Canada", "United States", "International developed", "Emerging markets", "Global"],
  market_cap_group: ["Mega", "Large", "Mid", "Small", "Micro"],
};

export interface ClassificationOverride {
  id: string;
  security: { id: string; symbol: string | null; name: string };
  field: ClassField;
  value: string;
  reason: string;
  created_at: string;
  superseded_at: string | null;
}

// Bulk classification by hand (D-43, Q-25): every security of the ledger with its classification; a CSV file is read
// back as changes to review, then saved with the editor's changes as one batch.
export interface SecurityClassification {
  security: HeldSecurity;
  classification: Classification;
}
/** One cell: a value sets the user's override, null removes it (the provider's or the default value returns). */
export interface ClassificationChange {
  security_id: string;
  field: ClassField;
  value: string | null;
}
export interface ClassificationCSVResult {
  changes: (ClassificationChange & { line: number; from: string | null })[];
  errors: { line: number; column?: string; message: string }[];
  ignored_columns: string[];
  rows: number;
}
export interface ClassificationBatchResult {
  created: number;
  removed: number;
  unchanged: number;
}
/** The 422 of a rejected batch: what is wrong with each change, by its index; nothing was saved. */
export interface BatchItemError {
  index: number;
  field: string;
  message: string;
}

// Diversification (FR-11, AC-10, AC-11, D-42): current market value in CAD per bucket of each dimension.
export const ALLOCATION_DIMENSIONS = [
  "sector", "industry", "asset_class", "market_cap_group", "country", "region", "currency", "broker", "account_type",
  "security",
] as const;
export type AllocationDimension = (typeof ALLOCATION_DIMENSIONS)[number];

export interface AllocationBucket {
  key: string;
  label: string;
  value: string;
  share: string;
  lines: number;
  unclassified: boolean;
  target: string | null; // shares; set when the dimension has targets (a bucket without one has 0)
  variance_share: string | null;
  variance_value: string | null;
}

export const TARGET_DIMENSIONS = ["sector", "asset_class", "region", "currency"] as const;
export type TargetDimension = (typeof TARGET_DIMENSIONS)[number];
export interface TargetRow {
  bucket: string;
  target_pct: string;
  updated_at?: string; // set on rows read back, never sent
}

export interface AllocationHolding {
  key: string;
  label: string;
  value: string;
  share: string;
}

export interface AllocationReport {
  scope: string;
  as_of: string;
  currency: string;
  accounts: HoldingsAccount[];
  securities: HeldSecurity[];
  total: string | null;
  excluded: {
    kind: "position" | "cash" | "managed";
    account_id: string;
    security_id?: string;
    label: string;
    reason: "no_price" | "fx_missing" | "negative_cash";
    currency?: string;
    amount?: string;
  }[];
  dimensions: {
    key: AllocationDimension;
    buckets: AllocationBucket[];
    targets: { sum_pct: string; flag?: "targets_not_100" } | null;
  }[];
  concentration: { largest: AllocationHolding | null; top10_share: string | null; top: AllocationHolding[]; count: number };
}

// Market data status (FR-6, AC-12, D-39), seen through the caller's securities.
export type MarketState = "success" | "partial" | "failed" | "stale" | "off" | "unavailable" | "never";

export interface MarketRun {
  kind: "intraday" | "close" | "backfill";
  started_at: string | null;
  finished_at: string | null;
  status: "running" | "success" | "partial" | "failed";
  errors: Record<string, string>;
}

export interface MarketStatus {
  state: MarketState;
  provider: string | null;
  market_open: boolean | null;
  last_close_date: string | null;
  last_success_at: string | null;
  last_run_at: string | null;
  last_run_status: string | null;
  next_run_at: string | null;
  stale: { security: HeldSecurity; price: string; currency: string; observed_at: string; source: string }[];
  unpriced: HeldSecurity[];
  runs: MarketRun[];
}

// Price and FX overrides (FR-5, AC-13): removing one supersedes it; the row stays with superseded_at.
export interface PriceOverride {
  id: string;
  security: { id: string; symbol: string | null; name: string };
  date: string;
  price: string;
  currency: string;
  reason: string;
  created_at: string;
  superseded_at: string | null;
}

export interface FXOverride {
  id: string;
  base: string;
  quote: string;
  date: string;
  rate: string;
  reason: string;
  created_at: string;
  superseded_at: string | null;
}

// ---- performance (FR-9, AC-6, AC-7, D-40) ----

export interface Quality {
  status: "ok" | "degraded";
  flags: { code: string; days: number }[];
}

export interface ReturnResult {
  return: string | null; // a fraction; null = not available, see reason
  annualised: boolean;
  reason?: "no_capital" | "too_few_flows" | "one_sign" | "no_root" | "no_value";
  from: string;
  to: string;
  data_quality: Quality;
}

export interface PeriodReturns {
  key: string; // ytd | inception | a year
  twr: ReturnResult;
  mwr: ReturnResult;
}

export interface ScopeValue {
  total: string | null;
  market_value: string;
  cash: string;
  excluded: number;
  net_contributions: string;
  gain: string | null;
  income: string;
  fees: string;
  data_quality: Quality;
}

export interface ScopeReport {
  scope: string;
  account: HoldingsAccount | null;
  inception: string | null;
  value: ScopeValue;
  returns: PeriodReturns[];
}

export interface SecurityPerformance {
  security_id: string;
  as_of: string;
  accounts: { account: HoldingsAccount; returns: PeriodReturns[] }[];
  combined: { returns: PeriodReturns[]; excluded: { account_id: string; name: string; reason: string }[] } | null;
}

export interface PerformanceReport {
  as_of: string;
  currency: string;
  scopes: ScopeReport[];
  chart_scope: string;
  series: { date: string; value: string; net_contributions: string }[];
}

// ---- income (FR-10, AC-9, D-41) ----

export interface IncomeAmounts {
  gross: string | null; // CAD; null when every payment counted is unknown
  withholding: string | null;
  net: string | null;
  payments: number;
  excluded: number; // payments left out (no FX rate)
}

export interface IncomeGroup extends IncomeAmounts {
  key: string;
  native?: { gross: string; withholding: string; net: string };
}

export type IncomeKind = "dividend" | "distribution" | "interest" | "withholding_adjustment";

export interface IncomePayment {
  id: string;
  account_id: string;
  security_id?: string;
  kind: IncomeKind;
  date: string;
  currency: string;
  gross: string;
  withholding: string;
  net: string;
  gross_cad: string | null;
  withholding_cad: string | null;
  net_cad: string | null;
  drip_shares: string | null;
  drip_amount: string | null;
  flags: string[];
}

export interface IncomeEstimate {
  account_id: string;
  security_id: string;
  quantity: string;
  payments_per_year: number;
  latest_amount: string | null;
  latest_ex_date: string | null;
  currency: string;
  forward_income: string | null;
  forward_income_cad: string | null;
  forward_yield: string | null;
  trailing_yield: string | null;
  yield_on_cost: string | null;
  reason?: "no_recent_dividends" | "no_dividend_data" | "fx_missing";
}

export interface IncomeReport {
  scope: string;
  as_of: string;
  currency: string;
  accounts: HoldingsAccount[];
  securities: HeldSecurity[];
  payments: IncomePayment[];
  return_of_capital: {
    id: string;
    account_id: string;
    security_id: string;
    date: string;
    currency: string;
    amount: string;
    amount_cad: string | null;
  }[];
  total: IncomeAmounts;
  trailing_12m: IncomeAmounts;
  by_month: IncomeGroup[];
  by_quarter: IncomeGroup[];
  by_year: IncomeGroup[];
  by_account: IncomeGroup[];
  by_currency: IncomeGroup[];
  by_security: {
    key: string; // a security id, account:<id> (managed), or interest
    security_id?: string;
    account_id?: string;
    all: IncomeAmounts;
    trailing_12m: IncomeAmounts;
    share: string | null;
  }[];
  estimates: IncomeEstimate[];
  forward: { income: string | null; yield: string | null; yield_on_cost: string | null; excluded: number };
  schedule: {
    account_id: string;
    security_id: string;
    ex_date: string;
    pay_date: string | null;
    currency: string;
    amount: string;
    amount_cad: string | null;
  }[];
}

export const api = {
  me: () => request<Profile>("GET", "/api/me"),
  login: (email: string, password: string) => request<void>("POST", "/api/auth/login", { email, password }),
  logout: () => request<void>("POST", "/api/auth/logout"),
  brokers: () => request<{ brokers: Broker[] }>("GET", "/api/brokers").then((r) => r.brokers),
  currencies: () => request<{ currencies: Currency[] }>("GET", "/api/currencies").then((r) => r.currencies),
  accounts: (includeArchived: boolean) =>
    request<{ accounts: Account[] }>("GET", `/api/accounts${includeArchived ? "?include_archived=true" : ""}`).then(
      (r) => r.accounts,
    ),
  createAccount: (input: AccountInput) => request<Account>("POST", "/api/accounts", input),
  updateAccount: (id: string, input: AccountInput) => request<Account>("PATCH", `/api/accounts/${id}`, input),
  imports: () => request<{ imports: ImportSummary[] }>("GET", "/api/imports").then((r) => r.imports),
  importDetail: (id: string) => request<ImportDetail>("GET", `/api/imports/${id}`),
  upload,
  editRow: (id: string, row: number, edit: RowEdit) =>
    request<{ import: ImportSummary; row: ImportRow }>("PATCH", `/api/imports/${id}/rows/${row}`, edit),
  reparse: (id: string) => request<ImportSummary>("POST", `/api/imports/${id}/reparse`),
  discard: (id: string) => request<ImportSummary>("POST", `/api/imports/${id}/discard`),
  commit: (id: string) =>
    request<{ import: ImportSummary; result: CommitResult }>("POST", `/api/imports/${id}/commit`),
  holdings: (scope: string) => request<HoldingsReport>("GET", `/api/holdings?scope=${encodeURIComponent(scope)}`),
  security: (id: string) => request<SecurityDetail>("GET", `/api/securities/${id}`),
  marketStatus: () => request<MarketStatus>("GET", "/api/market/status"),
  securityPerformance: (id: string) => request<SecurityPerformance>("GET", `/api/securities/${id}/performance`),
  performance: (scope: string) =>
    request<PerformanceReport>("GET", `/api/performance?scope=${encodeURIComponent(scope)}`),
  allocation: (scope: string) =>
    request<AllocationReport>("GET", `/api/allocation?scope=${encodeURIComponent(scope)}`),
  targets: () => request<{ targets: Record<TargetDimension, TargetRow[]> }>("GET", "/api/targets").then((r) => r.targets),
  setTargets: (dimension: TargetDimension, targets: TargetRow[]) =>
    // Only the input fields: rows read back from GET also carry updated_at, which the API refuses.
    request<{ targets: TargetRow[] }>("PUT", `/api/targets/${dimension}`, {
      targets: targets.map(({ bucket, target_pct }) => ({ bucket, target_pct })),
    }),
  income: (scope: string) => request<IncomeReport>("GET", `/api/income?scope=${encodeURIComponent(scope)}`),
  priceOverrides: (securityId?: string) =>
    request<{ overrides: PriceOverride[] }>(
      "GET",
      `/api/overrides/prices${securityId ? `?security_id=${encodeURIComponent(securityId)}` : ""}`,
    ).then((r) => r.overrides),
  createPriceOverride: (input: { security_id: string; date: string; price: string; reason: string }) =>
    request<PriceOverride>("POST", "/api/overrides/prices", input),
  removePriceOverride: (id: string) => request<void>("DELETE", `/api/overrides/prices/${id}`),
  fxOverrides: () => request<{ overrides: FXOverride[] }>("GET", "/api/overrides/fx").then((r) => r.overrides),
  createFXOverride: (input: { base: string; date: string; rate: string; reason: string }) =>
    request<FXOverride>("POST", "/api/overrides/fx", input),
  removeFXOverride: (id: string) => request<void>("DELETE", `/api/overrides/fx/${id}`),
  classificationOverrides: (securityId?: string) =>
    request<{ overrides: ClassificationOverride[] }>(
      "GET",
      `/api/overrides/classification${securityId ? `?security_id=${encodeURIComponent(securityId)}` : ""}`,
    ).then((r) => r.overrides),
  createClassificationOverride: (input: { security_id: string; field: ClassField; value: string; reason: string }) =>
    request<ClassificationOverride>("POST", "/api/overrides/classification", input),
  removeClassificationOverride: (id: string) => request<void>("DELETE", `/api/overrides/classification/${id}`),
  snapshots: () =>
    request<{ snapshots: SnapshotSummary[] }>("GET", "/api/reconciliation").then((r) => r.snapshots),
  snapshot: (id: string) => request<SnapshotDetail>("GET", `/api/reconciliation/snapshots/${id}`),
  acceptDifference: (id: string, input: { security_id?: string; currency?: string; note: string }) =>
    request<Acceptance>("POST", `/api/reconciliation/snapshots/${id}/accept`, input),
  removeAcceptance: (id: string) => request<void>("DELETE", `/api/reconciliation/acceptances/${id}`),
  createSnapshot: (input: { account_id: string; as_of: string; note: string; lines: ManualSnapshotLine[] }) =>
    request<SnapshotDetail>("POST", "/api/snapshots", input),
  qualityIssues: () => request<{ issues: QualityIssue[] }>("GET", "/api/quality").then((r) => r.issues),
  classifications: () =>
    request<{ securities: SecurityClassification[] }>("GET", "/api/classifications").then((r) => r.securities),
  readClassificationsCSV: (csv: string) => request<ClassificationCSVResult>("POST", "/api/classifications/csv", { csv }),
  applyClassifications: (reason: string, changes: ClassificationChange[]) =>
    request<ClassificationBatchResult>("POST", "/api/overrides/classification/batch", { reason, changes }),
};

export const TYPE_LABELS: Record<AccountType, string> = {
  TFSA: "TFSA",
  FHSA: "FHSA",
  RRSP: "RRSP",
  RESP: "RESP",
  NON_REGISTERED: "Non-registered",
  OTHER: "Other",
};
