import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, api, type FXOverride, type PriceOverride } from "./api";
import { formatTime } from "./ImportsPage";
import { trim } from "./format";
import { href } from "./route";

// Price and FX overrides (FR-5, AC-13, D-39): the user's own close or rate to CAD for a day, with a reason. Removing
// one supersedes it (the row stays, NFR-3) and the provider value returns.

const FIELD_TEXT: Record<string, string> = {
  date: "Date",
  price: "Price",
  rate: "Rate",
  reason: "Reason",
  base: "Currency",
  security_id: "Security",
  field: "Field",
  value: "Value",
};

export function errorText(err: Error | null): string | undefined {
  if (!err) return undefined;
  return err instanceof ApiError && err.field ? `${FIELD_TEXT[err.field] ?? err.field}: ${err.message}` : err.message;
}

/** Everything that shows a value or an override list is read again after a change. */
export function useRefresh() {
  const qc = useQueryClient();
  return () => {
    for (const key of ["holdings", "security", "market-status", "price-overrides", "fx-overrides", "performance", "security-performance",
      "classification-overrides", "allocation", "classifications", "snapshots", "snapshot"]) {
      qc.invalidateQueries({ queryKey: [key] });
    }
  };
}

function today(): string {
  return new Date().toLocaleDateString("en-CA", { timeZone: "America/Toronto" }); // YYYY-MM-DD
}

export function PriceOverrideForm({ securityId, currency }: { securityId: string; currency: string }) {
  const refresh = useRefresh();
  const [date, setDate] = useState(today());
  const [price, setPrice] = useState("");
  const [reason, setReason] = useState("");
  const save = useMutation({
    mutationFn: () => api.createPriceOverride({ security_id: securityId, date, price: price.trim(), reason }),
    onSuccess: () => {
      setPrice("");
      setReason("");
      refresh();
    },
  });
  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }
  return (
    <form onSubmit={submit} aria-label="Override price">
      <div className="grid">
        <label>
          Date
          <input type="date" required max={today()} value={date} onChange={(e) => setDate(e.target.value)} />
        </label>
        <label>
          Price ({currency})
          <input required inputMode="decimal" pattern="[0-9]*[.]?[0-9]+" value={price}
            onChange={(e) => setPrice(e.target.value)} />
        </label>
        <label className="wide">
          Reason
          <input required maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
        </label>
      </div>
      {save.error && (
        <p className="error" role="alert">
          {errorText(save.error)}
        </p>
      )}
      <div className="actions">
        <button type="submit" disabled={save.isPending}>
          Override price
        </button>
      </div>
    </form>
  );
}

export function Removed({ at }: { at: string }) {
  return <span className="sub">Removed {formatTime(at)}</span>;
}

/** Price overrides, newest day first: one security's (with removed ones) or every active one with its security. */
export function PriceOverrideList({ securityId }: { securityId?: string }) {
  const refresh = useRefresh();
  const list = useQuery({
    queryKey: ["price-overrides", securityId ?? "all"],
    queryFn: () => api.priceOverrides(securityId),
  });
  const remove = useMutation({ mutationFn: api.removePriceOverride, onSuccess: refresh });
  const rows = (list.data ?? []).filter((o) => securityId || o.superseded_at === null);
  if (list.isPending) return <p className="status">Loading overrides…</p>;
  if (list.error) return <p className="error">The overrides could not be loaded: {list.error.message}</p>;
  if (rows.length === 0) return <p className="status">No price overrides.</p>;
  return (
    <>
      <table aria-label="Price overrides">
        <thead>
          <tr>
            {!securityId && <th scope="col">Security</th>}
            <th scope="col">Date</th>
            <th scope="col" className="num">Price</th>
            <th scope="col">Reason</th>
            <th scope="col">Entered</th>
            <th scope="col"></th>
          </tr>
        </thead>
        <tbody>
          {rows.map((o: PriceOverride) => (
            <tr key={o.id} className={o.superseded_at ? "closed" : undefined}>
              {!securityId && (
                <td>
                  <a href={href({ page: "security", id: o.security.id })}>{o.security.symbol ?? o.security.name}</a>
                </td>
              )}
              <td className="nowrap">{o.date}</td>
              <td className="num">
                {trim(o.price)} <span className="sub">{o.currency}</span>
              </td>
              <td>{o.reason}</td>
              <td className="nowrap sub">{formatTime(o.created_at)}</td>
              <td className="row-actions">
                {o.superseded_at ? (
                  <Removed at={o.superseded_at} />
                ) : (
                  <button type="button" className="link" disabled={remove.isPending} onClick={() => remove.mutate(o.id)}>
                    Remove
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {remove.error && (
        <p className="error" role="alert">
          {errorText(remove.error)}
        </p>
      )}
    </>
  );
}

export function FXOverrideForm() {
  const refresh = useRefresh();
  const [base, setBase] = useState("USD");
  const [date, setDate] = useState(today());
  const [rate, setRate] = useState("");
  const [reason, setReason] = useState("");
  const currencies = useQuery({ queryKey: ["currencies"], queryFn: api.currencies });
  const save = useMutation({
    mutationFn: () => api.createFXOverride({ base, date, rate: rate.trim(), reason }),
    onSuccess: () => {
      setRate("");
      setReason("");
      refresh();
    },
  });
  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }
  return (
    <form onSubmit={submit} aria-label="Override FX rate">
      <div className="grid">
        <label>
          Currency
          <select value={base} onChange={(e) => setBase(e.target.value)}>
            {(currencies.data ?? [{ code: "USD" }])
              .filter((c) => c.code !== "CAD")
              .map((c) => (
                <option key={c.code} value={c.code}>
                  {c.code}
                </option>
              ))}
          </select>
        </label>
        <label>
          Date
          <input type="date" required max={today()} value={date} onChange={(e) => setDate(e.target.value)} />
        </label>
        <label>
          Rate (CAD per 1 {base})
          <input required inputMode="decimal" pattern="[0-9]*[.]?[0-9]+" value={rate}
            onChange={(e) => setRate(e.target.value)} />
        </label>
        <label className="wide">
          Reason
          <input required maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
        </label>
      </div>
      {save.error && (
        <p className="error" role="alert">
          {errorText(save.error)}
        </p>
      )}
      <div className="actions">
        <button type="submit" disabled={save.isPending}>
          Override FX rate
        </button>
      </div>
    </form>
  );
}

export function FXOverrideList() {
  const refresh = useRefresh();
  const list = useQuery({ queryKey: ["fx-overrides"], queryFn: api.fxOverrides });
  const remove = useMutation({ mutationFn: api.removeFXOverride, onSuccess: refresh });
  if (list.isPending) return <p className="status">Loading overrides…</p>;
  if (list.error) return <p className="error">The overrides could not be loaded: {list.error.message}</p>;
  if (list.data.length === 0) return <p className="status">No FX overrides.</p>;
  return (
    <>
      <table aria-label="FX overrides">
        <thead>
          <tr>
            <th scope="col">Pair</th>
            <th scope="col">Date</th>
            <th scope="col" className="num">Rate</th>
            <th scope="col">Reason</th>
            <th scope="col">Entered</th>
            <th scope="col"></th>
          </tr>
        </thead>
        <tbody>
          {list.data.map((o: FXOverride) => (
            <tr key={o.id} className={o.superseded_at ? "closed" : undefined}>
              <td>
                {o.base}/{o.quote}
              </td>
              <td className="nowrap">{o.date}</td>
              <td className="num">{trim(o.rate)}</td>
              <td>{o.reason}</td>
              <td className="nowrap sub">{formatTime(o.created_at)}</td>
              <td className="row-actions">
                {o.superseded_at ? (
                  <Removed at={o.superseded_at} />
                ) : (
                  <button type="button" className="link" disabled={remove.isPending} onClick={() => remove.mutate(o.id)}>
                    Remove
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {remove.error && (
        <p className="error" role="alert">
          {errorText(remove.error)}
        </p>
      )}
    </>
  );
}
