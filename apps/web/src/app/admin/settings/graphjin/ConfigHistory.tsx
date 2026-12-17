"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { writeConfig, type WriteState } from "./configWrite";
import { WriteStatus } from "./WriteStatus";
import { confirmDialog } from "@/components/ConfirmModal";
import { Card } from "@/components/ui/card";

type Version = { id: string; actor: string; actorName: string; reason: string; createdAt: string };
type Detail = { before: string; after: string; secretsChanged: boolean };
type DiffLine = { sign: " " | "+" | "-"; text: string };

const HISTORY = "/api/v1/admin/graphjin/history";

// diffLines is a line diff by longest common subsequence. A config has
// some thousand lines at most.
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before === "" ? [] : before.replace(/\n$/, "").split("\n");
  const b = after === "" ? [] : after.replace(/\n$/, "").split("\n");
  const width = b.length + 1;
  const table = new Uint32Array((a.length + 1) * width);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      table[i * width + j] =
        a[i] === b[j] ? table[(i + 1) * width + j + 1] + 1 : Math.max(table[(i + 1) * width + j], table[i * width + j + 1]);
    }
  }
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ sign: " ", text: a[i] });
      i++;
      j++;
    } else if (table[(i + 1) * width + j] >= table[i * width + j + 1]) {
      out.push({ sign: "-", text: a[i++] });
    } else {
      out.push({ sign: "+", text: b[j++] });
    }
  }
  while (i < a.length) out.push({ sign: "-", text: a[i++] });
  while (j < b.length) out.push({ sign: "+", text: b[j++] });
  return out;
}

// changedLines keeps each changed line and two lines around it.
export function changedLines(lines: DiffLine[]): (DiffLine | null)[] {
  const keep = new Set<number>();
  lines.forEach((line, i) => {
    if (line.sign === " ") return;
    for (let k = Math.max(0, i - 2); k <= Math.min(lines.length - 1, i + 2); k++) keep.add(k);
  });
  const out: (DiffLine | null)[] = [];
  let last = -1;
  [...keep].sort((x, y) => x - y).forEach((i) => {
    if (last >= 0 && i > last + 1) out.push(null);
    out.push(lines[i]);
    last = i;
  });
  return out;
}

function when(iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? iso : date.toLocaleString();
}

export default function ConfigHistory({ refreshKey, onRestored }: { refreshKey: number; onRestored?: () => void }) {
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [detail, setDetail] = useState<Detail | null>(null);
  const [state, setState] = useState<WriteState>({ kind: "idle" });
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let live = true;
    fetch(HISTORY)
      .then(async (res) => {
        const body = (await res.json().catch(() => null)) as { versions?: Version[]; error?: string } | null;
        if (!live) return;
        if (res.ok) setVersions(body?.versions ?? []);
        else setError(body?.error ?? `HTTP ${res.status}`);
      })
      .catch((e) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [refreshKey, reload]);

  async function show(id: string) {
    if (open === id) {
      setOpen(null);
      return;
    }
    setOpen(id);
    setDetail(null);
    const res = await fetch(`${HISTORY}/${id}`);
    if (res.ok) setDetail((await res.json()) as Detail);
  }

  async function restore(version: Version) {
    const ok = await confirmDialog({
      title: `Restore the configuration of ${when(version.createdAt)}?`,
      description: "DeepORG loads it again.",
      confirmLabel: "Restore configuration",
    });
    if (!ok) return;
    if (await writeConfig(`${HISTORY}/${version.id}/restore`, {}, setState)) {
      setReload((n) => n + 1);
      onRestored?.();
    }
  }

  const busy = state.kind === "saving";

  return (
    <Card as="section" className="settings-card" aria-labelledby="config-history-title">
      <div className="settings-card-head">
        <div>
          <h2 id="config-history-title" className="settings-card-title">
            History
          </h2>
          <p className="settings-card-copy">Each change of the configuration: who made it, when and why.</p>
        </div>
      </div>
      {error ? <p className="m-0 text-ui-body-sm text-danger">OpenNeko could not read the history: {error}</p> : null}
      {versions && versions.length === 0 ? <p className="m-0 text-ui-body-sm text-text2">No change yet.</p> : null}
      <ol className="m-0 flex list-none flex-col gap-2 p-0">
        {(versions ?? []).map((version, index) => (
          <li key={version.id} className="rounded-lg border border-border bg-bg px-3 py-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <div className="min-w-0 flex-1">
                <div className="break-words text-ui-body-sm text-text">{version.reason || "No reason given"}</div>
                <div className="text-ui-caption text-text2">
                  {version.actorName} · {when(version.createdAt)}
                  {index === 0 ? " · Current" : ""}
                </div>
              </div>
              <Button size="sm" aria-expanded={open === version.id} onClick={() => void show(version.id)}>
                {open === version.id ? "Hide the change" : "Show the change"}
              </Button>
              {index === 0 ? null : (
                <Button size="sm" disabled={busy} onClick={() => void restore(version)}>
                  Restore
                </Button>
              )}
            </div>
            {open === version.id ? <VersionDiff detail={detail} /> : null}
          </li>
        ))}
      </ol>
      <div className="mt-3">
        <WriteStatus state={state} />
      </div>
    </Card>
  );
}

function VersionDiff({ detail }: { detail: Detail | null }) {
  if (!detail) return <p className="mt-3 text-ui-body-sm text-text2">Loading the change.</p>;
  const lines = changedLines(diffLines(detail.before, detail.after));
  if (lines.length === 0) {
    return (
      <p className="mt-3 text-ui-body-sm text-text2">
        {detail.secretsChanged ? "Only a secret changed. OpenNeko hides secrets." : "The configuration is the same as the version before."}
      </p>
    );
  }
  return (
    <pre
      aria-label="Changed lines, secrets hidden"
      className="mt-3 max-h-[420px] overflow-auto rounded-inner border border-border bg-card px-3 py-3 font-mono text-xs leading-[1.6] text-text"
    >
      {lines.map((line, i) =>
        line === null ? (
          <div key={i} className="text-text2">
            ...
          </div>
        ) : (
          <div key={i} className={line.sign === "+" ? "text-success-ink" : line.sign === "-" ? "text-danger" : "text-text2"}>
            {line.sign} {line.text}
          </div>
        ),
      )}
    </pre>
  );
}
