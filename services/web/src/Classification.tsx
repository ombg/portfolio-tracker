import { useState, type FormEvent } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  CLASS_FIELDS,
  CLASS_FIELD_LABELS,
  CLASS_OPTIONS,
  api,
  type ClassBasis,
  type ClassField,
  type Classification,
} from "./api";
import { formatTime } from "./ImportsPage";
import { Removed, errorText, useRefresh } from "./Overrides";

// A security's classification (FR-5, AC-13, D-42): each field with the basis it rests on, the value without the
// user's override (the provider's or the default, never hidden), and the user's overrides. Unclassified fields are
// flagged (missing_metadata), never left blank.

const BASIS_TEXT: Record<ClassBasis, string> = {
  override: "Your override",
  provider: "Provider",
  default: "Default",
  none: "Unclassified",
};

export function classValue(field: ClassField, v: string | null): string {
  if (v === null) return "Unclassified";
  return field === "type" ? v.replace("_", " ").toUpperCase() : v;
}

export function ClassificationCard({ securityId, c, gic }: { securityId: string; c: Classification; gic: boolean }) {
  return (
    <div className="card scroll">
      <h2>Classification</h2>
      <p className="sub">
        Used by the diversification views. Defaults follow the security&apos;s type and listing; your override wins
        and can be removed to bring the original back.
      </p>
      <table aria-label="Classification">
        <thead>
          <tr>
            <th scope="col">Field</th>
            <th scope="col">Value</th>
            <th scope="col">Basis</th>
            <th scope="col">Without your override</th>
          </tr>
        </thead>
        <tbody>
          {CLASS_FIELDS.map((f) => {
            const v = c[f];
            return (
              <tr key={f}>
                <th scope="row">{CLASS_FIELD_LABELS[f]}</th>
                <td>
                  {classValue(f, v.value)}
                  {v.value === null && <span className="tag flag">missing</span>}
                </td>
                <td>{BASIS_TEXT[v.basis]}</td>
                <td className="sub">{v.basis === "override" ? classValue(f, v.without_override) : "–"}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      <ClassificationOverrideForm securityId={securityId} gic={gic} />
      <ClassificationOverrideList securityId={securityId} />
    </div>
  );
}

function ClassificationOverrideForm({ securityId, gic }: { securityId: string; gic: boolean }) {
  const refresh = useRefresh();
  const fields = CLASS_FIELDS.filter((f) => !(gic && f === "type"));
  const [field, setField] = useState<ClassField>("sector");
  const [value, setValue] = useState("");
  const [reason, setReason] = useState("");
  const options = CLASS_OPTIONS[field];
  const save = useMutation({
    mutationFn: () => api.createClassificationOverride({ security_id: securityId, field, value, reason }),
    onSuccess: () => {
      setValue("");
      setReason("");
      refresh();
    },
  });
  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate();
  }
  return (
    <form onSubmit={submit} aria-label="Override classification">
      <div className="grid">
        <label>
          Field
          <select
            value={field}
            onChange={(e) => {
              setField(e.target.value as ClassField);
              setValue("");
            }}
          >
            {fields.map((f) => (
              <option key={f} value={f}>
                {CLASS_FIELD_LABELS[f]}
              </option>
            ))}
          </select>
        </label>
        <label>
          Value
          {options ? (
            <select required value={value} onChange={(e) => setValue(e.target.value)}>
              <option value="">Choose…</option>
              {options.map((o) => (
                <option key={o} value={o}>
                  {classValue(field, o)}
                </option>
              ))}
            </select>
          ) : field === "country" ? (
            <input required maxLength={2} pattern="[A-Za-z]{2}" placeholder="e.g. CA" value={value}
              onChange={(e) => setValue(e.target.value)} />
          ) : (
            <input required maxLength={100} value={value} onChange={(e) => setValue(e.target.value)} />
          )}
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
          Override classification
        </button>
      </div>
    </form>
  );
}

function ClassificationOverrideList({ securityId }: { securityId: string }) {
  const refresh = useRefresh();
  const list = useQuery({
    queryKey: ["classification-overrides", securityId],
    queryFn: () => api.classificationOverrides(securityId),
  });
  const remove = useMutation({ mutationFn: api.removeClassificationOverride, onSuccess: refresh });
  if (list.isPending) return <p className="status">Loading overrides…</p>;
  if (list.error) return <p className="error">The overrides could not be loaded: {list.error.message}</p>;
  if (list.data.length === 0) return <p className="status">No classification overrides.</p>;
  return (
    <>
      <table aria-label="Classification overrides">
        <thead>
          <tr>
            <th scope="col">Field</th>
            <th scope="col">Value</th>
            <th scope="col">Reason</th>
            <th scope="col">Entered</th>
            <th scope="col"></th>
          </tr>
        </thead>
        <tbody>
          {list.data.map((o) => (
            <tr key={o.id} className={o.superseded_at ? "closed" : undefined}>
              <td>{CLASS_FIELD_LABELS[o.field]}</td>
              <td>{classValue(o.field, o.value)}</td>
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
