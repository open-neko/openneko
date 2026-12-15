"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";

type SavedLogin = { id: string; site: string; login: string; createdAt: string };

async function readError(res: Response, fallback: string): Promise<string> {
  const body = (await res.json().catch(() => null)) as { error?: string } | null;
  return body?.error ?? `${fallback} (${res.status})`;
}

/**
 * Saved logins: the site logins that the person gives to their bots. The
 * server types a password into the bot's browser; no screen shows it.
 */
export function SavedLogins() {
  const [items, setItems] = useState<SavedLogin[]>([]);
  const [site, setSite] = useState("");
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/my/vault", { cache: "no-store" });
      if (!res.ok || cancelled) return;
      setItems(((await res.json()) as { items: SavedLogin[] }).items);
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  async function save() {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/my/vault", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ site: site.trim(), login: login.trim(), password }),
      });
      if (!res.ok) throw new Error(await readError(res, "could not save the login"));
      const { item } = (await res.json()) as { item: SavedLogin };
      setItems((current) =>
        [...current.filter((it) => it.id !== item.id), item].sort((a, b) => a.site.localeCompare(b.site)),
      );
      setSite("");
      setLogin("");
      setPassword("");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function remove(id: string) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch(`/api/v1/my/vault/${id}`, { method: "DELETE" });
      if (!res.ok) throw new Error(await readError(res, "could not remove the login"));
      setItems((current) => current.filter((it) => it.id !== id));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const ready = site.trim() !== "" && login.trim() !== "" && password !== "";

  return (
    <div className="mt-6 border-t border-border pt-5" data-testid="saved-logins">
      <h3 className="text-ui-body font-semibold text-text">Saved logins</h3>
      <p className="mt-1 text-ui-body-sm text-text2">
        Give your bots a login for a site. A bot can sign in with it. No screen shows the password, and your bots do
        not read it.
      </p>

      {error ? (
        <div className="mt-3 rounded-control bg-danger-soft px-3 py-2 text-sm text-danger" role="alert">
          {error}
        </div>
      ) : null}

      <form
        className="mt-3 grid gap-2.5 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end"
        autoComplete="off"
        onSubmit={(event) => {
          event.preventDefault();
          if (ready && !busy) void save();
        }}
      >
        <Field label="Site" htmlFor="profile-vault-site">
          <Input
            id="profile-vault-site"
            value={site}
            maxLength={253}
            disabled={busy}
            onChange={(event) => setSite(event.target.value)}
            placeholder="supplier.example"
          />
        </Field>
        <Field label="Login name" htmlFor="profile-vault-login">
          <Input
            id="profile-vault-login"
            value={login}
            maxLength={200}
            disabled={busy}
            autoComplete="off"
            onChange={(event) => setLogin(event.target.value)}
          />
        </Field>
        <Field label="Password" htmlFor="profile-vault-password">
          <Input
            id="profile-vault-password"
            type="password"
            value={password}
            maxLength={1000}
            disabled={busy}
            autoComplete="new-password"
            onChange={(event) => setPassword(event.target.value)}
          />
        </Field>
        <Button type="submit" variant="secondary" disabled={busy || !ready}>
          {busy ? "Working…" : "Save"}
        </Button>
      </form>

      {items.length > 0 ? (
        <ul className="m-0 mt-3 grid list-none gap-2 p-0">
          {items.map((item) => (
            <li
              key={item.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-bg px-3 py-2 text-ui-body-sm"
            >
              <div className="min-w-0">
                <span className="font-semibold text-text">{item.site}</span>
                <span className="ml-2 break-all text-text2">{item.login}</span>
              </div>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => void remove(item.id)}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
