"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { Card } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ActionGroup } from "@/components/ui/action-group";

export type ReleaseNoticeData = {
  checkOn: boolean;
  current: string;
  update: {
    version: string;
    summary: string[] | null;
    security: boolean;
    databaseChanges: boolean;
  } | null;
  install: { kind: string; label: string; steps: string[] };
};

export function ReleaseNoticeCard({
  notice,
  onDismiss,
  busy = false,
}: {
  notice: ReleaseNoticeData;
  onDismiss: () => void;
  busy?: boolean;
}) {
  const update = notice.update;
  if (!update) return null;
  const summary = (update.summary ?? []).filter((line) => line.trim() !== "");
  return (
    <Card as="section" className="settings-card mb-6" aria-labelledby="release-notice-title">
      <div className="settings-card-head">
        <div>
          <h2 id="release-notice-title" className="settings-card-title">
            OpenNeko {update.version} is ready. You run {notice.current}.
          </h2>
          <p className="settings-card-copy">
            OpenNeko does not update by itself. You choose when to update.
          </p>
        </div>
        <div className="settings-source">
          <Badge variant={update.security ? "danger" : "success"}>
            {update.security ? "Important: security fix" : "Update ready"}
          </Badge>
        </div>
      </div>
      {update.databaseChanges ? (
        <p className="mt-3 text-ui-body-sm text-warn-ink">
          This update changes the database. Make a backup before you update.
        </p>
      ) : null}
      {summary.length > 0 ? (
        <div className="mt-4">
          <h3 className="font-display text-ui-body-sm font-bold text-text">What changed</h3>
          <ul className="mt-2 grid gap-1 text-ui-body-sm text-text2">
            {summary.map((line, i) =>
              line.startsWith("• ") ? (
                <li key={i} className="ml-5 list-disc">{line.slice(2)}</li>
              ) : (
                <li key={i} className="mt-1 font-semibold text-text">{line}</li>
              ),
            )}
          </ul>
        </div>
      ) : null}
      <div className="mt-4">
        <h3 className="font-display text-ui-body-sm font-bold text-text">
          How to update: {notice.install.label}
        </h3>
        <ol className="mt-2 grid list-decimal gap-1 pl-5 text-ui-body-sm text-text2">
          {notice.install.steps.map((step, i) => (
            <li key={i}>{step}</li>
          ))}
        </ol>
      </div>
      <ActionGroup align="start" className="mt-5">
        <Button type="button" variant="secondary" disabled={busy} onClick={onDismiss}>
          {busy ? "Hiding…" : "Hide until the next version"}
        </Button>
      </ActionGroup>
    </Card>
  );
}

export default function ReleaseNotice() {
  const [notice, setNotice] = useState<ReleaseNoticeData | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let cancelled = false;
    void fetch("/api/v1/admin/release-notice", { cache: "no-store" })
      .then((r) => (r.ok ? (r.json() as Promise<ReleaseNoticeData>) : null))
      .then((data) => {
        if (!cancelled) setNotice(data);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);
  if (!notice?.update) return null;
  const dismiss = async () => {
    setBusy(true);
    try {
      const res = await fetch("/api/v1/admin/release-notice/dismiss", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ version: notice.update?.version }),
      });
      if (!res.ok) throw new Error("The notice did not hide. Try again.");
      setNotice({ ...notice, update: null });
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };
  return <ReleaseNoticeCard notice={notice} onDismiss={() => void dismiss()} busy={busy} />;
}
