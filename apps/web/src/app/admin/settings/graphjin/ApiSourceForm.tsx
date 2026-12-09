"use client";

import { useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input, NativeSelect } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./configWrite";
import type { ConfigSource, SecretChoice } from "./SourcesPanel";

const SPECS = "/api/v1/settings/openapi-specs";
const SOURCES = "/api/v1/admin/graphjin/sources";

type SpecAsset = {
  id: string;
  title?: string | null;
  version?: string | null;
  baseUrl?: string | null;
  operationCount?: number;
  readOperationCount?: number;
  mutatingOperationCount?: number;
  warnings?: string[];
};

type Scheme = "none" | "bearer" | "basic" | "api_key";

const schemes: Record<Scheme, string> = {
  none: "No sign-in",
  bearer: "Bearer token",
  basic: "User name and password",
  api_key: "API key",
};

// A saved secret for an API has the database "api". Its login is the user
// name, the name of the key, or "token".
const API_DATABASE = "api";

export default function ApiSourceForm({
  sources,
  secrets,
  onState,
  busy,
  onSaved,
}: {
  sources: ConfigSource[];
  secrets: SecretChoice[];
  onState: (state: WriteState) => void;
  busy: boolean;
  onSaved: () => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [asset, setAsset] = useState<SpecAsset | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [reading, setReading] = useState(false);
  const [scheme, setScheme] = useState<Scheme>("none");
  const [secretRef, setSecretRef] = useState("");
  const [user, setUser] = useState("");
  const [keyName, setKeyName] = useState("");
  const [keyIn, setKeyIn] = useState("header");
  const apiSecrets = secrets.filter((secret) => secret.dbname === API_DATABASE);

  function pickSecret(value: string) {
    setSecretRef(value);
    const login = apiSecrets.find((secret) => secret.name === value)?.login ?? "";
    if (scheme === "basic") setUser(login);
    if (scheme === "api_key") setKeyName(login);
  }
  const fileInput = useRef<HTMLInputElement>(null);
  const existing = sources.find((s) => s.name.toLowerCase() === name.trim().toLowerCase());

  function changed() {
    setAsset(null);
    setError(null);
  }

  async function readSpec(): Promise<SpecAsset | null> {
    setReading(true);
    setError(null);
    try {
      let res: Response;
      if (file) {
        const body = new FormData();
        body.append("file", file);
        if (baseUrl.trim()) body.append("baseUrl", baseUrl.trim());
        res = await fetch(SPECS, { method: "POST", body });
      } else {
        res = await fetch(SPECS, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ url: url.trim(), baseUrl: baseUrl.trim() || undefined }),
        });
      }
      const reply = (await res.json().catch(() => null)) as { asset?: SpecAsset; error?: string } | null;
      if (!res.ok || !reply?.asset) {
        setError(reply?.error ?? `HTTP ${res.status}`);
        return null;
      }
      setAsset(reply.asset);
      return reply.asset;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return null;
    } finally {
      setReading(false);
    }
  }

  async function save() {
    const spec = asset ?? (await readSpec());
    if (!spec) return;
    const ok = await writeConfig(
      SOURCES,
      {
        action: "register_source",
        kind: "api",
        name: name.trim(),
        replace: Boolean(existing),
        specAssetId: spec.id,
        authScheme: scheme,
        secretRef: scheme === "none" ? undefined : secretRef,
        user: scheme === "basic" ? user.trim() : undefined,
        keyName: scheme === "api_key" ? keyName.trim() : undefined,
        keyIn: scheme === "api_key" ? keyIn : undefined,
      },
      onState,
    );
    if (ok) {
      setName("");
      setUrl("");
      setBaseUrl("");
      setFile(null);
      setAsset(null);
      setScheme("none");
      setSecretRef("");
      setUser("");
      setKeyName("");
      if (fileInput.current) fileInput.current.value = "";
      await onSaved();
    }
  }

  const signIn =
    scheme === "none" || (secretRef && (scheme !== "basic" || user.trim()) && (scheme !== "api_key" || keyName.trim()));
  const ready = name.trim() && (file || url.trim()) && signIn;

  return (
    <>
      <h3 className="mb-2 text-ui-body font-medium text-text">{existing ? `Replace the API document of ${existing.name}` : "Add an API"}</h3>
      <p className="mb-3 mt-0 text-ui-caption text-text2">
        OpenNeko reads an API from its OpenAPI document. People who are signed in can call the read operations. The operations that change data stay
        blocked until you allow them under Operations.
      </p>
      <div className="grid gap-3 md:grid-cols-3">
        <Field label="Source name" htmlFor="api-source-name">
          <Input id="api-source-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="billing_api" spellCheck={false} autoComplete="off" />
        </Field>
        <Field label="OpenAPI file" htmlFor="api-source-file">
          <Input
            id="api-source-file"
            ref={fileInput}
            type="file"
            accept=".yaml,.yml,.json"
            onChange={(e) => {
              setFile(e.target.files?.[0] ?? null);
              changed();
            }}
          />
        </Field>
        <Field label="Or the URL of the document" htmlFor="api-source-url">
          <Input
            id="api-source-url"
            value={url}
            disabled={Boolean(file)}
            onChange={(e) => {
              setUrl(e.target.value);
              changed();
            }}
            placeholder="https://api.example.com/openapi.json"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <Field label="Base URL of the API" htmlFor="api-source-base">
          <Input
            id="api-source-base"
            value={baseUrl}
            onChange={(e) => {
              setBaseUrl(e.target.value);
              changed();
            }}
            placeholder="The document's own server, when empty"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <Field label="Sign-in to the API" htmlFor="api-source-scheme">
          <NativeSelect
            id="api-source-scheme"
            value={scheme}
            onChange={(e) => {
              setScheme(e.target.value as Scheme);
              setSecretRef("");
            }}
          >
            {(Object.keys(schemes) as Scheme[]).map((value) => (
              <option key={value} value={value}>
                {schemes[value]}
              </option>
            ))}
          </NativeSelect>
        </Field>
        {scheme === "none" ? null : (
          <Field label={scheme === "basic" ? "Password" : scheme === "bearer" ? "Token" : "Key"} htmlFor="api-source-secret">
            <NativeSelect id="api-source-secret" value={secretRef} onChange={(e) => pickSecret(e.target.value)}>
              <option value="">Select a saved secret</option>
              {apiSecrets.map((secret) => (
                <option key={secret.name} value={secret.name}>
                  {secret.name}
                </option>
              ))}
            </NativeSelect>
          </Field>
        )}
        {scheme === "basic" ? (
          <Field label="User name" htmlFor="api-source-user">
            <Input id="api-source-user" value={user} onChange={(e) => setUser(e.target.value)} spellCheck={false} autoComplete="off" />
          </Field>
        ) : null}
        {scheme === "api_key" ? (
          <>
            <Field label="Name of the key" htmlFor="api-source-key-name">
              <Input id="api-source-key-name" value={keyName} onChange={(e) => setKeyName(e.target.value)} placeholder="X-API-Key" spellCheck={false} autoComplete="off" />
            </Field>
            <Field label="OpenNeko sends the key in" htmlFor="api-source-key-in">
              <NativeSelect id="api-source-key-in" value={keyIn} onChange={(e) => setKeyIn(e.target.value)}>
                <option value="header">A header</option>
                <option value="query">The query string</option>
              </NativeSelect>
            </Field>
          </>
        ) : null}
      </div>
      {scheme === "none" ? null : (
        <p className="mt-2 text-ui-caption text-text2">
          Save the secret under Connection secrets with the host and port of the API, the database {API_DATABASE}, and the login{" "}
          {scheme === "basic" ? "that is the user name" : scheme === "api_key" ? "that is the name of the key" : "token"}. The secret goes only to that
          host.
        </p>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button disabled={!ready || reading || busy} onClick={() => void readSpec()}>
          {reading ? "Reading" : "Read the document"}
        </Button>
        <Button variant="primary" disabled={!ready || reading || busy} onClick={() => void save()}>
          {busy ? "Saving" : existing ? "Replace the source" : "Add the source"}
        </Button>
      </div>
      {error ? <p className="mt-3 text-ui-body-sm text-danger">{error}</p> : null}
      {asset ? (
        <ul className="mt-3 flex list-none flex-col gap-1 p-0 text-ui-body-sm text-text2">
          <li>
            {asset.title ?? "The document"}
            {asset.version ? `, version ${asset.version}` : ""}: {asset.operationCount ?? 0} operations, {asset.readOperationCount ?? 0} read,{" "}
            {asset.mutatingOperationCount ?? 0} that change data.
          </li>
          {asset.baseUrl ? <li>OpenNeko calls {asset.baseUrl}.</li> : null}
          {(asset.warnings ?? []).map((warning) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      ) : null}
    </>
  );
}
