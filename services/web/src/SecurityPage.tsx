import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { TYPE_LABELS, api, type LedgerRow, type PeriodReturns, type Position, type SecurityDetail } from "./api";
import { Return, periodName } from "./DashboardPage";
import {
  Amount,
  FlagTags,
  MarketValue,
  UnitCost,
  Unrealized,
  basisText,
  flagCodes,
  flagInfo,
  securityLabel,
} from "./holdingsUi";
import { money, quantity, trim } from "./format";
import { href } from "./route";
import { PriceOverrideForm, PriceOverrideList } from "./Overrides";
import { ClassificationCard, classValue } from "./Classification";

// One security (FR-7, AC-8): the combined line, every account's position and every ledger row behind them with its
// source, so each number on the page can be traced (rule 5, NFR-2).
export function SecurityPage({ id }: { id: string }) {
  const detail = useQuery({ queryKey: ["security", id], queryFn: () => api.security(id) });
  return (
    <section>
      <p>
        <a href={href({ page: "holdings" })}>← Holdings</a>
      </p>
      {detail.isPending && <p className="status">Loading security…</p>}
      {detail.error && (
        <p className="error" role="alert">
          The security could not be loaded: {detail.error.message}
        </p>
      )}
      {detail.data && <Detail d={detail.data} />}
    </section>
  );
}

function Detail({ d }: { d: SecurityDetail }) {
  const s = d.security;
  const earlier = d.symbols.filter((x) => x.valid_to !== null);
  const flags = d.positions.flatMap((p) => p.position.flags.map((f) => ({ ...f, account: p.account.name })));
  return (
    <>
      <h1>
        {securityLabel(s)}
        {s.symbol && <span className="sub"> {s.name}</span>}
      </h1>
      <p className="sub">
        {d.classification.type.value ? classValue("type", d.classification.type.value) : "Not classified yet"} ·
        trades in {s.trading_currency}
        {earlier.length > 0 && (
          <>
            {" "}
            · earlier:{" "}
            {earlier.map((x) => `${x.symbol} (${x.exchange}) until ${x.valid_to}`).join(", ")}
          </>
        )}
      </p>

      {d.combined && (
        <div className="card">
          <h2>All accounts</h2>
          <dl className="totals" aria-label="Combined position">
            <div>
              <dt>Quantity</dt>
              <dd>{quantity(d.combined.quantity)}</dd>
            </div>
            <div>
              <dt>Average cost (informational)</dt>
              <dd>
                {d.combined.book_currency ? (
                  <UnitCost value={d.combined.avg_cost} currency={d.combined.book_currency} held={d.combined.open} />
                ) : (
                  <UnitCost value={d.combined.avg_cost_cad} currency="CAD" held={d.combined.open} />
                )}
              </dd>
            </div>
            <div>
              <dt>Book value</dt>
              <dd>
                <Amount value={d.combined.book_value_cad} currency="CAD" />
              </dd>
            </div>
            <div>
              <dt>Realized gain</dt>
              <dd>
                <Amount value={d.combined.realized_gain_cad} currency="CAD" />
              </dd>
            </div>
            <div>
              <dt>Income received</dt>
              <dd>
                <Amount value={d.combined.income_cad} currency="CAD" />
              </dd>
            </div>
            <div>
              <dt>Market value (CAD)</dt>
              <dd>
                <MarketValue
                  value={d.combined.market_value}
                  reason={d.combined.market_value_reason}
                  valuation={d.combined.valuation}
                />
              </dd>
            </div>
            <div>
              <dt>Unrealized gain (CAD)</dt>
              <dd>
                <Unrealized value={d.combined.unrealized_gain_cad} />
              </dd>
            </div>
          </dl>
          {d.combined.valuation && (
            <p className="sub" aria-label="Valuation basis">
              Valued with {basisText(d.combined.valuation)}.
            </p>
          )}
          {d.excluded.length > 0 && (
            <p className="sub">
              Excludes {d.excluded.map((e) => e.name).join(", ")}: managed account, reported at account level only.
            </p>
          )}
        </div>
      )}

      {flags.length > 0 && (
        <div className="notice" role="note" aria-label="Conditions">
          <ul>
            {flags.map((f) => (
              <li key={`${f.account}-${f.code}`}>
                <strong>{flagInfo(f.code).label}</strong> in {f.account} from {f.date}: {flagInfo(f.code).explain}
              </li>
            ))}
          </ul>
        </div>
      )}

      <h2>By account</h2>
      <div className="scroll">
        <table aria-label="Positions by account">
          <thead>
            <tr>
              <th scope="col">Account</th>
              <th scope="col" className="num">Quantity</th>
              <th scope="col" className="num">Average cost</th>
              <th scope="col" className="num">Book value</th>
              <th scope="col" className="num">Book value (CAD)</th>
              <th scope="col" className="num">Market value (CAD)</th>
              <th scope="col" className="num">Unrealized (CAD)</th>
              <th scope="col" className="num">Realized gain (CAD)</th>
              <th scope="col" className="num">Income (CAD)</th>
            </tr>
          </thead>
          <tbody>
            {d.positions.map(({ account, position }) => (
              <PositionRow key={account.id} name={account.name} registered={account.is_registered}
                managed={account.management === "robo"} p={position} />
            ))}
          </tbody>
        </table>
      </div>

      <SecurityReturns id={s.id} />

      <ClassificationCard securityId={s.id} c={d.classification} gic={s.type === "gic"} />

      {s.type !== "gic" && (
        <div className="card">
          <h2>Price overrides</h2>
          <p className="sub">
            Your own close for a day, with a reason. It is used instead of the provider&apos;s price for that day, and as
            the current price while it is at least as recent as the provider&apos;s newest. Removing it brings the
            provider&apos;s price back.
          </p>
          <PriceOverrideForm securityId={s.id} currency={s.trading_currency} />
          <PriceOverrideList securityId={s.id} />
        </div>
      )}

      <h2>Ledger</h2>
      <div className="scroll">
        <table aria-label="Ledger rows">
          <thead>
            <tr>
              <th scope="col">Date</th>
              <th scope="col">Account</th>
              <th scope="col">Type</th>
              <th scope="col" className="num">Quantity</th>
              <th scope="col" className="num">Price</th>
              <th scope="col" className="num">Amount</th>
              <th scope="col">Source</th>
            </tr>
          </thead>
          <tbody>
            {d.transactions.map((r) => (
              <LedgerLine key={r.id} r={r} />
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

function PositionRow(props: { name: string; registered: boolean; managed: boolean; p: Position }) {
  const { p } = props;
  return (
    <tr className={p.open ? undefined : "closed"}>
      <td>
        {props.name}
        <div className="sub">
          {props.registered ? "Registered" : "Non-registered"}
          {props.managed && " · managed, account-level only"}
        </div>
        {!p.open && <span className="tag">Closed</span>}
        <FlagTags codes={flagCodes(p.flags)} />
      </td>
      <td className="num">{quantity(p.quantity)}</td>
      <td className="num">
        <UnitCost value={p.avg_cost} currency={p.book_currency} held={p.open} />
      </td>
      <td className="num">
        <Amount value={p.book_value} currency={p.book_currency} />
      </td>
      <td className="num">
        <Amount value={p.book_value_cad} />
      </td>
      <td className="num">
        <MarketValue value={p.market_value} reason={p.market_value_reason} valuation={p.valuation} />
      </td>
      <td className="num">
        <Unrealized value={p.unrealized_gain_cad} />
      </td>
      <td className="num">
        <Amount value={p.realized_gain_cad} />
      </td>
      <td className="num">
        <Amount value={p.income_cad} />
      </td>
    </tr>
  );
}

const TYPE_TEXT: Record<string, string> = {
  BUY: "Buy",
  SELL: "Sell",
  DIVIDEND: "Dividend",
  DISTRIBUTION: "Distribution",
  DRIP: "DRIP",
  TRANSFER_IN: "Transfer in",
  TRANSFER_OUT: "Transfer out",
  INTEREST: "Interest",
  SPLIT: "Split",
  SYMBOL_CHANGE: "Symbol change",
  JOURNAL: "Journal",
  RETURN_OF_CAPITAL: "Return of capital",
  WITHHOLDING_TAX: "Withholding tax",
};

const FX_SOURCE = {
  broker: { label: "broker", explain: "the broker's rate" },
  boc: { label: "BoC", explain: "Bank of Canada rate of the trade date (D-6)" },
  override: { label: "override", explain: "your FX override for the trade date" },
} as const;

function LedgerLine({ r }: { r: LedgerRow }) {
  const qty = r.split_ratio ? `× ${trim(r.split_ratio)}` : r.quantity !== null ? quantity(r.quantity) : "";
  return (
    <tr>
      <td className="nowrap">{r.trade_date}</td>
      <td>{r.account.name}</td>
      <td>
        {TYPE_TEXT[r.type] ?? r.type}
        {r.corrected && <span className="tag">Corrected</span>}
      </td>
      <td className="num">{qty}</td>
      <td className="num">{r.price !== null ? trim(r.price) : ""}</td>
      <td className="num nowrap">
        {money(r.net_amount)} <span className="sub">{r.currency}</span>
        {r.fx_rate && (
          <div className="sub" title={FX_SOURCE[r.fx_source ?? "broker"].explain}>
            @ {trim(r.fx_rate)} {FX_SOURCE[r.fx_source ?? "broker"].label}
          </div>
        )}
      </td>
      <td>
        <Source r={r} />
      </td>
    </tr>
  );
}

function Source({ r }: { r: LedgerRow }) {
  if (r.origin === "opening_balance") return <>Opening balance</>;
  if (r.origin === "manual") return <>Manual</>;
  const where = `${r.source.file_name ?? "file"}, row ${r.source.row_no ?? "?"}`;
  if (!r.source.import_id) return <>{where}</>;
  return <a href={href({ page: "import", id: r.source.import_id })}>{where}</a>;
}

/** Time-weighted and money-weighted returns of this security per account and combined (FR-9, D-4, D-40). */
function SecurityReturns({ id }: { id: string }) {
  const q = useQuery({ queryKey: ["security-performance", id], queryFn: () => api.securityPerformance(id) });
  if (q.isPending) return <p className="status">Loading returns…</p>;
  if (q.error) return <p className="error">Returns could not be loaded: {q.error.message}</p>;
  const rows: { key: string; label: ReactNode; returns: PeriodReturns[] }[] = [];
  if (q.data.combined) rows.push({ key: "combined", label: <strong>All accounts</strong>, returns: q.data.combined.returns });
  for (const a of q.data.accounts) {
    rows.push({
      key: a.account.id,
      label: (
        <>
          {a.account.name}{" "}
          <span className="sub">
            {TYPE_LABELS[a.account.type] ?? a.account.type}
            {a.account.management === "robo" ? ", managed" : ""}
          </span>
        </>
      ),
      returns: a.returns,
    });
  }
  const years = new Set<string>();
  for (const r of rows) for (const p of r.returns) if (/^\d{4}$/.test(p.key)) years.add(p.key);
  const periods = ["ytd", ...[...years].sort().reverse(), "inception"];
  const find = (rs: PeriodReturns[], key: string) => rs.find((p) => p.key === key);
  const excluded = q.data.combined?.excluded ?? [];
  return (
    <div className="card scroll">
      <h2>Returns</h2>
      <p className="sub">
        Time-weighted in CAD: buys count at the start of a day, sales and income at its end; money-weighted since the
        first buy.
        {excluded.length > 0 && <> All accounts leaves out {excluded.map((e) => e.name).join(", ")} (managed).</>}
      </p>
      <table aria-label="Security returns">
        <thead>
          <tr>
            <th scope="col">Account</th>
            {periods.map((p) => (
              <th key={p} scope="col" className="num">
                {periodName(p)}
              </th>
            ))}
            <th scope="col" className="num">Money-weighted, since inception</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key}>
              <th scope="row">{r.label}</th>
              {periods.map((p) => (
                <td key={p} className="num">
                  <Return r={find(r.returns, p)?.twr} />
                </td>
              ))}
              <td className="num">
                <Return r={find(r.returns, "inception")?.mwr} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
