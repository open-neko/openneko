"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";

type DoorToken = { id: string; name: string; createdAt: string; lastUsedAt: string };
type NewToken = { id: string; name: string; token: string; endpoint: string };

async function readError(res: Response, fallback: string): Promise<string> {
  const body = (await res.json().catch(() => null)) as { error?: string } | null;
  return body?.error ?? `${fallback} (${res.status})`;
}

/**
 * MCP clients: the address of the server's MCP endpoint and the person's
 * tokens for it. A token shows once, when the person makes it.
 */
export function McpClients({ signInEnabled }: { signInEnabled: boolean }) {
  const [endpoint, setEndpoint] = useState("");
  const [tokens, setTokens] = useState<DoorToken[]>([]);
  const [name, setName] = useState("");
  const [created, setCreated] = useState<NewToken | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/my/door-tokens", { cache: "no-store" });
      if (!res.ok || cancelled) return;
      const body = (await res.json()) as { tokens: DoorToken[]; endpoint: string };
      setTokens(body.tokens);
      setEndpoint(body.endpoint);
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  async function makeToken() {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/my/door-tokens", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: name.trim() || "MCP client" }),
      });
      if (!res.ok) throw new Error(await readError(res, "could not make the token"));
      const token = (await res.json()) as NewToken;
      setCreated(token);
      setEndpoint(token.endpoint);
      const now = new Date().toISOString();
      setTokens((current) => [{ id: token.id, name: token.name, createdAt: now, lastUsedAt: now }, ...current]);
      setName("");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function removeToken(id: string) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`/api/v1/my/door-tokens/${id}`, { method: "DELETE" });
      if (!res.ok) throw new Error(await readError(res, "could not remove the token"));
      setTokens((current) => current.filter((t) => t.id !== id));
      setCreated((current) => (current?.id === id ? null : current));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const command = created
    ? `claude mcp add --transport http openneko ${created.endpoint} --header "Authorization: Bearer ${created.token}"`
    : "";

  return (
    <div className="mt-6 border-t border-border pt-5" data-testid="mcp-clients">
      <h3 className="text-ui-body font-semibold text-text">MCP clients</h3>
      <p className="mt-1 text-ui-body-sm text-text2">
        Connect an MCP client, for example Claude Code, and ask OpenNeko for work. The client acts with your rights.
      </p>
      {endpoint ? (
        <p className="mt-2 text-ui-body-sm text-text2">
          Address: <code className="break-all font-mono text-text" data-testid="mcp-endpoint">{endpoint}</code>
        </p>
      ) : null}
      {endpoint && signInEnabled ? (
        <p className="mt-2 text-ui-body-sm text-text2">
          A client that signs in for you, for example the Claude app, needs only this address. You approve it in the
          browser, and it then shows in the list below. Make a token for a client that takes a header.
        </p>
      ) : null}

      {error ? (
        <div className="mt-3 rounded-control bg-danger-soft px-3 py-2 text-sm text-danger" role="alert">
          {error}
        </div>
      ) : null}

      {signInEnabled ? (
        <div className="mt-3 flex flex-wrap items-end gap-2.5">
          <div className="min-w-0 flex-1">
            <Field label="Client name" htmlFor="profile-mcp-name">
              <Input
                id="profile-mcp-name"
                value={name}
                maxLength={80}
                disabled={busy}
                onChange={(event) => setName(event.target.value)}
                placeholder="Claude Code"
              />
            </Field>
          </div>
          <Button variant="secondary" disabled={busy} onClick={() => void makeToken()}>
            {busy ? "Working…" : "Make a token"}
          </Button>
        </div>
      ) : (
        <p className="mt-2 text-ui-body-sm text-text2">Sign-in is off on this install, so a client needs no token.</p>
      )}

      {created ? (
        <div className="mt-3 rounded-control border border-border bg-bg px-3 py-2 text-ui-body-sm" data-testid="mcp-new-token">
          <div className="font-semibold text-text">Copy this token now. OpenNeko does not show it again.</div>
          <code className="mt-1 block break-all font-mono text-text">{created.token}</code>
          <div className="mt-2 text-text2">For Claude Code, run:</div>
          <code className="mt-1 block break-all font-mono text-text">{command}</code>
        </div>
      ) : null}

      {tokens.length > 0 ? (
        <ul className="m-0 mt-3 grid list-none gap-2 p-0">
          {tokens.map((token) => (
            <li
              key={token.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-bg px-3 py-2 text-ui-body-sm"
            >
              <div className="min-w-0 font-semibold text-text">{token.name}</div>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => void removeToken(token.id)}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
