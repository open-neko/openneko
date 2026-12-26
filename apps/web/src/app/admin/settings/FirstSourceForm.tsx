"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input, NativeSelect } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./graphjin/configWrite";
import { SOURCE_TYPES, sourceType } from "./graphjin/sourceTypes";
import { WriteStatus } from "./graphjin/WriteStatus";

const blank = { type: "postgres", name: "main", host: "", port: "", dbname: "", user: "", password: "", schema: "", warehouse: "", role: "" };

type Props = {
  onAdded: (name: string, label: string) => void;
  /** The kind and the name that the form starts with. */
  initialType?: string;
  initialName?: string;
  /** Test the connection before the source is added, and stop on a failure. */
  check?: boolean;
  /** The chat of the bot that showed this form. The server tells that bot the result. */
  chatThread?: string;
  onReported?: () => void;
};

/** Adds a database in one step: it saves the password, then the source. */
export default function FirstSourceForm({ onAdded, initialType, initialName, check = false, chatThread, onReported }: Props) {
  const chat = chatThread ? `?chat=${encodeURIComponent(chatThread)}` : "";
  const [form, setForm] = useState(() => ({
    ...blank,
    type: SOURCE_TYPES.some((t) => t.value === initialType) ? (initialType as string) : blank.type,
    name: initialName?.trim() || blank.name,
  }));
  const [state, setState] = useState<WriteState>({ kind: "idle" });
  const type = sourceType(form.type);
  const busy = state.kind === "saving";
  const set = (key: keyof typeof blank, value: string) => setForm((prev) => ({ ...prev, [key]: value }));
  const login = type.fixedLogin ?? form.user.trim();
  const ready =
    form.name.trim() &&
    form.host.trim() &&
    form.dbname.trim() &&
    login &&
    form.password &&
    (type.schema !== "required" || form.schema.trim()) &&
    (!type.warehouse?.required || form.warehouse.trim());

  async function add() {
    setState({ kind: "saving" });
    const name = form.name.trim();
    const secretRef = `${name}-password`;
    const port = form.port.trim() || type.port;
    try {
      const res = await fetch("/api/v1/settings/source-secrets", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: secretRef,
          value: form.password,
          description: `Sign-in of the source ${name}`,
          host: form.host.trim(),
          port,
          dbname: form.dbname.trim(),
          user: login,
          allowUnverifiedTls: false,
        }),
      });
      if (!res.ok) {
        const body = (await res.json().catch(() => null)) as { error?: string } | null;
        throw new Error(body?.error ?? `HTTP ${res.status}`);
      }
    } catch (e) {
      setState({ kind: "failed", message: e instanceof Error ? e.message : String(e), restored: false });
      return;
    }
    const answers = {
      type: form.type,
      host: form.host.trim(),
      port: Number(port),
      dbname: form.dbname.trim(),
      user: login,
      secretRef,
      schema: type.schema ? form.schema.trim() || undefined : undefined,
      warehouse: type.warehouse ? form.warehouse.trim() || undefined : undefined,
      role: type.role ? form.role.trim() || undefined : undefined,
      auth: type.keyPair ? "password" : undefined,
      encrypt: type.mssql ? true : undefined,
    };
    if (check) {
      try {
        const res = await fetch("/api/v1/settings/source-check" + chat, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ ...answers, name }),
        });
        const body = (await res.json().catch(() => null)) as {
          check?: { findings?: Array<{ status: string; message: string }> };
          error?: string;
        } | null;
        const failed = res.ok
          ? (body?.check?.findings ?? []).filter((finding) => finding.status === "fail").map((finding) => finding.message)
          : [body?.error ?? `HTTP ${res.status}`];
        if (failed.length > 0) {
          setState({ kind: "failed", message: failed.join(" "), restored: false });
          onReported?.();
          return;
        }
      } catch (e) {
        setState({ kind: "failed", message: e instanceof Error ? e.message : String(e), restored: false });
        return;
      }
    }
    const ok = await writeConfig(
      "/api/v1/admin/graphjin/sources" + chat,
      { action: "register_source", kind: "database", name, ...answers },
      setState,
    );
    onReported?.();
    if (ok) {
      setForm(blank);
      onAdded(name, type.label);
    }
  }

  return (
    <div className="grid gap-3">
      <div className="grid gap-3 md:grid-cols-2">
        <Field label="Database type" htmlFor="first-source-type">
          <NativeSelect
            id="first-source-type"
            value={form.type}
            onChange={(e) => setForm({ ...blank, name: form.name, type: e.target.value })}
          >
            {SOURCE_TYPES.map((t) => (
              <option key={t.value} value={t.value}>
                {t.label}
              </option>
            ))}
          </NativeSelect>
        </Field>
        <Field label="Name for this source" htmlFor="first-source-name">
          <Input id="first-source-name" value={form.name} onChange={(e) => set("name", e.target.value)} spellCheck={false} autoComplete="off" />
        </Field>
        <Field label={type.hostLabel ?? "Host"} htmlFor="first-source-host">
          <Input id="first-source-host" value={form.host} placeholder={type.host} onChange={(e) => set("host", e.target.value)} spellCheck={false} autoComplete="off" />
        </Field>
        <Field label="Port" htmlFor="first-source-port">
          <Input id="first-source-port" value={form.port} placeholder={type.port} inputMode="numeric" onChange={(e) => set("port", e.target.value)} />
        </Field>
        <Field label={type.databaseLabel ?? "Database"} htmlFor="first-source-db">
          <Input id="first-source-db" value={form.dbname} onChange={(e) => set("dbname", e.target.value)} spellCheck={false} autoComplete="off" />
        </Field>
        {type.schema ? (
          <Field label={type.schema === "required" ? "Schema" : "Schema (optional)"} htmlFor="first-source-schema">
            <Input id="first-source-schema" value={form.schema} onChange={(e) => set("schema", e.target.value)} spellCheck={false} autoComplete="off" />
          </Field>
        ) : null}
        {type.warehouse ? (
          <Field label={type.warehouse.required ? type.warehouse.label : `${type.warehouse.label} (optional)`} htmlFor="first-source-warehouse">
            <Input id="first-source-warehouse" value={form.warehouse} onChange={(e) => set("warehouse", e.target.value)} spellCheck={false} autoComplete="off" />
          </Field>
        ) : null}
        {type.role ? (
          <Field label="Role (optional)" htmlFor="first-source-role">
            <Input id="first-source-role" value={form.role} onChange={(e) => set("role", e.target.value)} spellCheck={false} autoComplete="off" />
          </Field>
        ) : null}
        {type.fixedLogin ? null : (
          <Field label={type.loginLabel ?? "Login"} htmlFor="first-source-user" hint="Use a login that can only read.">
            <Input id="first-source-user" value={form.user} onChange={(e) => set("user", e.target.value)} spellCheck={false} autoComplete="off" />
          </Field>
        )}
        <Field label={type.fixedLogin ? "Access token" : "Password"} htmlFor="first-source-password" hint="OpenNeko stores it encrypted.">
          <Input id="first-source-password" type="password" value={form.password} onChange={(e) => set("password", e.target.value)} autoComplete="off" />
        </Field>
      </div>
      <WriteStatus state={state} />
      <div>
        <Button variant="primary" onClick={() => void add()} disabled={busy || !ready}>
          {busy ? "Adding…" : "Add the database"}
        </Button>
      </div>
    </div>
  );
}
