import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CLASS_OPTIONS,
  TARGET_DIMENSIONS,
  TYPE_LABELS,
  api,
  type AccountType,
  type AllocationBucket,
  type AllocationDimension,
  type AllocationReport,
  type TargetDimension,
  type TargetRow,
} from "./api";
import { errorText } from "./Overrides";
import { money, percent } from "./format";
import { href } from "./route";

// Diversification (FR-11, AC-10, AC-11, D-42): the scope's current market value in CAD per bucket of each dimension,
// largest first, as ranked bars beside the figures (one hue: the bars compare parts of one whole). Unclassified
// value is its own bucket, flagged, never dropped; anything without a value is listed as left out (NFR-4).

const DIMENSION_TEXT: Record<AllocationDimension, string> = {
  sector: "Sector",
  industry: "Industry",
  asset_class: "Asset class",
  market_cap_group: "Market-cap group",
  country: "Country",
  region: "Region",
  currency: "Currency",
  broker: "Broker",
  account_type: "Account type",
  security: "Security",
};

const OTHER: AllocationDimension[] = [
  "asset_class",
  "region",
  "currency",
  "country",
  "market_cap_group",
  "industry",
  "broker",
  "account_type",
  "security",
];

const REASON_TEXT: Record<string, string> = {
  no_price: "No price",
  fx_missing: "No FX rate",
  negative_cash: "Negative cash (margin)",
};

type Dim = AllocationReport["dimensions"][number];

function dimension(r: AllocationReport, key: AllocationDimension): Dim {
  return r.dimensions.find((d) => d.key === key) ?? { key, buckets: [], targets: null };
}

/** A share difference as signed percentage points, e.g. -0.038745 -> "-3.87 pp". */
function pp(v: string): string {
  const s = percent(v).replace("%", " pp");
  return s.startsWith("-") ? s : `+${s}`;
}

function signedMoney(v: string): string {
  const s = money(v);
  return s.startsWith("-") || Number(v) === 0 ? s : `+${s}`;
}

function BucketName({ dim, b }: { dim: AllocationDimension; b: AllocationBucket }) {
  if (dim === "account_type") return <>{TYPE_LABELS[b.key as AccountType] ?? b.label}</>;
  if (dim === "security") {
    if (b.key === "cash") return <>Cash</>;
    if (b.key.startsWith("account:"))
      return (
        <>
          {b.label}
          <span className="tag">account-level only</span>
        </>
      );
    return <a href={href({ page: "security", id: b.key })}>{b.label}</a>;
  }
  if (b.unclassified)
    return (
      <>
        Unclassified
        <span className="tag flag" title="Classify these securities on their security pages">
          missing
        </span>
      </>
    );
  return <>{b.label}</>;
}

/** The figures with a ranked bar per bucket; the bar's length is the share of the total. */
export function AllocationTable({ d }: { d: Dim }) {
  const dim = d.key;
  const buckets = d.buckets;
  const targeted = d.targets !== null;
  const max = Math.max(...buckets.map((b) => Number(b.share)), 0) || 1;
  return (
    <>
    {d.targets?.flag === "targets_not_100" && (
      <p className="warning" role="note">
        Targets for {DIMENSION_TEXT[dim].toLowerCase()} add up to {trimPct(d.targets.sum_pct)}%, not 100%. They are
        shown as entered.
      </p>
    )}
    <table aria-label={`Allocation by ${DIMENSION_TEXT[dim].toLowerCase()}`} className="allocation">
      <thead>
        <tr>
          <th scope="col">{DIMENSION_TEXT[dim]}</th>
          <th scope="col" className="bar-cell">
            <span className="visually-hidden">Share as a bar</span>
          </th>
          <th scope="col" className="num">Value (CAD)</th>
          <th scope="col" className="num">Share</th>
          {targeted && (
            <>
              <th scope="col" className="num">Target</th>
              <th scope="col" className="num">Variance</th>
              <th scope="col" className="num">Variance (CAD)</th>
            </>
          )}
        </tr>
      </thead>
      <tbody>
        {buckets.map((b) => (
          <tr key={b.key}>
            <th scope="row">
              <BucketName dim={dim} b={b} />
            </th>
            <td className="bar-cell" aria-hidden="true">
              <span
                className="hbar"
                style={{ width: `${(Number(b.share) / max) * 100}%` }}
                title={`${b.label}: ${money(b.value)} CAD, ${percent(b.share)}`}
              />
            </td>
            <td className="num">{money(b.value)}</td>
            <td className="num">{percent(b.share)}</td>
            {targeted && (
              <>
                <td className="num">{b.target === null ? "–" : percent(b.target)}</td>
                <td className="num">{b.variance_share === null ? "–" : pp(b.variance_share)}</td>
                <td className="num">{b.variance_value === null ? "–" : signedMoney(b.variance_value)}</td>
              </>
            )}
          </tr>
        ))}
      </tbody>
    </table>
    </>
  );
}

function trimPct(v: string): string {
  return v.includes(".") ? v.replace(/\.?0+$/, "") : v;
}

function Summary({ r }: { r: AllocationReport }) {
  const c = r.concentration;
  return (
    <section className="card summary" aria-label="Diversification summary">
      <h2>Market value</h2>
      {r.total === null ? (
        <p className="status">Nothing with a market value in this scope yet.</p>
      ) : (
        <dl className="totals">
          <div>
            <dt>Total</dt>
            <dd>
              {money(r.total)} CAD
              {r.excluded.length > 0 && (
                <span className="tag flag" title="Listed under Left out">
                  excludes {r.excluded.length}
                </span>
              )}
            </dd>
          </div>
          <div>
            <dt>Largest holding</dt>
            <dd>{c.largest ? `${c.largest.label} ${percent(c.largest.share)}` : "–"}</dd>
          </div>
          <div>
            <dt>Top 10 holdings</dt>
            <dd>{c.top10_share ? `${percent(c.top10_share)} of ${c.count}` : "–"}</dd>
          </div>
        </dl>
      )}
    </section>
  );
}

function Other({ r }: { r: AllocationReport }) {
  const [dim, setDim] = useState<AllocationDimension>("asset_class");
  return (
    <div className="card scroll">
      <div className="toolbar">
        <h2>Allocation by {DIMENSION_TEXT[dim].toLowerCase()}</h2>
        <span className="spacer" />
      </div>
      <div className="segmented wrap" role="group" aria-label="Dimension">
        {OTHER.map((d) => (
          <button key={d} type="button" aria-pressed={dim === d} onClick={() => setDim(d)}>
            {DIMENSION_TEXT[d]}
          </button>
        ))}
      </div>
      <AllocationTable d={dimension(r, dim)} />
      {dim === "region" && (
        <p className="sub">
          Region is the issuer&apos;s domicile for a stock and the fund&apos;s domicile for a fund, unless you set an
          exposure region on the security page. ETF look-through is not done.
        </p>
      )}
    </div>
  );
}

function LeftOut({ r }: { r: AllocationReport }) {
  if (r.excluded.length === 0) return null;
  const accts = new Map(r.accounts.map((a) => [a.id, a.name]));
  return (
    <div className="card scroll">
      <h2>Left out</h2>
      <p className="sub">These have no value now, so they are in no bucket and no share.</p>
      <table aria-label="Left out">
        <thead>
          <tr>
            <th scope="col">Holding</th>
            <th scope="col">Account</th>
            <th scope="col">Reason</th>
          </tr>
        </thead>
        <tbody>
          {r.excluded.map((e, i) => (
            <tr key={i}>
              <th scope="row">
                {e.security_id ? <a href={href({ page: "security", id: e.security_id })}>{e.label}</a> : e.label}
              </th>
              <td>{accts.get(e.account_id) ?? "Unknown account"}</td>
              <td>
                {REASON_TEXT[e.reason] ?? e.reason}
                {e.amount && (
                  <span className="sub">
                    {" "}
                    ({money(e.amount)} {e.currency})
                  </span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const TARGET_CHOICES: Record<TargetDimension, string[]> = {
  sector: CLASS_OPTIONS.sector ?? [],
  asset_class: [...(CLASS_OPTIONS.asset_class ?? []), "Managed portfolio"],
  region: [...(CLASS_OPTIONS.region ?? []), "Managed portfolio"],
  currency: ["CAD", "USD", "EUR", "Managed portfolio"],
};

/** The user's targets for one dimension, edited as a whole (FR-11, D-42). */
function TargetsEditor() {
  const qc = useQueryClient();
  const [dim, setDim] = useState<TargetDimension>("sector");
  const saved = useQuery({ queryKey: ["targets"], queryFn: api.targets });
  const [draft, setDraft] = useState<Record<string, TargetRow[]>>({});
  const rows = draft[dim] ?? saved.data?.[dim] ?? [];
  const setRows = (next: TargetRow[]) => setDraft({ ...draft, [dim]: next });
  const sum = rows.reduce((n, r) => n + (Number(r.target_pct) || 0), 0);
  const save = useMutation({
    mutationFn: () => api.setTargets(dim, rows.filter((r) => r.bucket !== "")),
    onSuccess: () => {
      const rest = { ...draft };
      delete rest[dim]; // show what was saved
      setDraft(rest);
      qc.invalidateQueries({ queryKey: ["targets"] });
      qc.invalidateQueries({ queryKey: ["allocation"] });
    },
  });
  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }
  const free = TARGET_CHOICES[dim].filter((c) => !rows.some((r) => r.bucket === c));
  return (
    <div className="card">
      <h2>Targets</h2>
      <p className="sub">
        Your target allocation, used in every scope. Buckets without a target count as 0%. Targets that do not add up
        to 100% are kept as entered and flagged.
      </p>
      <div className="segmented wrap" role="group" aria-label="Targets for">
        {TARGET_DIMENSIONS.map((d) => (
          <button key={d} type="button" aria-pressed={dim === d} onClick={() => setDim(d)}>
            {DIMENSION_TEXT[d]}
          </button>
        ))}
      </div>
      <form onSubmit={submit} aria-label="Edit targets">
        {saved.isPending && <p className="status">Loading targets…</p>}
        {rows.length === 0 && !saved.isPending && <p className="status">No targets for this dimension.</p>}
        {rows.map((r, i) => (
          <div className="grid target-row" key={i}>
            <label>
              {DIMENSION_TEXT[dim]}
              <select
                value={r.bucket}
                onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, bucket: e.target.value } : x)))}
              >
                <option value="">Choose…</option>
                {[r.bucket, ...free].filter(Boolean).map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Target %
              <input
                required
                inputMode="decimal"
                pattern="[0-9]*[.]?[0-9]+"
                value={r.target_pct}
                onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, target_pct: e.target.value } : x)))}
              />
            </label>
            <div className="actions">
              <button type="button" className="secondary" onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                Remove
              </button>
            </div>
          </div>
        ))}
        <p className="sub" aria-label="Target sum">
          Sum: {Math.round(sum * 10000) / 10000}%
        </p>
        {save.error && (
          <p className="error" role="alert">
            {errorText(save.error)}
          </p>
        )}
        <div className="actions">
          <button type="button" className="secondary" disabled={free.length === 0}
            onClick={() => setRows([...rows, { bucket: "", target_pct: "" }])}>
            Add target
          </button>
          <button type="submit" disabled={save.isPending}>
            Save targets
          </button>
        </div>
      </form>
    </div>
  );
}

export function DiversificationPage() {
  const [scope, setScope] = useState("all");
  const accounts = useQuery({ queryKey: ["accounts", false], queryFn: () => api.accounts(false) });
  const report = useQuery({ queryKey: ["allocation", scope], queryFn: () => api.allocation(scope) });
  const r = report.data;
  return (
    <section>
      <div className="toolbar">
        <h1>Diversification</h1>
        <span className="spacer" />
        {r && <span className="sub">CAD market value, as of {r.as_of}</span>}
        <a href={href({ page: "classifications" })}>Edit classifications</a>
        <label className="inline">
          Scope{" "}
          <select value={scope} onChange={(e) => setScope(e.target.value)}>
            <option value="all">All accounts</option>
            <option value="registered">Registered</option>
            <option value="non_registered">Non-registered</option>
            {(accounts.data ?? []).map((a) => (
              <option key={a.id} value={`account:${a.id}`}>
                {a.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      {report.isPending && <p className="status">Loading diversification…</p>}
      {report.error && (
        <p className="error" role="alert">
          Diversification could not be loaded: {report.error.message}
        </p>
      )}
      {r && (
        <>
          <Summary r={r} />
          {r.total !== null && (
            <>
              <div className="card scroll">
                <h2>Sector allocation</h2>
                <p className="sub">
                  GICS sectors, plus buckets for funds and cash. A managed account counts as one Multi-sector fund
                  line (account-level only).
                </p>
                <AllocationTable d={dimension(r, "sector")} />
              </div>
              <Other r={r} />
            </>
          )}
          <LeftOut r={r} />
          <TargetsEditor />
        </>
      )}
    </section>
  );
}
