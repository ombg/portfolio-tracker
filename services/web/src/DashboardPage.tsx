import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { TYPE_LABELS, api, type PerformanceReport, type Quality, type ReturnResult, type ScopeReport } from "./api";
import { money, percent } from "./format";
import { MarketStatusCard } from "./MarketStatus";

// Dashboard (FR-9, AC-6, AC-7, D-40): all accounts by default, with registered and non-registered alongside; values
// and returns per scope in CAD. Every number with a data-quality problem says so (NFR-4); a return that cannot be
// computed reads "Not available" with the reason, never 0%.

const FLAG_TEXT: Record<string, string> = {
  stale_price: "stale price",
  stale_fx: "stale FX rate",
  trade_price: "valued at its last trade price (no market price)",
  no_value: "a position without any value",
  fx_missing: "no FX rate",
  missing_history: "missing history",
  not_computed: "not computed",
};

const REASON_TEXT: Record<string, string> = {
  no_capital: "no capital in the period",
  too_few_flows: "too few cash flows",
  one_sign: "cash flows all in one direction",
  no_root: "no solution",
  no_value: "a day in the period has a position without any value",
};

const SCOPE_TEXT: Record<string, string> = {
  all: "All accounts",
  registered: "Registered",
  non_registered: "Non-registered",
};

export function scopeName(s: ScopeReport): string {
  return s.account ? s.account.name : (SCOPE_TEXT[s.scope] ?? s.scope);
}

function qualityText(q: Quality): string {
  return q.flags.map((f) => `${FLAG_TEXT[f.code] ?? f.code} on ${f.days} ${f.days === 1 ? "day" : "days"}`).join("; ");
}

function QualityTag({ q }: { q: Quality }) {
  if (q.status === "ok") return null;
  return (
    <span className="tag flag" title={qualityText(q)}>
      Data quality
    </span>
  );
}

export function periodName(key: string): string {
  if (key === "ytd") return "YTD";
  if (key === "inception") return "Since inception";
  return key;
}

/** One return: a percentage, "Not available" with the reason, tagged when annualised or degraded. */
export function Return({ r }: { r: ReturnResult | undefined }) {
  if (!r) return <span className="sub">–</span>;
  if (r.return === null) {
    return (
      <span className="unknown" title={REASON_TEXT[r.reason ?? ""] ?? r.reason}>
        Not available
      </span>
    );
  }
  const degraded = r.data_quality.status === "degraded";
  return (
    <span
      className={degraded ? "unknown" : undefined}
      title={`${r.from} to ${r.to}` + (degraded ? ` (${qualityText(r.data_quality)})` : "")}
    >
      {percent(r.return)}
      {r.annualised && <span className="sub"> /yr</span>}
    </span>
  );
}

function Money({ v }: { v: string | null }) {
  return v === null ? <span className="sub">–</span> : <>{money(v)}</>;
}

function find(s: ScopeReport, key: string) {
  return s.returns.find((p) => p.key === key);
}

function Summary({ s }: { s: ScopeReport }) {
  const ytd = find(s, "ytd");
  const inc = find(s, "inception");
  return (
    <section className="card summary" aria-label={`${scopeName(s)} summary`}>
      <h2>
        {scopeName(s)} <QualityTag q={s.value.data_quality} />
      </h2>
      {s.value.total === null ? (
        <p className="status">Nothing in the ledger yet.</p>
      ) : (
        <dl className="totals">
          <div>
            <dt>Value</dt>
            <dd>
              {money(s.value.total)} CAD
              {s.value.excluded > 0 && (
                <span className="sub">
                  {" "}
                  excludes {s.value.excluded} {s.value.excluded === 1 ? "position" : "positions"} without a value
                </span>
              )}
            </dd>
          </div>
          <div>
            <dt>Net contributions</dt>
            <dd>{money(s.value.net_contributions)}</dd>
          </div>
          <div>
            <dt>Gain</dt>
            <dd>
              <Money v={s.value.gain} />
            </dd>
          </div>
          <div>
            <dt>Time-weighted, YTD</dt>
            <dd>
              <Return r={ytd?.twr} />
            </dd>
          </div>
          <div>
            <dt>Time-weighted, since inception</dt>
            <dd>
              <Return r={inc?.twr} />
            </dd>
          </div>
          <div>
            <dt>Money-weighted, since inception</dt>
            <dd>
              <Return r={inc?.mwr} />
            </dd>
          </div>
        </dl>
      )}
    </section>
  );
}

function periodsOf(report: PerformanceReport): string[] {
  const years = new Set<string>();
  for (const s of report.scopes) for (const p of s.returns) if (/^\d{4}$/.test(p.key)) years.add(p.key);
  return ["ytd", ...[...years].sort().reverse(), "inception"];
}

function ScopeLabel({ s }: { s: ScopeReport }) {
  if (!s.account) return <strong>{scopeName(s)}</strong>;
  return (
    <>
      {s.account.name}{" "}
      <span className="sub">
        {TYPE_LABELS[s.account.type] ?? s.account.type}
        {s.account.management === "robo" ? ", managed" : ""}
      </span>
    </>
  );
}

function ReturnsTable({ report, kind, label }: { report: PerformanceReport; kind: "twr" | "mwr"; label: string }) {
  const periods = periodsOf(report);
  return (
    <div className="card scroll">
      <h2>{label}</h2>
      <table aria-label={label}>
        <thead>
          <tr>
            <th scope="col">Scope</th>
            {periods.map((p) => (
              <th key={p} scope="col" className="num">
                {periodName(p)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {report.scopes.map((s) => (
            <tr key={s.scope}>
              <th scope="row">
                <ScopeLabel s={s} />
              </th>
              {periods.map((p) => (
                <td key={p} className="num">
                  <Return r={find(s, p)?.[kind]} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function ValuesTable({ report }: { report: PerformanceReport }) {
  return (
    <div className="card scroll">
      <h2>Values</h2>
      <table aria-label="Values">
        <thead>
          <tr>
            <th scope="col">Scope</th>
            <th scope="col" className="num">Value</th>
            <th scope="col" className="num">Net contributions</th>
            <th scope="col" className="num">Gain</th>
            <th scope="col" className="num">Income</th>
            <th scope="col" className="num">Fees</th>
            <th scope="col">Since</th>
          </tr>
        </thead>
        <tbody>
          {report.scopes.map((s) => (
            <tr key={s.scope}>
              <th scope="row">
                <ScopeLabel s={s} /> <QualityTag q={s.value.data_quality} />
              </th>
              <td className="num">
                <Money v={s.value.total} />
              </td>
              <td className="num">{money(s.value.net_contributions)}</td>
              <td className="num">
                <Money v={s.value.gain} />
              </td>
              <td className="num">{money(s.value.income)}</td>
              <td className="num">{money(s.value.fees)}</td>
              <td className="nowrap">{s.inception ?? "–"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Value and net contributions over time; plain SVG (the numbers only place points, they are not shown). */
function Chart({ report }: { report: PerformanceReport }) {
  const pts = report.series;
  if (pts.length < 2) return null;
  const W = 900;
  const H = 220;
  const values = pts.flatMap((p) => [Number(p.value), Number(p.net_contributions)]);
  const max = Math.max(...values, 0);
  const min = Math.min(...values, 0);
  const span = max - min || 1;
  const x = (i: number) => (i / (pts.length - 1)) * W;
  const y = (v: string) => H - ((Number(v) - min) / span) * H;
  const line = (f: (p: (typeof pts)[number]) => string) =>
    pts.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(f(p)).toFixed(1)}`).join(" ");
  const last = pts[pts.length - 1];
  return (
    <figure className="card chart">
      <h2>Value over time</h2>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Value from ${pts[0].date} to ${last.date}`}>
        <path d={line((p) => p.net_contributions)} className="line-contrib" />
        <path d={line((p) => p.value)} className="line-value" />
      </svg>
      <figcaption className="sub">
        <span className="key-value">Value</span> and <span className="key-contrib">net contributions</span>, CAD,{" "}
        {pts[0].date} to {last.date}: {money(last.value)} and {money(last.net_contributions)}.
      </figcaption>
    </figure>
  );
}

export function DashboardPage() {
  const [scope, setScope] = useState("all");
  const report = useQuery({ queryKey: ["performance", scope], queryFn: () => api.performance(scope) });
  const scopes = report.data?.scopes ?? [];
  return (
    <section>
      <div className="toolbar">
        <h1>Dashboard</h1>
        <span className="spacer" />
        {report.data && <span className="sub">CAD, as of {report.data.as_of}</span>}
        <label className="inline">
          Chart{" "}
          <select value={scope} onChange={(e) => setScope(e.target.value)}>
            {(scopes.length ? scopes : [{ scope: "all", account: null } as ScopeReport]).map((s) => (
              <option key={s.scope} value={s.scope}>
                {scopeName(s)}
              </option>
            ))}
          </select>
        </label>
      </div>
      <MarketStatusCard />
      {report.isPending && <p className="status">Loading performance…</p>}
      {report.error && (
        <p className="error" role="alert">
          Performance could not be loaded: {report.error.message}
        </p>
      )}
      {report.data && (
        <>
          <div className="summaries">
            {report.data.scopes.slice(0, 3).map((s) => (
              <Summary key={s.scope} s={s} />
            ))}
          </div>
          <Chart report={report.data} />
          <ReturnsTable report={report.data} kind="twr" label="Time-weighted return" />
          <ReturnsTable report={report.data} kind="mwr" label="Money-weighted return" />
          <ValuesTable report={report.data} />
        </>
      )}
    </section>
  );
}
