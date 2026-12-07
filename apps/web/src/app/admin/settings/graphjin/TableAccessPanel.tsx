"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { NativeSelect } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./configWrite";

type Access = "everyone" | "admins" | "nobody";
type TableRow = { schema?: string; table: string; access: Access };

const label: Record<Access, string> = { everyone: "Everyone", admins: "Admins only", nobody: "Nobody" };

function fullName(row: TableRow): string {
  return row.schema ? `${row.schema}.${row.table}` : row.table;
}

export default function TableAccessPanel({
  source,
  onState,
  disabled,
}: {
  source: string;
  onState: (state: WriteState) => void;
  disabled: boolean;
}) {
  const [saved, setSaved] = useState<TableRow[] | null>(null);
  const [rows, setRows] = useState<TableRow[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    fetch(`/api/v1/admin/graphjin/tables?source=${encodeURIComponent(source)}`)
      .then(async (res) => {
        const body = (await res.json().catch(() => null)) as { tables?: TableRow[]; error?: string } | null;
        if (!live) return;
        if (!res.ok) {
          setError(body?.error ?? `HTTP ${res.status}`);
          return;
        }
        setSaved(body?.tables ?? []);
        setRows(body?.tables ?? []);
      })
      .catch((e) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [source]);

  if (error) return <p className="mt-3 text-ui-body-sm text-danger">OpenNeko could not list the tables: {error}</p>;
  if (!saved) return <p className="mt-3 text-ui-body-sm text-text2">Loading the tables.</p>;
  if (rows.length === 0) return <p className="mt-3 text-ui-body-sm text-text2">GraphJin lists no table in this source.</p>;

  const changed = rows.filter((row, i) => row.access !== saved[i].access);

  async function save() {
    const pick = (access: Access) => changed.filter((row) => row.access === access).map(fullName);
    const ok = await writeConfig(
      "/api/v1/admin/graphjin/sources",
      {
        action: "set_source_tables",
        source,
        blockedTables: pick("nobody"),
        adminTables: pick("admins"),
        openTables: pick("everyone"),
      },
      onState,
    );
    if (ok) setSaved(rows);
  }

  return (
    <div className="mt-3 border-t border-border pt-3">
      <p className="m-0 text-ui-caption text-text2">Who reads each table of {source}.</p>
      <ul className="m-0 mt-2 flex max-h-[420px] list-none flex-col gap-1 overflow-auto p-0">
        {rows.map((row, i) => (
          <li key={fullName(row)} className="flex items-center justify-between gap-3">
            <label htmlFor={`access-${source}-${i}`} className="min-w-0 break-all font-mono text-ui-body-sm text-text">
              {fullName(row)}
            </label>
            <NativeSelect
              id={`access-${source}-${i}`}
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
          </li>
        ))}
      </ul>
      <div className="mt-3 flex items-center gap-3">
        <Button variant="primary" size="sm" disabled={disabled || changed.length === 0} onClick={() => void save()}>
          Save table access
        </Button>
        <span className="text-ui-caption text-text2">
          {changed.length === 0 ? "No change." : `${changed.length} ${changed.length === 1 ? "table" : "tables"} changed.`}
        </span>
      </div>
    </div>
  );
}
