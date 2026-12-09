"use client";

import { useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input, NativeSelect } from "@/components/ui/field";
import { writeConfig, type WriteState } from "./configWrite";
import type { ConfigSource } from "./SourcesPanel";

const UPLOAD = "/api/v1/settings/file-sources";
const SOURCES = "/api/v1/admin/graphjin/sources";

type Backend = "local" | "s3" | "gcs";

export default function FileSourceForm({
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
  const [backend, setBackend] = useState<Backend>("local");
  const [files, setFiles] = useState<File[]>([]);
  const [bucket, setBucket] = useState("");
  const [prefix, setPrefix] = useState("");
  const [region, setRegion] = useState("");
  const [endpoint, setEndpoint] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const existing = sources.find((s) => s.name.toLowerCase() === name.trim().toLowerCase());

  async function upload(): Promise<unknown | null> {
    setUploading(true);
    try {
      const body = new FormData();
      body.append("sourceName", name.trim());
      for (const file of files) body.append("files", file);
      const res = await fetch(UPLOAD, { method: "POST", body });
      const reply = (await res.json().catch(() => null)) as { managedLocalFiles?: unknown; error?: string } | null;
      if (!res.ok || !reply?.managedLocalFiles) {
        setError(reply?.error ?? `HTTP ${res.status}`);
        return null;
      }
      return reply.managedLocalFiles;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return null;
    } finally {
      setUploading(false);
    }
  }

  async function save() {
    setError(null);
    const base = { action: "register_source", kind: "file", name: name.trim(), replace: Boolean(existing), backend };
    let payload: Record<string, unknown>;
    if (backend === "local") {
      const manifest = await upload();
      if (!manifest) return;
      payload = { ...base, localFiles: manifest };
    } else {
      payload = {
        ...base,
        bucket: bucket.trim(),
        prefix: prefix.trim() || undefined,
        region: backend === "s3" ? region.trim() || undefined : undefined,
        endpoint: backend === "s3" ? endpoint.trim() || undefined : undefined,
      };
    }
    if (await writeConfig(SOURCES, payload, onState)) {
      setName("");
      setFiles([]);
      setBucket("");
      setPrefix("");
      setRegion("");
      setEndpoint("");
      if (fileInput.current) fileInput.current.value = "";
      await onSaved();
    }
  }

  const ready = name.trim() && (backend === "local" ? files.length > 0 : bucket.trim());

  return (
    <>
      <h3 className="mb-2 text-ui-body font-medium text-text">{existing ? `Replace the files of ${existing.name}` : "Add files"}</h3>
      <p className="mb-3 mt-0 text-ui-caption text-text2">
        {backend === "local"
          ? "OpenNeko keeps the uploaded files on its server. People who are signed in can read them."
          : "DeepORG reads the bucket with the cloud credentials of the OpenNeko server. People who are signed in can read the files."}
      </p>
      <div className="grid gap-3 md:grid-cols-3">
        <Field label="Source name" htmlFor="file-source-name">
          <Input id="file-source-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="price_lists" spellCheck={false} autoComplete="off" />
        </Field>
        <Field label="Where the files are" htmlFor="file-source-backend">
          <NativeSelect id="file-source-backend" value={backend} onChange={(e) => setBackend(e.target.value as Backend)}>
            <option value="local">Upload to OpenNeko</option>
            <option value="s3">Amazon S3 bucket</option>
            <option value="gcs">Google Cloud Storage bucket</option>
          </NativeSelect>
        </Field>
        {backend === "local" ? (
          <Field label="Files" htmlFor="file-source-files">
            <Input id="file-source-files" ref={fileInput} type="file" multiple onChange={(e) => setFiles(Array.from(e.target.files ?? []))} />
          </Field>
        ) : (
          <>
            <Field label="Bucket" htmlFor="file-source-bucket">
              <Input id="file-source-bucket" value={bucket} onChange={(e) => setBucket(e.target.value)} spellCheck={false} autoComplete="off" />
            </Field>
            <Field label="Folder in the bucket" htmlFor="file-source-prefix">
              <Input id="file-source-prefix" value={prefix} onChange={(e) => setPrefix(e.target.value)} placeholder="reports/2026" spellCheck={false} autoComplete="off" />
            </Field>
            {backend === "s3" ? (
              <>
                <Field label="Region" htmlFor="file-source-region">
                  <Input id="file-source-region" value={region} onChange={(e) => setRegion(e.target.value)} placeholder="us-east-1" spellCheck={false} autoComplete="off" />
                </Field>
                <Field label="Endpoint, for an S3-compatible store" htmlFor="file-source-endpoint">
                  <Input id="file-source-endpoint" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} placeholder="https://s3.example.com" spellCheck={false} autoComplete="off" />
                </Field>
              </>
            ) : null}
          </>
        )}
      </div>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button variant="primary" disabled={!ready || uploading || busy} onClick={() => void save()}>
          {uploading ? "Uploading" : busy ? "Saving" : existing ? "Replace the source" : "Add the source"}
        </Button>
      </div>
      {error ? <p className="mt-3 text-ui-body-sm text-danger">{error}</p> : null}
    </>
  );
}
