import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  TYPE_LABELS,
  api,
  type AccountType,
  type AllocationBucket,
  type AllocationDimension,
  type AllocationReport,
} from "./api";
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

function dimension(r: AllocationReport, key: AllocationDimension): AllocationBucket[] {
  return r.dimensions.find((d) => d.key === key)?.buckets ?? [];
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
export function AllocationTable({ dim, buckets }: { dim: AllocationDimension; buckets: AllocationBucket[] }) {
  const max = Math.max(...buckets.map((b) => Number(b.share)), 0) || 1;
  return (
    <table aria-label={`Allocation by ${DIMENSION_TEXT[dim].toLowerCase()}`} className="allocation">
      <thead>
        <tr>
          <th scope="col">{DIMENSION_TEXT[dim]}</th>
          <th scope="col" className="bar-cell">
            <span className="visually-hidden">Share as a bar</span>
          </th>
          <th scope="col" className="num">Value (CAD)</th>
          <th scope="col" className="num">Share</th>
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
          </tr>
        ))}
      </tbody>
    </table>
  );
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
      <AllocationTable dim={dim} buckets={dimension(r, dim)} />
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
                <AllocationTable dim="sector" buckets={dimension(r, "sector")} />
              </div>
              <Other r={r} />
            </>
          )}
          <LeftOut r={r} />
        </>
      )}
    </section>
  );
}
