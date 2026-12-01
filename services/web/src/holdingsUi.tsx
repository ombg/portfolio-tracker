// Shared pieces of the holdings and security pages (D-38): unknown values and flags are visible conditions, never 0.
import type { HeldSecurity, MarketValueReason, PositionFlag, Valuation } from "./api";
import { money, percent, trim, unitCost } from "./format";
import { formatTime } from "./ImportsPage";
import { href } from "./route";

export const FLAGS: Record<string, { label: string; explain: string }> = {
  negative_holding: {
    label: "Missing history",
    explain:
      "More shares left this account than the ledger shows it holding, so part of its history is missing. " +
      "Its cost and value are left out until a fuller export or an opening position fills the gap.",
  },
  fx_missing: {
    label: "FX rate missing",
    explain:
      "A USD amount has no exchange rate in the export and no Bank of Canada rate is stored for its date yet, " +
      "so its CAD value is unknown. An FX override on the Market data page fills it.",
  },
  cost_unknown: {
    label: "Cost unknown",
    explain:
      "Shares arrived without a value (a transfer in) and there is no close for that day yet, so their cost is " +
      "unknown. A price override for the transfer date fills it.",
  },
  estimated_cost: {
    label: "Estimated cost",
    explain: "The cost is the market value on the opening date, not the real purchase cost (D-31).",
  },
  unsupported_event: {
    label: "Unsupported event",
    explain: "A merger or spin-off is not calculated yet, so the cost is unknown.",
  },
};

export function flagInfo(code: string) {
  return FLAGS[code] ?? { label: code, explain: code };
}

export function FlagTags({ codes }: { codes: string[] }) {
  return (
    <>
      {codes.map((c) => (
        <span key={c} className="tag flag" title={flagInfo(c).explain}>
          {flagInfo(c).label}
        </span>
      ))}
    </>
  );
}

export function flagCodes(flags: PositionFlag[]): string[] {
  return flags.map((f) => f.code);
}

/** A money value, or "Unknown" when nobody knows it yet. */
export function Amount({ value, currency }: { value: string | null; currency?: string }) {
  if (value === null) return <span className="unknown">Unknown</span>;
  return (
    <>
      {money(value)}
      {currency && <span className="sub"> {currency}</span>}
    </>
  );
}

/** A per-share cost; a position with nothing held has no average ("–"), which is not the same as unknown. */
export function UnitCost({ value, currency, held = true }: { value: string | null; currency?: string; held?: boolean }) {
  if (!held) return <span className="sub">–</span>;
  if (value === null) return <span className="unknown">Unknown</span>;
  return (
    <>
      {unitCost(value)}
      {currency && <span className="sub"> {currency}</span>}
    </>
  );
}

const REASON_TEXT: Record<Exclude<MarketValueReason, "">, { label: string; explain: string }> = {
  no_price: { label: "No price", explain: "The provider has no price for this security yet; it is left out of totals." },
  no_fx: { label: "No FX rate", explain: "There is no rate to CAD for its price currency yet; it is left out of totals." },
  missing_history: {
    label: "Missing history",
    explain: "More shares left than the ledger holds, so the position is not valued until the history is complete.",
  },
};

/** Where a market value comes from (NFR-2, FR-6): price, source and time, and the FX rate used. */
export function basisText(v: Valuation): string {
  let price: string;
  if (v.price_source === "principal") price = "valued at principal (GIC)";
  else if (v.price_override)
    price = `price ${trim(v.price)} ${v.price_currency} from your override of ${v.price_override.date} ` +
      `("${v.price_override.reason}")` + (v.stale ? " (stale)" : "");
  else
    price = `price ${trim(v.price)} ${v.price_currency} from ${v.price_source}` +
      (v.price_observed_at ? ` at ${formatTime(v.price_observed_at)}` : "") +
      (v.stale ? " (stale)" : "");
  let fx = "";
  if (v.fx_rate && v.fx_override)
    fx = `; FX ${trim(v.fx_rate)} ${v.price_currency}/CAD from your override of ${v.fx_override.date} ` +
      `("${v.fx_override.reason}")`;
  else if (v.fx_rate)
    fx = `; FX ${trim(v.fx_rate)} ${v.price_currency}/CAD from ${v.fx_source}` +
      (v.fx_observed_at ? ` at ${formatTime(v.fx_observed_at)}` : "");
  return price + fx;
}

/** Whether a value rests on one of the user's overrides (shown as "Override", rule 5). */
export function isOverride(v: Valuation | null): boolean {
  return !!v && (v.price_override !== null || v.fx_override !== null);
}

/** A market value in CAD with its basis on hover; amber and tagged when stale; the reason when there is none. */
export function MarketValue(props: { value: string | null; reason: MarketValueReason; valuation: Valuation | null }) {
  const { value, reason, valuation } = props;
  if (value !== null) {
    const stale = valuation?.stale === true;
    return (
      <span className={stale ? "unknown" : undefined} title={valuation ? basisText(valuation) : undefined}>
        {money(value)}
        {isOverride(valuation) && <span className="tag">Override</span>}
        {stale && <span className="tag flag">Stale</span>}
      </span>
    );
  }
  if (!reason) return <span className="sub">–</span>;
  return (
    <span className="unknown" title={REASON_TEXT[reason].explain}>
      {REASON_TEXT[reason].label}
    </span>
  );
}

/** Unrealized gain: only where a market value exists; "–" otherwise (the market value cell says why). */
export function Unrealized({ value }: { value: string | null }) {
  return value === null ? <span className="sub">–</span> : <>{money(value)}</>;
}

export function Weight({ value }: { value: string | null }) {
  return value === null ? <span className="sub">–</span> : <>{percent(value)}</>;
}

export function securityLabel(s: HeldSecurity): string {
  return s.symbol ? `${s.symbol} (${s.exchange})` : s.name;
}

export function SecurityLink({ security }: { security: HeldSecurity }) {
  return (
    <>
      <a href={href({ page: "security", id: security.id })}>{securityLabel(security)}</a>
      {security.symbol && <div className="sub">{security.name}</div>}
    </>
  );
}
