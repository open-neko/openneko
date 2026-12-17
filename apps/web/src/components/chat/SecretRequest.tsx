"use client";

import { useEffect, useId, useState } from "react";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Alert } from "@/components/ui/alert";
import { Field, Input } from "@/components/ui/field";
import { useSession } from "@/lib/session-client";

type Request = {
  kind: "login" | "secret";
  site: string;
  name: string;
  fields: Array<{ name: string; label: string; secret: boolean; value?: string }>;
  user_id?: string;
};
type SavedItem = { site: string; login: string };

/**
 * A form that a bot shows in its chat. Each value goes from this form to the
 * vault of the person; no message and no bot holds it.
 */
export function SecretRequest({ request, onSaved }: { request: Request; onSaved: (message: string) => void }) {
  const id = useId();
  const session = useSession();
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(request.fields.map((field) => [field.name, field.value ?? ""])),
  );
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mine = !request.user_id || !session?.user || session.user.id === request.user_id;
  const login = request.kind === "login";
  const what = login ? "the login" : request.name;

  useEffect(() => {
    if (!mine) return;
    let cancelled = false;
    void (async () => {
      const res = await fetch("/api/v1/my/vault", { cache: "no-store" });
      if (!res.ok || cancelled) return;
      const { items } = (await res.json()) as { items: SavedItem[] };
      const wanted = request.name.toLowerCase();
      if (items.some((item) => item.site === request.site && (!wanted || item.login.toLowerCase() === wanted))) setSaved(true);
    })();
    return () => {
      cancelled = true;
    };
  }, [mine, request.site, request.name]);

  async function save() {
    setBusy(true);
    setError(null);
    try {
      const body = login
        ? { site: request.site, login: (values.login ?? "").trim(), password: values.password ?? "" }
        : {
            site: request.site,
            name: request.name,
            fields: request.fields.map((field) => ({ label: field.label, secret: field.secret, value: values[field.name] ?? "" })),
          };
      const res = await fetch("/api/v1/my/vault", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!res.ok) {
        const failure = (await res.json().catch(() => null)) as { error?: string } | null;
        throw new Error(failure?.error ?? `The form was not saved (${res.status}). Try again.`);
      }
      setValues({});
      setSaved(true);
      onSaved(`I saved ${what} for ${request.site}.`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  if (!mine) {
    return <p className="secret-request-note">This chat waits for a secret for {request.site}.</p>;
  }
  if (saved) {
    return (
      <p className="secret-request-note" role="status">
        {login ? "A login" : request.name} for {request.site} is in your vault.
      </p>
    );
  }
  const ready = request.fields.every((field) => (values[field.name] ?? "").trim() !== "");
  return (
    <Card
      as="form"
      padding="compact"
      className="secret-request"
      autoComplete="off"
      onSubmit={(event) => {
        event.preventDefault();
        if (ready && !busy) void save();
      }}
    >
      <p className="secret-request-title">{login ? "Login" : request.name} for {request.site}</p>
      <p className="secret-request-copy">
        These values go to your vault. Your bot types them on {request.site} and never reads them.
      </p>
      {error ? (
        <Alert variant="destructive" className="text-ui-body-sm">
          {error}
        </Alert>
      ) : null}
      {request.fields.map((field) => (
        <Field key={field.name} label={field.label} htmlFor={`${id}-${field.name}`}>
          <Input
            id={`${id}-${field.name}`}
            type={field.secret ? "password" : "text"}
            value={values[field.name] ?? ""}
            maxLength={1000}
            disabled={busy}
            autoComplete={field.secret ? "new-password" : "off"}
            onChange={(event) => setValues((current) => ({ ...current, [field.name]: event.target.value }))}
          />
        </Field>
      ))}
      <div>
        <Button type="submit" disabled={busy || !ready}>
          {busy ? "Saving…" : "Save to vault"}
        </Button>
      </div>
    </Card>
  );
}
