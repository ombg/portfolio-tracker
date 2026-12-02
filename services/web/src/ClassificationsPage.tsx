import { useMemo, useRef, useState, type FormEvent } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  ApiError,
  CLASS_FIELDS,
  CLASS_OPTIONS,
  api,
  type BatchItemError,
  type ClassField,
  type ClassValue,
  type ClassificationCSVResult,
  type ClassificationChange,
  type SecurityClassification,
} from "./api";
import { classValue } from "./Classification";
import { errorText, useRefresh } from "./Overrides";
import { href } from "./route";

// Classification by hand (D-43, Q-25): every security of the ledger in one table, a column per field. Edited cells
// are marked and saved together as overrides under one reason; a CSV export can be edited in a spreadsheet and read
// back into the table for review before anything is saved. Defaults and the provider's type stay visible.

const SHORT: Record<ClassField, string> = {
  type: "Type",
  sector: "Sector",
  industry: "Industry",
  asset_class: "Asset class",
  country: "Country",
  region: "Region",
  market_cap_group: "Market cap",
};

const BASIS: Record<ClassValue["basis"], string> = {
  override: "your override",
  provider: "provider",
  default: "default",
  none: "unclassified",
};

type Edits = Record<string, string>; // `${security_id}|${field}` -> the cell's text; "" clears it

const key = (id: string, f: ClassField) => `${id}|${f}`;

/** The changes the edits make: a different value sets an override; an emptied overridden cell removes it. */
function changesOf(list: SecurityClassification[], edits: Edits): ClassificationChange[] {
  const out: ClassificationChange[] = [];
  for (const s of list) {
    for (const f of CLASS_FIELDS) {
      const e = edits[key(s.security.id, f)];
      if (e === undefined) continue;
      const v = s.classification[f];
      const t = e.trim();
      if (t === "") {
        if (v.basis === "override") out.push({ security_id: s.security.id, field: f, value: null });
      } else if ((v.value ?? "").toLowerCase() !== t.toLowerCase()) {
        out.push({ security_id: s.security.id, field: f, value: t });
      }
    }
  }
  return out;
}

function label(s: SecurityClassification): string {
  return s.security.symbol ?? s.security.name;
}

export function ClassificationsPage() {
  const refresh = useRefresh();
  const list = useQuery({ queryKey: ["classifications"], queryFn: api.classifications });
  const [edits, setEdits] = useState<Edits>({});
  const [reason, setReason] = useState("");
  const [onlyMissing, setOnlyMissing] = useState(false);
  const [csv, setCsv] = useState<ClassificationCSVResult | null>(null);
  const [saved, setSaved] = useState<string | null>(null);
  const file = useRef<HTMLInputElement>(null);

  const securities = list.data ?? [];
  const changes = useMemo(() => changesOf(securities, edits), [securities, edits]);
  const changed = useMemo(() => new Set(changes.map((c) => key(c.security_id, c.field))), [changes]);

  const save = useMutation({
    mutationFn: () => api.applyClassifications(reason, changes),
    onSuccess: (r) => {
      setEdits({});
      setCsv(null);
      setSaved(`Saved: ${r.created} set, ${r.removed} removed${r.unchanged ? `, ${r.unchanged} unchanged` : ""}.`);
      refresh();
    },
  });
  const read = useMutation({
    mutationFn: async (f: File) => api.readClassificationsCSV(await f.text()),
    onSuccess: (r) => {
      setCsv(r);
      setSaved(null);
      setEdits((prev) => {
        const next = { ...prev };
        for (const c of r.changes) next[key(c.security_id, c.field)] = c.value ?? "";
        return next;
      });
    },
    onSettled: () => {
      if (file.current) file.current.value = "";
    },
  });

  function edit(id: string, f: ClassField, v: string) {
    setSaved(null);
    save.reset(); // a rejected batch's errors point at its own list of changes
    setEdits((prev) => ({ ...prev, [key(id, f)]: v }));
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }

  const shown = onlyMissing
    ? securities.filter((s) => CLASS_FIELDS.some((f) => s.classification[f].value === null))
    : securities;
  const missing = securities.filter((s) => CLASS_FIELDS.some((f) => s.classification[f].value === null)).length;

  return (
    <section>
      <div className="toolbar">
        <h1>Classifications</h1>
        <span className="spacer" />
        <a href={href({ page: "diversification" })}>Back to diversification</a>
      </div>
      <div className="card">
        <p className="sub">
          No market-data provider fills sector, industry, country or market cap, so these come from defaults by type
          and listing and from what you enter here. Each changed cell becomes your override (with the reason below);
          empty an overridden cell to bring the default back. Overrides are <strong>bold</strong>, unclassified
          fields are flagged.
        </p>
        <div className="toolbar csv-bar">
          <a href="/api/classifications/csv" download="classifications.csv">
            Export CSV
          </a>
          <label className="inline">
            Import CSV
            <input
              ref={file}
              type="file"
              accept=".csv,text/csv"
              aria-label="Import CSV"
              disabled={read.isPending || list.isPending}
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) read.mutate(f);
              }}
            />
          </label>
          <span className="spacer" />
          <label className="inline">
            <input type="checkbox" checked={onlyMissing} onChange={(e) => setOnlyMissing(e.target.checked)} />
            Only securities with unclassified fields ({missing})
          </label>
        </div>
        <p className="sub">
          The export holds the saved values. Edit it in a spreadsheet, keep the security_id column (or symbol), and
          import it: the differences are loaded into the table for review; nothing is saved until you save.
        </p>
        {read.error && (
          <p className="error" role="alert">
            The file could not be read: {errorText(read.error)}
          </p>
        )}
        {csv && <CSVSummary r={csv} securities={securities} />}
      </div>

      {list.isPending && <p className="status">Loading classifications…</p>}
      {list.error && (
        <p className="error" role="alert">
          The classifications could not be loaded: {list.error.message}
        </p>
      )}
      {list.data && securities.length === 0 && <p className="status">No securities in your ledger yet.</p>}
      {list.data && securities.length > 0 && (
        <form onSubmit={submit} aria-label="Edit classifications">
          <div className="scroll">
            <table className="class-grid" aria-label="Classifications">
              <thead>
                <tr>
                  <th scope="col">Security</th>
                  {CLASS_FIELDS.map((f) => (
                    <th key={f} scope="col">
                      {SHORT[f]}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => (
                  <tr key={s.security.id}>
                    <th scope="row">
                      <a href={href({ page: "security", id: s.security.id })}>{label(s)}</a>
                      {s.security.exchange && <span className="sub"> {s.security.exchange}</span>}
                      <div className="sub">{s.security.name}</div>
                    </th>
                    {CLASS_FIELDS.map((f) => (
                      <td key={f}>
                        <Cell
                          s={s}
                          field={f}
                          text={edits[key(s.security.id, f)]}
                          changed={changed.has(key(s.security.id, f))}
                          onChange={(v) => edit(s.security.id, f, v)}
                        />
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="card save-bar">
            <div className="grid">
              <label className="wide">
                Reason (applies to every change)
                <input
                  required
                  maxLength={500}
                  placeholder="e.g. issuer's annual report, fund facts"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              </label>
            </div>
            {save.error && <SaveError err={save.error} changes={changes} securities={securities} />}
            {saved && (
              <p className="status" role="status">
                {saved}
              </p>
            )}
            <div className="actions">
              <button type="submit" disabled={save.isPending || changes.length === 0}>
                Save {changes.length} {changes.length === 1 ? "change" : "changes"}
              </button>
              <button
                type="button"
                className="secondary"
                disabled={Object.keys(edits).length === 0}
                onClick={() => {
                  setEdits({});
                  setCsv(null);
                  save.reset();
                }}
              >
                Discard edits
              </button>
            </div>
          </div>
        </form>
      )}
    </section>
  );
}

function Cell({
  s,
  field,
  text,
  changed,
  onChange,
}: {
  s: SecurityClassification;
  field: ClassField;
  text: string | undefined;
  changed: boolean;
  onChange: (v: string) => void;
}) {
  const v = s.classification[field];
  const value = text ?? v.value ?? "";
  const gic = field === "type" && s.classification.type.without_override === "gic";
  const cls = [changed ? "edited" : "", v.basis === "override" ? "basis-override" : "", v.value === null && !changed ? "missing" : ""]
    .filter(Boolean)
    .join(" ");
  const original = v.basis === "override" ? `; without it: ${classValue(field, v.without_override)}` : "";
  const title = `${classValue(field, v.value)} (${BASIS[v.basis]}${original})`;
  const aria = `${SHORT[field]} of ${label(s)}`;
  const options = CLASS_OPTIONS[field];
  if (options) {
    const extra = v.value !== null && !options.includes(v.value) ? [v.value] : []; // e.g. a fund's market cap "Fund"
    return (
      <select className={cls} title={title} aria-label={aria} value={value} disabled={gic}
        onChange={(e) => onChange(e.target.value)}>
        {v.basis === "override" ? (
          <option value="">Remove override ({classValue(field, v.without_override)})</option>
        ) : (
          v.value === null && <option value="">Unclassified</option>
        )}
        {[...extra, ...options].map((o) => (
          <option key={o} value={o}>
            {classValue(field, o)}
          </option>
        ))}
      </select>
    );
  }
  return (
    <input
      className={cls}
      title={title}
      aria-label={aria}
      value={value}
      size={field === "country" ? 3 : 14}
      maxLength={field === "country" ? 2 : 100}
      placeholder={v.basis === "override" ? (v.without_override ?? "Unclassified") : "Unclassified"}
      onChange={(e) => onChange(field === "country" ? e.target.value.toUpperCase() : e.target.value)}
    />
  );
}

function CSVSummary({ r, securities }: { r: ClassificationCSVResult; securities: SecurityClassification[] }) {
  const byId = new Map(securities.map((s) => [s.security.id, s]));
  return (
    <div className={r.errors.length ? "notice blocking" : "notice"} role="status">
      <p>
        Read {r.rows} {r.rows === 1 ? "row" : "rows"}: {r.changes.length}{" "}
        {r.changes.length === 1 ? "change" : "changes"} loaded into the table for review.
        {r.errors.length > 0 && ` ${r.errors.length} ${r.errors.length === 1 ? "problem" : "problems"}: those lines were skipped.`}
      </p>
      {r.ignored_columns.length > 0 && <p className="sub">Ignored columns: {r.ignored_columns.join(", ")}</p>}
      {r.errors.length > 0 && (
        <ul className="msg">
          {r.errors.map((e, i) => (
            <li key={i}>
              Line {e.line}
              {e.column ? `, ${e.column}` : ""}: {e.message}
            </li>
          ))}
        </ul>
      )}
      {r.changes.length > 0 && (
        <details>
          <summary>Changes from the file</summary>
          <ul className="msg">
            {r.changes.map((c, i) => {
              const s = byId.get(c.security_id);
              return (
                <li key={i}>
                  Line {c.line}: {s ? label(s) : c.security_id} {SHORT[c.field]}{" "}
                  {classValue(c.field, c.from)} → {c.value === null ? "remove override" : classValue(c.field, c.value)}
                </li>
              );
            })}
          </ul>
        </details>
      )}
    </div>
  );
}

function SaveError({
  err,
  changes,
  securities,
}: {
  err: Error;
  changes: ClassificationChange[];
  securities: SecurityClassification[];
}) {
  const items = err instanceof ApiError ? (err.data.items as BatchItemError[] | undefined) : undefined;
  if (!items) {
    return (
      <p className="error" role="alert">
        {errorText(err)}
      </p>
    );
  }
  const byId = new Map(securities.map((s) => [s.security.id, s]));
  return (
    <div className="error" role="alert">
      <p>{err.message}</p>
      <ul className="msg">
        {items.map((it) => {
          const c = changes[it.index];
          const s = c && byId.get(c.security_id);
          return (
            <li key={it.index}>
              {s ? label(s) : "?"} {c ? SHORT[c.field] : ""}: {it.message}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
