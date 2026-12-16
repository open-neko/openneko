"use client";

import { Suspense, useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import EntryShell from "@/components/EntryShell";
import { Button } from "@/components/ui/button";
import { useSession } from "@/lib/session-client";

type ClientRequest = { clientName: string; redirectHost: string; local: boolean };

function ClientApproval() {
  const query = useSearchParams().toString();
  const session = useSession();
  const [request, setRequest] = useState<ClientRequest | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (session === undefined) return;
    const signIn = `/signin?returnTo=${encodeURIComponent(`/authorize?${query}`)}`;
    if (!session || (session.authEnabled && !session.user)) {
      window.location.assign(signIn);
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const res = await fetch(`/api/v1/my/oauth/authorize?${query}`, { cache: "no-store" });
        if (cancelled) return;
        if (res.status === 401) {
          window.location.assign(signIn);
          return;
        }
        const body = (await res.json().catch(() => ({}))) as ClientRequest & { error?: string };
        if (cancelled) return;
        if (res.ok) setRequest(body);
        else setError(body.error ?? `The request failed (${res.status}).`);
      } catch {
        if (!cancelled) setError("OpenNeko did not answer. Try again.");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [query, session]);

  async function decide(approve: boolean) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/my/oauth/authorize", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ approve, query }),
      });
      const body = (await res.json().catch(() => ({}))) as { redirect?: string; error?: string };
      if (res.ok && body.redirect) {
        window.location.assign(body.redirect);
        return;
      }
      setError(body.error ?? `The request failed (${res.status}).`);
    } catch {
      setError("OpenNeko did not answer. Try again.");
    }
    setBusy(false);
  }

  return (
    <EntryShell
      title="Connect a client."
      description="An MCP client, for example Claude, asks OpenNeko for work. The client acts with your rights."
    >
      <div className="entry-section-head">
        <p className="entry-section-kicker">MCP client</p>
        <h2>{request ? `Connect ${request.clientName}?` : error ? "This request is not valid" : "One moment"}</h2>
        {request ? (
          <p data-testid="authorize-target">
            {request.local
              ? "The answer goes to a program on this computer."
              : `The answer goes to ${request.redirectHost}. Approve only when you started this from that client.`}
          </p>
        ) : null}
      </div>

      {error ? (
        <div className="entry-error" role="alert">
          {error}
        </div>
      ) : null}

      {request ? (
        <div className="entry-fields">
          <Button variant="primary" size="lg" className="w-full" disabled={busy} onClick={() => void decide(true)}>
            {busy ? "Working…" : `Connect ${request.clientName}`}
          </Button>
          <Button variant="secondary" size="lg" className="w-full" disabled={busy} onClick={() => void decide(false)}>
            Deny
          </Button>
        </div>
      ) : null}
    </EntryShell>
  );
}

export default function AuthorizePage() {
  return (
    <Suspense fallback={null}>
      <ClientApproval />
    </Suspense>
  );
}
