"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { NativeSelect } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./configWrite";

type Access = "blocked" | "admins" | "everyone";
type Operation = { spec: string; operation: string; method: string; path: string; summary?: string; write: boolean; access: Access };

const label: Record<Access, string> = { blocked: "Blocked", admins: "Admins only", everyone: "Everyone" };

export default function ApiOperationsPanel({
  source,
  onState,
  disabled,
}: {
  source: string;
  onState: (state: WriteState) => void;
  disabled: boolean;
}) {
  const [saved, setSaved] = useState<Operation[] | null>(null);
  const [rows, setRows] = useState<Operation[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    fetch(`/api/v1/admin/graphjin/operations?source=${encodeURIComponent(source)}`)
      .then(async (res) => {
        const body = (await res.json().catch(() => null)) as { operations?: Operation[]; error?: string } | null;
        if (!live) return;
        if (!res.ok) {
          setError(body?.error ?? `HTTP ${res.status}`);
          return;
        }
        setSaved(body?.operations ?? []);
        setRows(body?.operations ?? []);
      })
      .catch((e) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [source]);

  if (error) return <p className="mt-3 text-ui-body-sm text-danger">OpenNeko could not list the operations: {error}</p>;
  if (!saved) return <p className="mt-3 text-ui-body-sm text-text2">Loading the operations.</p>;
  if (rows.length === 0) return <p className="mt-3 text-ui-body-sm text-text2">OpenNeko found no operation with an operationId in this API.</p>;

  const changed = rows.filter((row, i) => row.access !== saved[i].access);

  async function save() {
    const ok = await writeConfig(
      "/api/v1/admin/graphjin/sources",
      {
        action: "set_api_operations",
        name: source,
        operations: changed.map(({ spec, operation, access }) => ({ spec, operation, access })),
      },
      onState,
    );
    if (ok) setSaved(rows);
  }

  return (
    <div className="mt-3 border-t border-border pt-3">
      <p className="m-0 text-ui-caption text-text2">
        Everyone who is signed in can call a read operation. Set who can call each operation that changes data in {source}.
      </p>
      <ul className="m-0 mt-2 flex max-h-[420px] list-none flex-col gap-1 overflow-auto p-0">
        {rows.map((row, i) => (
          <li key={`${row.spec}-${row.operation}`} className="flex items-center justify-between gap-3">
            <label htmlFor={`operation-${source}-${i}`} className="min-w-0 flex-1 break-all text-ui-body-sm text-text">
              <span className="font-mono">
                {row.method} {row.path}
              </span>
              <span className="text-text2"> · {row.summary || row.operation}</span>
            </label>
            {row.write ? (
              <NativeSelect
                id={`operation-${source}-${i}`}
                className="w-40 shrink-0"
                value={row.access}
                disabled={disabled}
                onChange={(e) => setRows((prev) => prev.map((r, j) => (j === i ? { ...r, access: e.target.value as Access } : r)))}
              >
                {(Object.keys(label) as Access[]).map((access) => (
                  <option key={access} value={access}>
                    {label[access]}
                  </option>
                ))}
              </NativeSelect>
            ) : (
              <span id={`operation-${source}-${i}`} className="w-40 shrink-0 text-ui-caption text-text2">
                Read
              </span>
            )}
          </li>
        ))}
      </ul>
      <div className="mt-3 flex items-center gap-3">
        <Button variant="primary" size="sm" disabled={disabled || changed.length === 0} onClick={() => void save()}>
          Save operations
        </Button>
        <span className="text-ui-caption text-text2">
          {changed.length === 0 ? "No change." : `${changed.length} ${changed.length === 1 ? "operation" : "operations"} changed.`}
        </span>
      </div>
    </div>
  );
}
