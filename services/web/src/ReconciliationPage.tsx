import { useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  api,
  type Acceptance,
  type ManualSnapshotLine,
  type ReconcileLine,
  type ReconcileStatus,
  type SnapshotSummary,
} from "./api";
import { formatTime } from "./ImportsPage";
import { errorText } from "./Overrides";
import { href, navigate } from "./route";

// Reconciliation (FR-4, AC-5, D-11, D-44): each broker snapshot compared with the ledger replayed to its day,
// quantity per security and cash per currency. A difference stays visible until the user accepts it with a note, and
// an acceptance holds only for the difference it was given at; nothing unresolved is shown as reconciled (NFR-4).

const STATUS_TEXT: Record<ReconcileStatus, string> = {
  matched: "Matched",
  quantity_difference: "Quantity differs",
  cash_difference: "Cash differs",
  missing_in_ledger: "Missing in the ledger",
  missing_in_snapshot: "Missing in the snapshot",
};

function summaryText(s: SnapshotSummary): string {
  if (s.status === "reconciled") {
    return s.counts.accepted ? `Reconciled (${s.counts.accepted} accepted)` : "Reconciled";
  }
  return `${s.counts.unresolved} ${s.counts.unresolved === 1 ? "difference" : "differences"}`;
}

function signed(v: string): string {
  return v.startsWith("-") || Number(v) === 0 ? v : `+${v}`;
}

export function ReconciliationPage() {
  const list = useQuery({ queryKey: ["snapshots"], queryFn: api.snapshots });
  const [entering, setEntering] = useState(false);
  return (
    <section>
      <div className="toolbar">
        <h1>Reconciliation</h1>
        <span className="spacer" />
        <button type="button" className="secondary" aria-expanded={entering} onClick={() => setEntering(!entering)}>
          Enter a snapshot
        </button>
      </div>
      {entering && <ManualSnapshotForm onCancel={() => setEntering(false)} />}
      <p className="sub">
        Each broker snapshot (a holdings file uploaded on <a href={href({ page: "imports" })}>Imports</a>) is compared
        with the ledger on its day: quantity per security and cash per currency. Differences stay listed until you fix
        the history or accept them with a note.
      </p>
      {list.isPending && <p className="status">Loading snapshots…</p>}
      {list.error && (
        <p className="error" role="alert">
          The snapshots could not be loaded: {list.error.message}
        </p>
      )}
      {list.data && list.data.length === 0 && (
        <p className="status">
          No snapshots yet. Upload a Questrade Investment Summary or a Wealthsimple holdings report on Imports.
        </p>
      )}
      {list.data && list.data.length > 0 && (
        <div className="scroll">
          <table aria-label="Snapshots">
            <thead>
              <tr>
                <th scope="col">As of</th>
                <th scope="col">Account</th>
                <th scope="col">Source</th>
                <th scope="col">Result</th>
                <th scope="col" className="num">
                  Matched
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((s) => (
                <tr key={s.id} className={s.superseded_at ? "closed" : undefined}>
                  <th scope="row" className="nowrap">
                    <a href={href({ page: "snapshot", id: s.id })}>{s.as_of}</a>
                  </th>
                  <td>{s.account.name}</td>
                  <td>
                    {s.source === "manual" ? "Entered by you" : s.file_name}
                    {s.superseded_at && <span className="tag">replaced</span>}
                  </td>
                  <td className={s.status === "reconciled" ? undefined : "unknown"}>
                    {summaryText(s)}
                    {s.status !== "reconciled" && <span className="tag flag">unresolved</span>}
                  </td>
                  <td className="num">{s.counts.matched}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function SnapshotPage({ id }: { id: string }) {
  const qc = useQueryClient();
  const detail = useQuery({ queryKey: ["snapshot", id], queryFn: () => api.snapshot(id) });
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["snapshot", id] });
    qc.invalidateQueries({ queryKey: ["snapshots"] });
  };
  const remove = useMutation({ mutationFn: api.removeAcceptance, onSuccess: refresh });
  if (detail.isPending) return <p className="status">Loading the reconciliation…</p>;
  if (detail.error) {
    return (
      <p className="error" role="alert">
        The reconciliation could not be loaded: {detail.error.message}
      </p>
    );
  }
  const d = detail.data;
  const current = d.superseded_at === null;
  return (
    <section>
      <p>
        <a href={href({ page: "reconciliation" })}>← Reconciliation</a>
      </p>
      <div className="toolbar">
        <h1>
          {d.account.name} · {d.as_of}
        </h1>
        {!current && <span className="tag">replaced by a newer snapshot</span>}
      </div>
      <p className="status">
        {d.source === "manual" ? (
          "Entered by you"
        ) : (
          <>
            From <a href={href({ page: "import", id: d.import_id ?? "" })}>{d.file_name}</a>
          </>
        )}{" "}
        · saved {formatTime(d.created_at)} · tolerance {d.tolerances.quantity} units, {d.tolerances.cash} cash
      </p>
      <p className={d.status === "reconciled" ? "notice" : "notice blocking"} role="status" aria-label="Result">
        {d.status === "reconciled"
          ? `Reconciled: every line matches${d.counts.accepted ? ` or is accepted (${d.counts.accepted})` : ""}.`
          : `${d.counts.unresolved} unresolved ${d.counts.unresolved === 1 ? "difference" : "differences"}, ${d.counts.matched} matched${d.counts.accepted ? `, ${d.counts.accepted} accepted` : ""}. Import the missing history, add a correction, or accept a difference with a note.`}
      </p>
      <div className="scroll">
        <table aria-label="Reconciliation lines" className="rows">
          <thead>
            <tr>
              <th scope="col">Line</th>
              <th scope="col" className="num">
                Broker
              </th>
              <th scope="col" className="num">
                Ledger
              </th>
              <th scope="col" className="num">
                Difference
              </th>
              <th scope="col">Status</th>
              <th scope="col">Resolution</th>
            </tr>
          </thead>
          <tbody>
            {d.lines.map((l) => (
              <LineRow key={l.security?.id ?? `cash:${l.currency}`} snapshotId={id} line={l} current={current}
                onChanged={refresh} onRemove={(a) => remove.mutate(a.id)} busy={remove.isPending} />
            ))}
          </tbody>
        </table>
      </div>
      {remove.error && (
        <p className="error" role="alert">
          {errorText(remove.error)}
        </p>
      )}
      {d.acceptances.length > 0 && (
        <div className="card scroll">
          <h2>Accepted differences</h2>
          <table aria-label="Accepted differences">
            <thead>
              <tr>
                <th scope="col">Line</th>
                <th scope="col" className="num">
                  Accepted difference
                </th>
                <th scope="col">Note</th>
                <th scope="col">Entered</th>
              </tr>
            </thead>
            <tbody>
              {d.acceptances.map((a) => (
                <tr key={a.id} className={a.superseded_at ? "closed" : undefined}>
                  <td>{a.security ? (a.security.symbol ?? a.security.name) : `Cash ${a.currency}`}</td>
                  <td className="num">{signed(a.accepted_delta)}</td>
                  <td>{a.note}</td>
                  <td className="nowrap sub">
                    {formatTime(a.created_at)}
                    {a.superseded_at && <> · removed {formatTime(a.superseded_at)}</>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function LineRow({
  snapshotId,
  line,
  current,
  busy,
  onChanged,
  onRemove,
}: {
  snapshotId: string;
  line: ReconcileLine;
  current: boolean;
  busy: boolean;
  onChanged: () => void;
  onRemove: (a: Acceptance) => void;
}) {
  const [note, setNote] = useState("");
  const accept = useMutation({
    mutationFn: () =>
      api.acceptDifference(
        snapshotId,
        line.security ? { security_id: line.security.id, note } : { currency: line.currency ?? "", note },
      ),
    onSuccess: () => {
      setNote("");
      onChanged();
    },
  });
  const label = line.security ? (line.security.symbol ?? line.security.name) : `Cash ${line.currency}`;
  const unit = line.kind === "cash" ? ` ${line.currency}` : "";
  const resolved = line.status === "matched" || line.accepted;
  function submit(e: FormEvent) {
    e.preventDefault();
    accept.mutate();
  }
  return (
    <tr className={resolved ? undefined : "row-unresolved"}>
      <th scope="row">
        {label}
        {line.security && line.security.symbol && <div className="sub">{line.security.name}</div>}
      </th>
      <td className="num">{line.snapshot === null ? "–" : `${line.snapshot}${unit}`}</td>
      <td className="num">
        {line.ledger}
        {unit}
      </td>
      <td className="num">{line.status === "matched" ? "–" : `${signed(line.delta)}${unit}`}</td>
      <td>
        {STATUS_TEXT[line.status]}
        {line.accepted && <span className="tag">accepted</span>}
      </td>
      <td>
        {line.acceptance && line.status !== "matched" && (
          <div className="msg">
            {line.accepted ? "Accepted" : `Accepted at ${signed(line.acceptance.accepted_delta)}; the difference has changed`}:{" "}
            {line.acceptance.note}{" "}
            {current && (
              <button type="button" className="link" disabled={busy} onClick={() => onRemove(line.acceptance!)}>
                Remove<span className="visually-hidden"> acceptance of {label}</span>
              </button>
            )}
          </div>
        )}
        {!resolved && current && (
          <form className="confirm" onSubmit={submit} aria-label={`Accept difference of ${label}`}>
            <input required maxLength={500} placeholder="Note" aria-label={`Note for ${label}`} value={note}
              onChange={(e) => setNote(e.target.value)} />
            <button type="submit" className="secondary" disabled={accept.isPending}>
              Accept
            </button>
          </form>
        )}
        {accept.error && (
          <p className="error" role="alert">
            {errorText(accept.error)}
          </p>
        )}
      </td>
    </tr>
  );
}

type Draft = { kind: "position" | "cash"; security: string; currency: string; amount: string };

function today(): string {
  return new Date().toLocaleDateString("en-CA", { timeZone: "America/Toronto" });
}

// A snapshot typed in from a statement (D-11): an account, a day, and the quantity of each security and the cash per
// currency the statement shows. A newer snapshot of the same account and day replaces the older one.
function ManualSnapshotForm({ onCancel }: { onCancel: () => void }) {
  const qc = useQueryClient();
  const accounts = useQuery({ queryKey: ["accounts", false], queryFn: () => api.accounts(false) });
  const securities = useQuery({ queryKey: ["classifications"], queryFn: api.classifications });
  const [account, setAccount] = useState("");
  const [asOf, setAsOf] = useState(today());
  const [note, setNote] = useState("");
  const [lines, setLines] = useState<Draft[]>([{ kind: "cash", security: "", currency: "CAD", amount: "" }]);
  const save = useMutation({
    mutationFn: () =>
      api.createSnapshot({
        account_id: account,
        as_of: asOf,
        note,
        lines: lines.map(
          (l): ManualSnapshotLine =>
            l.kind === "cash"
              ? { currency: l.currency, cash: l.amount.trim() }
              : { security_id: l.security, quantity: l.amount.trim() },
        ),
      }),
    onSuccess: (d) => {
      qc.invalidateQueries({ queryKey: ["snapshots"] });
      navigate({ page: "snapshot", id: d.id });
    },
  });
  const set = (i: number, change: Partial<Draft>) => setLines(lines.map((l, j) => (j === i ? { ...l, ...change } : l)));
  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }
  return (
    <form className="card" onSubmit={submit} aria-label="Enter a snapshot">
      <h2>Enter a snapshot</h2>
      <p className="sub">
        From a broker statement: the quantity of each security and the cash per currency on that day. Securities are
        the ones in your ledger.
      </p>
      <div className="grid">
        <label>
          Account
          <select required value={account} onChange={(e) => setAccount(e.target.value)}>
            <option value="">Choose…</option>
            {(accounts.data ?? []).map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          As of
          <input required type="date" max={today()} value={asOf} onChange={(e) => setAsOf(e.target.value)} />
        </label>
        <label className="wide">
          Note
          <input maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />
        </label>
      </div>
      <table aria-label="Snapshot lines">
        <thead>
          <tr>
            <th scope="col">Line</th>
            <th scope="col">Security or currency</th>
            <th scope="col">Quantity or amount</th>
            <th scope="col">
              <span className="visually-hidden">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {lines.map((l, i) => (
            <tr key={i}>
              <td>
                <select aria-label={`Kind of line ${i + 1}`} value={l.kind}
                  onChange={(e) => set(i, { kind: e.target.value as Draft["kind"] })}>
                  <option value="cash">Cash</option>
                  <option value="position">Security</option>
                </select>
              </td>
              <td>
                {l.kind === "cash" ? (
                  <select aria-label={`Currency of line ${i + 1}`} value={l.currency}
                    onChange={(e) => set(i, { currency: e.target.value })}>
                    <option value="CAD">CAD</option>
                    <option value="USD">USD</option>
                  </select>
                ) : (
                  <select required aria-label={`Security of line ${i + 1}`} value={l.security}
                    onChange={(e) => set(i, { security: e.target.value })}>
                    <option value="">Choose…</option>
                    {(securities.data ?? []).map((s) => (
                      <option key={s.security.id} value={s.security.id}>
                        {s.security.symbol ? `${s.security.symbol} · ${s.security.name}` : s.security.name}
                      </option>
                    ))}
                  </select>
                )}
              </td>
              <td>
                <input required inputMode="decimal" aria-label={`Amount of line ${i + 1}`} value={l.amount}
                  onChange={(e) => set(i, { amount: e.target.value })} />
              </td>
              <td className="row-actions">
                <button type="button" className="link" disabled={lines.length === 1}
                  onClick={() => setLines(lines.filter((_, j) => j !== i))}>
                  Remove<span className="visually-hidden"> line {i + 1}</span>
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {save.error && (
        <p className="error" role="alert">
          {errorText(save.error)}
        </p>
      )}
      <div className="actions">
        <button type="button" className="secondary"
          onClick={() => setLines([...lines, { kind: "position", security: "", currency: "CAD", amount: "" }])}>
          Add line
        </button>
        <button type="submit" disabled={save.isPending}>
          Save snapshot
        </button>
        <button type="button" className="secondary" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}
