"use client";

import { useEffect, useState } from "react";
import { ActionGroup } from "@/components/ui/action-group";
import { Alert } from "@/components/ui/alert";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { useSession } from "@/lib/session-client";

type Request = { id: string; bot_id: string; bot: string; goal: string; authority: string; user_id?: string };
type State = "pending" | "allowed" | "declined";

/**
 * A form that a bot shows in its chat to ask for standing authority for a
 * goal. The answer of the person goes to the server; no message grants it.
 */
export function AuthorityRequest({ request, onAnswered }: { request: Request; onAnswered: (message: string) => void }) {
  const session = useSession();
  const [state, setState] = useState<State | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mine = !request.user_id || !session?.user || session.user.id === request.user_id;
  const path = `/api/v1/bots/${request.bot_id}/authority/${request.id}`;

  useEffect(() => {
    if (!mine) return;
    let cancelled = false;
    void (async () => {
      const res = await fetch(path, { cache: "no-store" });
      if (cancelled) return;
      setState(res.ok ? ((await res.json()) as { state: State }).state : "pending");
    })();
    return () => {
      cancelled = true;
    };
  }, [mine, path]);

  async function answer(allow: boolean) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(path, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ allow }),
      });
      if (!res.ok) throw new Error(`The answer was not saved (${res.status}). Try again.`);
      const next = ((await res.json()) as { state: State }).state;
      setState(next);
      onAnswered(
        next === "allowed"
          ? `I allow this from now on: ${request.authority}`
          : `Keep asking me before you do this: ${request.authority}`,
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  if (!mine) return <p className="secret-request-note">{request.bot} asks its person for authority.</p>;
  if (state === "allowed") {
    return (
      <p className="secret-request-note" role="status">
        You allowed this: {request.authority}
      </p>
    );
  }
  if (state === "declined") {
    return (
      <p className="secret-request-note" role="status">
        I keep asking you before this: {request.authority}
      </p>
    );
  }
  return (
    <Card padding="compact" className="secret-request" role="group" aria-label={`${request.bot} asks for your go-ahead`}>
      <p className="secret-request-title">May I do this from now on?</p>
      <p className="authority-request-text">{request.authority}</p>
      <p className="secret-request-copy">
        With your go-ahead, I do this for the goal with no question each time: {request.goal}
      </p>
      {error ? (
        <Alert variant="destructive" className="text-ui-body-sm">
          {error}
        </Alert>
      ) : null}
      <ActionGroup>
        <Button disabled={busy || state === null} onClick={() => void answer(true)}>
          Allow
        </Button>
        <Button variant="secondary" disabled={busy || state === null} onClick={() => void answer(false)}>
          Keep asking me
        </Button>
      </ActionGroup>
    </Card>
  );
}
