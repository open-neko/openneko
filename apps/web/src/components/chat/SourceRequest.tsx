"use client";

import { useEffect, useState } from "react";
import FirstSourceForm from "@/app/admin/settings/FirstSourceForm";
import { SOURCE_TYPES } from "@/app/admin/settings/graphjin/sourceTypes";
import { Card } from "@/components/ui/card";
import { useSession } from "@/lib/session-client";

type Request = { source_type?: string; name?: string };

/**
 * The form that a bot shows in its chat to connect a database. It is the form
 * of the Sources screen. The password goes from this form to the server; no
 * message and no bot holds it. The server tells the bot the result.
 */
export function SourceRequest({ request, threadId }: { request: Request; threadId: string }) {
  const session = useSession();
  const admin = session?.role === "admin";
  const [connected, setConnected] = useState<string | null>(null);
  const wanted = (request.name ?? "").trim().toLowerCase();
  const label = SOURCE_TYPES.find((t) => t.value === request.source_type)?.label;

  useEffect(() => {
    if (!admin || !wanted) return;
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/admin/graphjin/sources", { cache: "no-store" }).catch(() => null);
      if (!res?.ok || cancelled) return;
      const { sources } = (await res.json()) as { sources?: Array<{ name: string }> };
      const found = sources?.find((source) => source.name.toLowerCase() === wanted);
      if (found) setConnected(found.name);
    })();
    return () => {
      cancelled = true;
    };
  }, [admin, wanted]);

  if (session === undefined) return null;
  if (!admin) {
    return <p className="secret-request-note">Only an admin can connect a data source.</p>;
  }
  if (connected) {
    return (
      <p className="secret-request-note" role="status">
        The source {connected} is connected.
      </p>
    );
  }
  return (
    <Card padding="compact" className="secret-request">
      <p className="secret-request-title">Connect {label ?? "a database"}</p>
      <p className="secret-request-copy">
        The password goes to the server, which stores it encrypted. Your bot never reads it. Use a login that can only read.
      </p>
      <FirstSourceForm
        check
        initialType={request.source_type}
        initialName={request.name}
        chatThread={threadId}
        onReported={() => window.dispatchEvent(new Event("openneko:chat-changed"))}
        onAdded={(name) => setConnected(name)}
      />
    </Card>
  );
}
