"use client";

import { useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./configWrite";
import type { ConfigSource } from "./SourcesPanel";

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

export default function ApiSourceForm({
  sources,
  onState,
  busy,
  onSaved,
}: {
  sources: ConfigSource[];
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
      { action: "register_source", kind: "api", name: name.trim(), replace: Boolean(existing), specAssetId: spec.id },
      onState,
    );
    if (ok) {
      setName("");
      setUrl("");
      setBaseUrl("");
      setFile(null);
      setAsset(null);
      if (fileInput.current) fileInput.current.value = "";
      await onSaved();
    }
  }

  const ready = name.trim() && (file || url.trim());

  return (
    <>
      <h3 className="mb-2 text-ui-body font-medium text-text">{existing ? `Replace the API document of ${existing.name}` : "Add an API"}</h3>
      <p className="mb-3 mt-0 text-ui-caption text-text2">
        OpenNeko reads an API from its OpenAPI document. People who are signed in can call the read operations. The operations that change data stay blocked.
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
      </div>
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
