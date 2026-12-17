"use client";

import { useCallback, useEffect, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, Input, NativeSelect } from "@/components/ui/field";
import ApiOperationsPanel from "./ApiOperationsPanel";
import ApiSourceForm from "./ApiSourceForm";
import FileSourceForm from "./FileSourceForm";
import { SOURCE_TYPES, sourceType } from "./sourceTypes";
import { writeConfig, type WriteState } from "./configWrite";
import { WriteStatus } from "./WriteStatus";
import TableAccessPanel from "./TableAccessPanel";
import { confirmDialog } from "@/components/ConfirmModal";
import { Card } from "@/components/ui/card";

export type ConfigSource = {
  name: string;
  kind: string;
  type?: string;
  host?: string;
  port?: number | string;
  dbname?: string;
  user?: string;
  readOnly: boolean;
  isDefault: boolean;
  read?: string;
  write?: string;
  pack?: string;
};

export type SecretChoice = {
  name: string;
  host?: string | null;
  port?: number | null;
  dbname?: string | null;
  login?: string | null;
};

type Finding = { step: string; status: string; message: string };

const SOURCES = "/api/v1/admin/graphjin/sources";
const empty = {
  name: "",
  type: "postgres",
  host: "",
  port: "",
  dbname: "",
  user: "",
  secretRef: "",
  schema: "",
  warehouse: "",
  role: "",
  auth: "password",
  passphraseRef: "",
  enableTls: false,
  encrypt: true,
  trustServerCertificate: false,
};
type Form = typeof empty;
type Kind = "database" | "api" | "file";

type SourceList = { ok: true; sources: ConfigSource[] } | { ok: false; error: string };

async function readSources(): Promise<SourceList> {
  try {
    const res = await fetch(SOURCES);
    const body = (await res.json().catch(() => null)) as { sources?: ConfigSource[]; error?: string } | null;
    return res.ok ? { ok: true, sources: body?.sources ?? [] } : { ok: false, error: body?.error ?? `HTTP ${res.status}` };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : String(e) };
  }
}

function place(source: ConfigSource): string {
  if (source.kind !== "database") return source.kind === "api" ? "API source" : "File source";
  const host = source.host ? `${source.host}${source.port ? `:${source.port}` : ""}` : "";
  return [sourceType(source.type).label, host, source.dbname].filter(Boolean).join(" · ");
}

export default function SourcesPanel({ secrets, onChanged }: { secrets: SecretChoice[]; onChanged?: () => void }) {
  const [sources, setSources] = useState<ConfigSource[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [form, setForm] = useState(empty);
  const [state, setState] = useState<WriteState>({ kind: "idle" });
  const [findings, setFindings] = useState<Finding[] | null>(null);
  const [testing, setTesting] = useState(false);
  const [openTables, setOpenTables] = useState<string | null>(null);
  const [openOperations, setOpenOperations] = useState<string | null>(null);
  const [kind, setKind] = useState<Kind>("database");
  const type = sourceType(form.type);
  const busy = state.kind === "saving";
  const existing = sources.find((s) => s.name.toLowerCase() === form.name.trim().toLowerCase());

  function set<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((prev) => ({ ...prev, [key]: value }));
    setFindings(null);
  }

  function pickType(value: string) {
    const next = sourceType(value);
    setForm((prev) => ({ ...empty, name: prev.name, type: value, user: next.fixedLogin ?? "" }));
    setFindings(null);
  }

  function pickSecret(name: string) {
    const secret = secrets.find((s) => s.name === name);
    setForm((prev) => ({
      ...prev,
      secretRef: name,
      host: secret?.host ?? prev.host,
      port: secret?.port ? String(secret.port) : prev.port,
      dbname: secret?.dbname ?? prev.dbname,
      user: secret?.login ?? prev.user,
    }));
    setFindings(null);
  }

  function answers() {
    const keyPair = type.keyPair === true && form.auth === "key_pair";
    return {
      type: form.type,
      host: form.host.trim(),
      port: form.port.trim() ? Number(form.port) : undefined,
      dbname: form.dbname.trim(),
      user: type.fixedLogin ?? form.user.trim(),
      secretRef: form.secretRef,
      schema: type.schema ? form.schema.trim() || undefined : undefined,
      warehouse: type.warehouse ? form.warehouse.trim() || undefined : undefined,
      role: type.role ? form.role.trim() || undefined : undefined,
      auth: type.keyPair ? form.auth : undefined,
      passphraseRef: keyPair && form.passphraseRef ? form.passphraseRef : undefined,
      enableTls: type.tls ? form.enableTls : undefined,
      encrypt: type.mssql ? form.encrypt : undefined,
      trustServerCertificate: type.mssql ? form.trustServerCertificate : undefined,
    };
  }

  const show = useCallback((result: SourceList) => {
    if (result.ok) setSources(result.sources);
    setLoadError(result.ok ? null : result.error);
    setLoading(false);
  }, []);

  useEffect(() => {
    let live = true;
    void readSources().then((result) => {
      if (live) show(result);
    });
    return () => {
      live = false;
    };
  }, [show]);

  async function refresh() {
    show(await readSources());
    onChanged?.();
  }

  async function test() {
    setTesting(true);
    setFindings(null);
    try {
      const res = await fetch("/api/v1/settings/source-check", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(answers()),
      });
      const body = (await res.json().catch(() => null)) as { check?: { findings?: Finding[] }; error?: string } | null;
      setFindings(
        res.ok ? (body?.check?.findings ?? []) : [{ step: "check", status: "fail", message: body?.error ?? `HTTP ${res.status}` }],
      );
    } finally {
      setTesting(false);
    }
  }

  async function save() {
    const ok = await writeConfig(
      SOURCES,
      { action: "register_source", kind: "database", name: form.name.trim(), replace: Boolean(existing), ...answers() },
      setState,
    );
    if (ok) {
      setForm(empty);
      setFindings(null);
      await refresh();
    }
  }

  async function remove(source: ConfigSource) {
    const files = source.kind === "file" ? " OpenNeko also deletes the files uploaded for it." : "";
    const ok = await confirmDialog({
      title: `Remove the source ${source.name}?`,
      description: `People and workflows can no longer read it.${files}`,
      confirmLabel: "Remove source",
      destructive: true,
    });
    if (!ok) return;
    if (await writeConfig(SOURCES, { action: "remove_source", name: source.name }, setState)) await refresh();
  }

  const ready =
    form.name.trim() &&
    form.host.trim() &&
    form.dbname.trim() &&
    (type.fixedLogin || form.user.trim()) &&
    form.secretRef &&
    (type.schema !== "required" || form.schema.trim()) &&
    (!type.warehouse?.required || form.warehouse.trim());
  const keyPair = type.keyPair === true && form.auth === "key_pair";
  const secretPrompt = keyPair ? "Select a saved private key" : (type.secretLabel ?? "Select a saved password");

  return (
    <Card as="section" className="settings-card" aria-labelledby="sources-title">
      <div className="settings-card-head">
        <div>
          <h2 id="sources-title" className="settings-card-title">
            Data sources
          </h2>
          <p className="settings-card-copy">
            The databases, APIs and files that OpenNeko reads. OpenNeko reads a database source and does not write to it.
          </p>
        </div>
      </div>

      {loadError ? (
        <p className="m-0 text-ui-body-sm text-danger">OpenNeko could not read the sources: {loadError}</p>
      ) : loading ? (
        <p className="m-0 text-ui-body-sm text-text2">Reading the sources.</p>
      ) : sources.length === 0 ? (
        <p className="m-0 text-ui-body-sm text-text2">No source yet. Add one below.</p>
      ) : (
        <ul className="m-0 flex list-none flex-col gap-2 p-0">
          {sources.map((source) => (
            <li key={source.name} className="rounded-lg border border-border bg-bg px-3 py-2">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="break-all font-mono text-ui-body-sm text-text">{source.name}</span>
                    {source.kind === "database" && source.readOnly ? <Badge>Read-only</Badge> : null}
                    {source.pack ? <Badge variant="outline">Pack {source.pack}</Badge> : null}
                  </div>
                  <div className="break-all text-ui-caption text-text2">{place(source)}</div>
                </div>
                {source.kind === "database" ? (
                  <Button
                    size="sm"
                    aria-expanded={openTables === source.name}
                    onClick={() => setOpenTables(openTables === source.name ? null : source.name)}
                  >
                    Table access
                  </Button>
                ) : null}
                {source.kind === "api" ? (
                  <Button
                    size="sm"
                    aria-expanded={openOperations === source.name}
                    onClick={() => setOpenOperations(openOperations === source.name ? null : source.name)}
                  >
                    Operations
                  </Button>
                ) : null}
                {source.pack ? null : (
                  <Button size="sm" variant="danger" disabled={busy} onClick={() => void remove(source)}>
                    Remove
                  </Button>
                )}
              </div>
              {openTables === source.name ? <TableAccessPanel source={source.name} onState={setState} disabled={busy} /> : null}
              {openOperations === source.name ? (
                <ApiOperationsPanel source={source.name} onState={setState} disabled={busy || Boolean(source.pack)} />
              ) : null}
            </li>
          ))}
        </ul>
      )}

      <div className="mb-3 mt-5 flex flex-wrap items-center gap-2" role="group" aria-label="Kind of source">
        {(["database", "api", "file"] as Kind[]).map((k) => (
          <Button key={k} size="sm" variant={kind === k ? "primary" : "secondary"} aria-pressed={kind === k} onClick={() => setKind(k)}>
            {k === "database" ? "Database" : k === "api" ? "API" : "Files"}
          </Button>
        ))}
      </div>

      {kind === "api" ? <ApiSourceForm sources={sources} secrets={secrets} onState={setState} busy={busy} onSaved={refresh} /> : null}
      {kind === "file" ? <FileSourceForm sources={sources} onState={setState} busy={busy} onSaved={refresh} /> : null}
      {kind === "database" ? (
        <>
          <h3 className="mb-2 text-ui-body font-medium text-text">
            {existing ? `Replace the connection of ${existing.name}` : "Add a database"}
          </h3>
          <div className="grid gap-3 md:grid-cols-3">
            <Field label="Source name" htmlFor="source-name">
              <Input id="source-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="warehouse" spellCheck={false} autoComplete="off" />
            </Field>
            <Field label="Database type" htmlFor="source-type">
              <NativeSelect id="source-type" value={form.type} onChange={(e) => pickType(e.target.value)}>
                {SOURCE_TYPES.map((t) => (
                  <option key={t.value} value={t.value}>
                    {t.label}
                  </option>
                ))}
              </NativeSelect>
            </Field>
            {type.keyPair ? (
              <Field label="Sign-in" htmlFor="source-auth">
                <NativeSelect id="source-auth" value={form.auth} onChange={(e) => setForm((prev) => ({ ...prev, auth: e.target.value, secretRef: "", passphraseRef: "" }))}>
                  <option value="password">Password</option>
                  <option value="key_pair">Key pair</option>
                </NativeSelect>
              </Field>
            ) : null}
            <Field label="Connection secret" htmlFor="source-secret">
              <NativeSelect id="source-secret" value={form.secretRef} onChange={(e) => pickSecret(e.target.value)}>
                <option value="">{secretPrompt}</option>
                {secrets.map((secret) => (
                  <option key={secret.name} value={secret.name}>
                    {secret.name}
                  </option>
                ))}
              </NativeSelect>
            </Field>
            {keyPair ? (
              <Field label="Key passphrase" htmlFor="source-passphrase">
                <NativeSelect id="source-passphrase" value={form.passphraseRef} onChange={(e) => set("passphraseRef", e.target.value)}>
                  <option value="">The key has no passphrase</option>
                  {secrets
                    .filter((secret) => secret.name !== form.secretRef)
                    .map((secret) => (
                      <option key={secret.name} value={secret.name}>
                        {secret.name}
                      </option>
                    ))}
                </NativeSelect>
              </Field>
            ) : null}
            <Field label={type.hostLabel ?? "Host"} htmlFor="source-host">
              <Input id="source-host" value={form.host} onChange={(e) => set("host", e.target.value)} placeholder={type.host} spellCheck={false} autoComplete="off" />
            </Field>
            <Field label="Port" htmlFor="source-port">
              <Input id="source-port" inputMode="numeric" value={form.port} onChange={(e) => set("port", e.target.value)} placeholder={type.port} />
            </Field>
            <Field label={type.databaseLabel ?? "Database"} htmlFor="source-dbname">
              <Input id="source-dbname" value={form.dbname} onChange={(e) => set("dbname", e.target.value)} spellCheck={false} autoComplete="off" />
            </Field>
            {type.fixedLogin ? null : (
              <Field label={type.loginLabel ?? "Login"} htmlFor="source-user">
                <Input id="source-user" value={form.user} onChange={(e) => set("user", e.target.value)} placeholder="A read-only database user" spellCheck={false} autoComplete="off" />
              </Field>
            )}
            {type.schema ? (
              <Field label="Schema" htmlFor="source-schema">
                <Input id="source-schema" value={form.schema} onChange={(e) => set("schema", e.target.value)} spellCheck={false} autoComplete="off" />
              </Field>
            ) : null}
            {type.warehouse ? (
              <Field label={type.warehouse.label} htmlFor="source-warehouse">
                <Input id="source-warehouse" value={form.warehouse} onChange={(e) => set("warehouse", e.target.value)} spellCheck={false} autoComplete="off" />
              </Field>
            ) : null}
            {type.role ? (
              <Field label="Role" htmlFor="source-role">
                <Input id="source-role" value={form.role} onChange={(e) => set("role", e.target.value)} spellCheck={false} autoComplete="off" />
              </Field>
            ) : null}
            {type.tls ? (
              <div className="flex items-end">
                <Checkbox label="Connect with TLS" checked={form.enableTls} onCheckedChange={(checked) => set("enableTls", checked === true)} />
              </div>
            ) : null}
            {type.mssql ? (
              <>
                <div className="flex items-end">
                  <Checkbox label="Encrypt the connection" checked={form.encrypt} onCheckedChange={(checked) => set("encrypt", checked === true)} />
                </div>
                <div className="flex items-end">
                  <Checkbox
                    label="Trust a server certificate that does not verify"
                    checked={form.trustServerCertificate}
                    onCheckedChange={(checked) => set("trustServerCertificate", checked === true)}
                  />
                </div>
              </>
            ) : null}
          </div>
          <p className="mt-2 text-ui-caption text-text2">
            {secrets.length === 0
              ? "Save the secret under Connection secrets first, with this host, port, database and login."
              : keyPair
                ? "Save the private key file as a connection secret, with this account host, port 443, database and login."
                : type.fixedLogin
                  ? `Save the access token as a connection secret, with this host, port ${type.port}, catalog and the login ${type.fixedLogin}.`
                  : "The secret goes only to the host, port, database and login saved with it."}
          </p>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <Button disabled={!ready || testing || busy} onClick={() => void test()}>
              {testing ? "Testing" : "Test the connection"}
            </Button>
            <Button variant="primary" disabled={!ready || busy} onClick={() => void save()}>
              {busy ? "Saving" : existing ? "Replace the source" : "Add the source"}
            </Button>
          </div>
          {findings ? (
            <ul className="mt-3 flex list-none flex-col gap-1 p-0 text-ui-body-sm">
              {findings.map((finding, i) => (
                <li key={`${finding.step}-${i}`} className={finding.status === "fail" ? "text-danger" : "text-text2"}>
                  {finding.message}
                </li>
              ))}
            </ul>
          ) : null}
        </>
      ) : null}
      <div className="mt-3">
        <WriteStatus state={state} />
      </div>
    </Card>
  );
}
