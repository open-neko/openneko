"use client";

import { useEffect, useId, useState } from "react";
import { adminApi } from "@/components/admin/admin-api";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field, Input } from "@/components/ui/field";

type Saved = { allowedDomains: string[] };

function parse(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((part) => part.trim())
    .filter(Boolean);
}

/** The email domains at which a person with no account gets one at the first sign-in. */
export default function AllowedDomainsCard({ className = "settings-card !mt-0 flex flex-col gap-3" }: { className?: string }) {
  const id = useId();
  const [text, setText] = useState("");
  const [saved, setSaved] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void adminApi<Saved>("/api/v1/admin/signin/status").then((result) => {
      if (cancelled) return;
      if (!result.ok) {
        setError(result.error);
        return;
      }
      setSaved(result.body.allowedDomains ?? []);
      setText((result.body.allowedDomains ?? []).join(", "));
    });
    return () => {
      cancelled = true;
    };
  }, []);

  async function save() {
    setBusy(true);
    setError(null);
    const result = await adminApi<Saved>("/api/v1/admin/signin/domains", "POST", { domains: parse(text) });
    setBusy(false);
    if (!result.ok) {
      setError(result.error);
      return;
    }
    setSaved(result.body.allowedDomains);
    setText(result.body.allowedDomains.join(", "));
  }

  const changed = saved !== null && parse(text).join(",").toLowerCase() !== saved.join(",");
  return (
    <Card
      as="form"
      className={className}
      onSubmit={(event) => {
        event.preventDefault();
        if (!busy && changed) void save();
      }}
    >
      <div>
        <h2 className="settings-card-title">Allowed email domains</h2>
        <p className="settings-card-copy">
          Sign-in needs at least one domain. A person who signs in for the first time gets an account only with an
          email at one of these domains. A person whom you add on the Users page can always sign in.
        </p>
      </div>
      {error ? (
        <Alert variant="destructive" role="alert">
          {error}
        </Alert>
      ) : null}
      <Field label="Domains" htmlFor={id} hint="Separate domains with a comma, for example acme.com, acme.co.uk">
        <Input
          id={id}
          value={text}
          disabled={saved === null || busy}
          placeholder="acme.com"
          spellCheck={false}
          autoComplete="off"
          onChange={(event) => setText(event.target.value)}
        />
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" disabled={busy || !changed}>
          {busy ? "Saving…" : "Save domains"}
        </Button>
        {saved !== null && !changed ? (
          <span className="text-ui-caption text-text2" role="status">
            {saved.length === 0 ? "No domain yet. Add one before you turn sign-in on." : `${saved.length} ${saved.length === 1 ? "domain" : "domains"} allowed.`}
          </span>
        ) : null}
      </div>
    </Card>
  );
}
