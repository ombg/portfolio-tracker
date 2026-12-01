import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, type HeldSecurity, type IncomeAmounts, type IncomeGroup, type IncomeReport } from "./api";
import { money, percent, quantity, unitCost } from "./format";

// Income (FR-10, AC-9, D-41): paid income by period, account, security and currency, trailing 12 months, and the
// estimates (forward income, yields, the upcoming schedule), each labelled "estimate". A CAD amount without an FX
// rate is unknown and says so; totals name how many payments they leave out (NFR-4).

const KIND_TEXT: Record<string, string> = {
  dividend: "Dividend",
  distribution: "Distribution",
  interest: "Interest",
  withholding_adjustment: "Withholding adjustment",
};

const REASON_TEXT: Record<string, string> = {
  no_recent_dividends: "No recent dividends",
  no_dividend_data: "No dividend data",
  fx_missing: "No FX rate",
};

type Period = "year" | "quarter" | "month";

function securityName(s: HeldSecurity | undefined): string {
  if (!s) return "Unknown security";
  return s.symbol ?? s.name;
}

/** Names for the ids the report uses. */
function namer(r: IncomeReport) {
  const secs = new Map(r.securities.map((s) => [s.id, s]));
  const accts = new Map(r.accounts.map((a) => [a.id, a]));
  return {
    security: (id?: string) => (id ? securityName(secs.get(id)) : "Cash interest"),
    account: (id: string) => accts.get(id)?.name ?? "Unknown account",
    line: (key: string) => {
      if (key === "interest") return "Cash interest";
      if (key.startsWith("account:")) return `${accts.get(key.slice(8))?.name ?? "Managed account"} portfolio`;
      return securityName(secs.get(key));
    },
  };
}

function Cad({ v }: { v: string | null }) {
  return v === null ? <span className="unknown">Unknown</span> : <>{money(v)}</>;
}

function Pct({ v }: { v: string | null }) {
  return v === null ? <span className="sub">–</span> : <>{percent(v)}</>;
}

function Left({ n }: { n: number }) {
  if (n === 0) return null;
  return (
    <span className="tag flag" title="Payments without an FX rate are left out of this amount">
      excludes {n} {n === 1 ? "payment" : "payments"}
    </span>
  );
}

function Estimate() {
  return <span className="tag">estimate</span>;
}

function Summary({ r }: { r: IncomeReport }) {
  const t = r.trailing_12m;
  return (
    <section className="card summary" aria-label="Income summary">
      <h2>Paid income</h2>
      {r.total.payments === 0 ? (
        <p className="status">No income in this scope yet.</p>
      ) : (
        <dl className="totals">
          <div>
            <dt>Trailing 12 months, gross</dt>
            <dd>
              <Cad v={t.gross} /> CAD <Left n={t.excluded} />
            </dd>
          </div>
          <div>
            <dt>Trailing 12 months, withholding tax</dt>
            <dd>
              <Cad v={t.withholding} />
            </dd>
          </div>
          <div>
            <dt>Trailing 12 months, net</dt>
            <dd>
              <Cad v={t.net} />
            </dd>
          </div>
          <div>
            <dt>All time, net</dt>
            <dd>
              <Cad v={r.total.net} /> <Left n={r.total.excluded} />
            </dd>
          </div>
        </dl>
      )}
    </section>
  );
}

function ForwardSummary({ r }: { r: IncomeReport }) {
  const f = r.forward;
  return (
    <section className="card summary" aria-label="Forward income summary">
      <h2>
        Forward income <Estimate />
      </h2>
      {r.estimates.length === 0 ? (
        <p className="status">No open positions in this scope.</p>
      ) : (
        <dl className="totals">
          <div>
            <dt>Forward income, a year</dt>
            <dd>{f.income === null ? <span className="sub">–</span> : <>{money(f.income)} CAD</>}</dd>
          </div>
          <div>
            <dt>Forward yield</dt>
            <dd>
              <Pct v={f.yield} />
            </dd>
          </div>
          <div>
            <dt title="Forward income over book value: a historical personal metric">Yield on cost</dt>
            <dd>
              <Pct v={f.yield_on_cost} /> <span className="sub">historical personal metric</span>
            </dd>
          </div>
          {f.excluded > 0 && (
            <div>
              <dt>Without an estimate</dt>
              <dd>
                {f.excluded} {f.excluded === 1 ? "position" : "positions"}
              </dd>
            </div>
          )}
        </dl>
      )}
    </section>
  );
}

/** Net income per month for the last 24 months; plain SVG bars (the numbers only size the bars). */
function MonthlyChart({ r }: { r: IncomeReport }) {
  if (r.total.payments === 0) return null;
  const end = new Date(`${r.as_of.slice(0, 7)}-01T00:00:00Z`);
  const months: string[] = [];
  for (let i = 23; i >= 0; i--) {
    const d = new Date(Date.UTC(end.getUTCFullYear(), end.getUTCMonth() - i, 1));
    months.push(d.toISOString().slice(0, 7));
  }
  const byKey = new Map(r.by_month.map((g) => [g.key, g]));
  const nets = months.map((m) => Number(byKey.get(m)?.net ?? "0"));
  const max = Math.max(...nets, 0) || 1;
  const W = 900;
  const H = 180;
  const bw = W / months.length;
  const left = months.reduce((n, m) => n + (byKey.get(m)?.excluded ?? 0), 0);
  return (
    <figure className="card chart">
      <h2>Net income by month</h2>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Net income by month, ${months[0]} to ${months[23]}`}>
        {nets.map((v, i) => {
          const h = (Math.max(v, 0) / max) * (H - 4);
          return (
            <rect key={months[i]} x={i * bw + 2} y={H - h} width={bw - 4} height={h} className="bar">
              <title>{`${months[i]}: ${money(byKey.get(months[i])?.net ?? "0")} CAD`}</title>
            </rect>
          );
        })}
      </svg>
      <figcaption className="sub">
        Net CAD, {months[0]} to {months[23]}
        {left > 0 && `; ${left} ${left === 1 ? "payment" : "payments"} without an FX rate left out`}.
      </figcaption>
    </figure>
  );
}

function AmountCells({ a }: { a: IncomeAmounts }) {
  return (
    <>
      <td className="num">
        <Cad v={a.gross} />
      </td>
      <td className="num">
        <Cad v={a.withholding} />
      </td>
      <td className="num">
        <Cad v={a.net} /> <Left n={a.excluded} />
      </td>
      <td className="num">{a.payments}</td>
    </>
  );
}

function GroupTable(props: { label: string; head: string; groups: IncomeGroup[]; name: (k: string) => string }) {
  const { label, head, groups, name } = props;
  return (
    <table aria-label={label}>
      <thead>
        <tr>
          <th scope="col">{head}</th>
          <th scope="col" className="num">Gross (CAD)</th>
          <th scope="col" className="num">Withholding (CAD)</th>
          <th scope="col" className="num">Net (CAD)</th>
          <th scope="col" className="num">Payments</th>
        </tr>
      </thead>
      <tbody>
        {groups.map((g) => (
          <tr key={g.key}>
            <th scope="row">{name(g.key)}</th>
            <AmountCells a={g} />
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function ByPeriod({ r }: { r: IncomeReport }) {
  const [period, setPeriod] = useState<Period>("year");
  const groups = { year: r.by_year, quarter: r.by_quarter, month: r.by_month }[period];
  return (
    <div className="card scroll">
      <div className="toolbar">
        <h2>Income by period</h2>
        <span className="spacer" />
        <div className="segmented" role="group" aria-label="Period">
          {(["year", "quarter", "month"] as Period[]).map((p) => (
            <button key={p} type="button" aria-pressed={period === p} onClick={() => setPeriod(p)}>
              {p[0].toUpperCase() + p.slice(1)}
            </button>
          ))}
        </div>
      </div>
      <GroupTable
        label="Income by period"
        head={period[0].toUpperCase() + period.slice(1)}
        groups={[...groups].reverse()}
        name={(k) => k}
      />
    </div>
  );
}

function BySecurity({ r }: { r: IncomeReport }) {
  const n = namer(r);
  return (
    <div className="card scroll">
      <h2>Top income holdings</h2>
      <p className="sub">Share of trailing-12-month net income; a security is its own issuer.</p>
      <table aria-label="Top income holdings">
        <thead>
          <tr>
            <th scope="col">Holding</th>
            <th scope="col" className="num">Trailing 12 months, net (CAD)</th>
            <th scope="col" className="num">Share</th>
            <th scope="col" className="num">All time, net (CAD)</th>
          </tr>
        </thead>
        <tbody>
          {r.by_security.slice(0, 10).map((s) => (
            <tr key={s.key}>
              <th scope="row">
                {n.line(s.key)}
                {s.account_id && <span className="tag">account-level only</span>}
              </th>
              <td className="num">
                {s.trailing_12m.payments === 0 ? <span className="sub">–</span> : <Cad v={s.trailing_12m.net} />}
              </td>
              <td className="num">
                <Pct v={s.share} />
              </td>
              <td className="num">
                <Cad v={s.all.net} /> <Left n={s.all.excluded} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Estimates({ r }: { r: IncomeReport }) {
  const n = namer(r);
  if (r.estimates.length === 0) return null;
  return (
    <div className="card scroll">
      <h2>
        Forward income by position <Estimate />
      </h2>
      <p className="sub">
        From the provider's latest dividend per share and how often it pays. Yield on cost is a historical personal
        metric.
      </p>
      <table aria-label="Forward income by position">
        <thead>
          <tr>
            <th scope="col">Security</th>
            <th scope="col">Account</th>
            <th scope="col" className="num">Quantity</th>
            <th scope="col" className="num">Payments a year</th>
            <th scope="col" className="num">Latest per share</th>
            <th scope="col" className="num">Forward income (CAD)</th>
            <th scope="col" className="num">Forward yield</th>
            <th scope="col" className="num">Trailing yield</th>
            <th scope="col" className="num">Yield on cost</th>
          </tr>
        </thead>
        <tbody>
          {r.estimates.map((e) => (
            <tr key={`${e.account_id}/${e.security_id}`}>
              <th scope="row">{n.security(e.security_id)}</th>
              <td>{n.account(e.account_id)}</td>
              <td className="num">{quantity(e.quantity)}</td>
              <td className="num">
                {e.reason && e.reason !== "fx_missing" ? <span className="sub">–</span> : e.payments_per_year}
              </td>
              <td className="num">
                {e.latest_amount === null ? (
                  <span className="sub">–</span>
                ) : (
                  <span title={`ex-date ${e.latest_ex_date}`}>
                    {unitCost(e.latest_amount)} {e.currency}
                  </span>
                )}
              </td>
              <td className="num">
                {e.forward_income_cad === null ? (
                  <span className="unknown">{REASON_TEXT[e.reason ?? ""] ?? "Not available"}</span>
                ) : (
                  money(e.forward_income_cad)
                )}
              </td>
              <td className="num">
                <Pct v={e.forward_yield} />
              </td>
              <td className="num">
                <Pct v={e.trailing_yield} />
              </td>
              <td className="num">
                <Pct v={e.yield_on_cost} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Schedule({ r }: { r: IncomeReport }) {
  const n = namer(r);
  if (r.estimates.length === 0) return null;
  return (
    <div className="card scroll">
      <h2>
        Upcoming payments <Estimate />
      </h2>
      <p className="sub">
        The next 12 months, from each security's payment pattern; pay dates follow your past payments of it.
      </p>
      {r.schedule.length === 0 ? (
        <p className="status">No upcoming payments can be estimated.</p>
      ) : (
        <table aria-label="Upcoming payments">
          <thead>
            <tr>
              <th scope="col">Ex-date</th>
              <th scope="col">Pay date</th>
              <th scope="col">Security</th>
              <th scope="col">Account</th>
              <th scope="col" className="num">Amount</th>
              <th scope="col" className="num">Amount (CAD)</th>
            </tr>
          </thead>
          <tbody>
            {r.schedule.map((s) => (
              <tr key={`${s.account_id}/${s.security_id}/${s.ex_date}`}>
                <td className="nowrap">{s.ex_date}</td>
                <td className="nowrap">{s.pay_date ?? <span className="sub">unknown</span>}</td>
                <th scope="row">{n.security(s.security_id)}</th>
                <td>{n.account(s.account_id)}</td>
                <td className="num">
                  {money(s.amount)} {s.currency}
                </td>
                <td className="num">
                  <Cad v={s.amount_cad} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

function Payments({ r }: { r: IncomeReport }) {
  const n = namer(r);
  if (r.payments.length === 0) return null;
  return (
    <div className="card scroll">
      <h2>Payments</h2>
      <table aria-label="Payments">
        <thead>
          <tr>
            <th scope="col">Pay date</th>
            <th scope="col">Security</th>
            <th scope="col">Account</th>
            <th scope="col">Kind</th>
            <th scope="col" className="num">Gross</th>
            <th scope="col" className="num">Withholding</th>
            <th scope="col" className="num">Net</th>
            <th scope="col" className="num">Net (CAD)</th>
            <th scope="col">DRIP</th>
          </tr>
        </thead>
        <tbody>
          {[...r.payments].reverse().map((p) => (
            <tr key={p.id}>
              <td className="nowrap">{p.date}</td>
              <th scope="row">{n.security(p.security_id)}</th>
              <td>{n.account(p.account_id)}</td>
              <td>{KIND_TEXT[p.kind] ?? p.kind}</td>
              <td className="num">
                {money(p.gross)} {p.currency}
              </td>
              <td className="num">{money(p.withholding)}</td>
              <td className="num">{money(p.net)}</td>
              <td className="num">
                {p.net_cad === null ? <span className="unknown">No FX rate</span> : money(p.net_cad)}
              </td>
              <td>
                {p.drip_shares !== null ? (
                  <>
                    {quantity(p.drip_shares)} sh{p.drip_amount !== null && <> ({money(p.drip_amount)})</>}
                  </>
                ) : (
                  <span className="sub">–</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function ReturnOfCapital({ r }: { r: IncomeReport }) {
  const n = namer(r);
  if (r.return_of_capital.length === 0) return null;
  return (
    <div className="card scroll">
      <h2>Return of capital</h2>
      <p className="sub">Not income: it lowers the book value of the position.</p>
      <table aria-label="Return of capital">
        <thead>
          <tr>
            <th scope="col">Date</th>
            <th scope="col">Security</th>
            <th scope="col">Account</th>
            <th scope="col" className="num">Amount</th>
            <th scope="col" className="num">Amount (CAD)</th>
          </tr>
        </thead>
        <tbody>
          {r.return_of_capital.map((c) => (
            <tr key={c.id}>
              <td className="nowrap">{c.date}</td>
              <th scope="row">{n.security(c.security_id)}</th>
              <td>{n.account(c.account_id)}</td>
              <td className="num">
                {money(c.amount)} {c.currency}
              </td>
              <td className="num">
                <Cad v={c.amount_cad} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function IncomePage() {
  const [scope, setScope] = useState("all");
  const accounts = useQuery({ queryKey: ["accounts", false], queryFn: () => api.accounts(false) });
  const report = useQuery({ queryKey: ["income", scope], queryFn: () => api.income(scope) });
  const r = report.data;
  return (
    <section>
      <div className="toolbar">
        <h1>Income</h1>
        <span className="spacer" />
        {r && <span className="sub">CAD, as of {r.as_of}</span>}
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
      {report.isPending && <p className="status">Loading income…</p>}
      {report.error && (
        <p className="error" role="alert">
          Income could not be loaded: {report.error.message}
        </p>
      )}
      {r && (
        <>
          <div className="summaries">
            <Summary r={r} />
            <ForwardSummary r={r} />
          </div>
          <MonthlyChart r={r} />
          {r.total.payments > 0 && <ByPeriod r={r} />}
          {r.by_security.length > 0 && <BySecurity r={r} />}
          <Estimates r={r} />
          <Schedule r={r} />
          {r.total.payments > 0 && (
            <div className="card scroll">
              <h2>By account and currency</h2>
              <GroupTable label="Income by account" head="Account" groups={r.by_account} name={namer(r).account} />
              <GroupTable label="Income by currency" head="Currency" groups={r.by_currency} name={(k) => k} />
            </div>
          )}
          <Payments r={r} />
          <ReturnOfCapital r={r} />
        </>
      )}
    </section>
  );
}
