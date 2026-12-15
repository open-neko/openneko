import { createHmac } from "node:crypto";
import { deriveSigningSecret } from "@neko/secret-crypt";

const SERVE_TOKEN_LABEL = "openneko-serve:v1";
const TOKEN_TTL_SECONDS = 60;

type FilesIdentity = { orgId: string; userId: string };

type FilePassage = { location: string; snippet: string };
type FileTableColumn = { name: string; type: string };
type FileTable = {
  name: string;
  sheet: string;
  raw?: boolean;
  header_row?: number;
  rows: number;
  columns: FileTableColumn[];
};
type FileSearchMatch = {
  path: string;
  score: number;
  passages: FilePassage[];
  tables?: FileTable[];
};
type FileSearchResult = { matches: FileSearchMatch[] };
type FileInfo = { path: string; size: number; modified_at: string };

class FilesServiceError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "FilesServiceError";
  }
}

function serveUrl(): string | null {
  const raw = process.env.OPENNEKO_SERVE_URL?.trim();
  return raw ? raw.replace(/\/+$/, "") : null;
}

export function filesEnabled(): boolean {
  return serveUrl() !== null;
}

function mintServeToken(
  identity: FilesIdentity,
  options: { key?: Buffer; nowMs?: number; ttlSeconds?: number } = {},
): string {
  const key = options.key ?? deriveSigningSecret(SERVE_TOKEN_LABEL);
  const now = Math.floor((options.nowMs ?? Date.now()) / 1000);
  const enc = (v: string) => Buffer.from(v).toString("base64url");
  const head = enc(JSON.stringify({ alg: "HS256", typ: "JWT" }));
  const body = enc(
    JSON.stringify({
      org: identity.orgId,
      sub: identity.userId,
      exp: now + (options.ttlSeconds ?? TOKEN_TTL_SECONDS),
    }),
  );
  const sig = createHmac("sha256", key).update(`${head}.${body}`).digest("base64url");
  return `${head}.${body}.${sig}`;
}

async function request<T>(
  identity: FilesIdentity,
  method: string,
  path: string,
  body?: BodyInit,
  headers: Record<string, string> = {},
): Promise<T> {
  const base = serveUrl();
  if (!base) {
    throw new FilesServiceError("File search is off: OPENNEKO_SERVE_URL is not set.", 503);
  }
  const res = await fetch(`${base}${path}`, {
    method,
    headers: { authorization: `Bearer ${mintServeToken(identity)}`, ...headers },
    ...(body !== undefined ? { body } : {}),
    signal: AbortSignal.timeout(60_000),
  });
  const text = await res.text();
  let parsed: unknown = null;
  try {
    parsed = text ? JSON.parse(text) : null;
  } catch {
    parsed = null;
  }
  if (!res.ok) {
    const message =
      parsed && typeof parsed === "object" && typeof (parsed as { error?: unknown }).error === "string"
        ? (parsed as { error: string }).error
        : `openneko serve answered ${res.status}`;
    throw new FilesServiceError(message, res.status);
  }
  return parsed as T;
}

const json = (v: unknown) => JSON.stringify(v);
const JSON_HEADERS = { "content-type": "application/json" };

export function searchFiles(identity: FilesIdentity, query: string, limit?: number) {
  return request<FileSearchResult>(identity, "POST", "/v1/files/search", json({ query, ...(limit ? { limit } : {}) }), JSON_HEADERS);
}

export function putFile(
  identity: FilesIdentity,
  path: string,
  data: Blob | Uint8Array<ArrayBuffer>,
  contentType?: string,
) {
  return request<FileInfo>(
    identity,
    "PUT",
    `/v1/files/content?path=${encodeURIComponent(path)}`,
    data,
    contentType ? { "content-type": contentType } : {},
  );
}

export function deleteFile(identity: FilesIdentity, path: string) {
  return request<{ deleted: boolean }>(identity, "DELETE", `/v1/files/content?path=${encodeURIComponent(path)}`);
}
