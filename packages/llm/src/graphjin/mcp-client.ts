import { traceContextHeaders } from "@neko/telemetry";
import { packUserConnectionHeaders } from "./pack-user-connections";
import {
  CallToolResultSchema,
  type CallToolResult
} from "@modelcontextprotocol/sdk/types.js";

type JsonRpcResponse = {
  jsonrpc?: string;
  id?: string | number | null;
  result?: unknown;
  error?: { code?: number; message?: string; data?: unknown };
};

type GraphjinMcpRequestOptions = {
  baseUrl: string;
  headers?: Record<string, string>;
  signal?: AbortSignal;
};

let requestSequence = 0;

/** DeepORG 3.20's stateless MCP era; avoids the legacy session/init path. */
const GRAPHJIN_MCP_PROTOCOL_VERSION = "2026-07-28" as const;
const GRAPHJIN_MCP_CLIENT_VERSION = "1.0.0" as const;

function modernRequestMeta(): Record<string, unknown> {
  return {
    "io.modelcontextprotocol/protocolVersion": GRAPHJIN_MCP_PROTOCOL_VERSION,
    "io.modelcontextprotocol/clientCapabilities": {},
    "io.modelcontextprotocol/clientInfo": {
      name: "openneko",
      version: GRAPHJIN_MCP_CLIENT_VERSION,
    },
  };
}

function parseEventStream(text: string): JsonRpcResponse | null {
  const responses: JsonRpcResponse[] = [];
  for (const event of text.split(/\r?\n\r?\n/)) {
    const data = event
      .split(/\r?\n/)
      .filter((line) => line.startsWith("data:"))
      .map((line) => line.slice("data:".length).trimStart())
      .join("\n")
      .trim();
    if (!data) continue;
    try {
      responses.push(JSON.parse(data) as JsonRpcResponse);
    } catch {
      // Ignore keepalive/non-JSON events and use the protocol response below.
    }
  }
  for (let index = responses.length - 1; index >= 0; index -= 1) {
    const response = responses[index]!;
    if ("result" in response || "error" in response) return response;
  }
  return null;
}

function parseResponseBody(text: string, contentType: string): JsonRpcResponse {
  let parsed: JsonRpcResponse | null = null;
  if (contentType.includes("text/event-stream")) {
    parsed = parseEventStream(text);
  } else {
    try {
      parsed = JSON.parse(text) as JsonRpcResponse;
    } catch {
      parsed = parseEventStream(text);
    }
  }
  if (!parsed || typeof parsed !== "object") {
    throw new Error("DeepORG MCP returned an invalid JSON-RPC response");
  }
  return parsed;
}

async function graphjinMcpRequest(
  opts: GraphjinMcpRequestOptions,
  method: "tools/list" | "tools/call",
  params: Record<string, unknown>,
): Promise<unknown> {
  const id = ++requestSequence;
  const response = await fetch(opts.baseUrl, {
    method: "POST",
    headers: await packUserConnectionHeaders(opts.baseUrl, {
      accept: "application/json, text/event-stream",
      "content-type": "application/json",
      "MCP-Protocol-Version": GRAPHJIN_MCP_PROTOCOL_VERSION,
      "Mcp-Method": method,
      ...(method === "tools/call" && typeof params.name === "string"
        ? { "Mcp-Name": params.name }
        : {}),
      ...traceContextHeaders(),
      ...(opts.headers ?? {}),
    }),
    redirect: "error",
    cache: "no-store",
    body: JSON.stringify({
      jsonrpc: "2.0",
      id,
      method,
      params: { ...params, _meta: modernRequestMeta() },
    }),
    signal: opts.signal,
  });
  const text = await response.text();
  if (!response.ok) {
    throw new Error(
      `DeepORG MCP ${method} failed: ${response.status} ${text.slice(0, 1_000)}`.trim(),
    );
  }
  const body = parseResponseBody(
    text,
    response.headers.get("content-type") ?? "",
  );
  if (body.error) {
    const detail = body.error.data === undefined
      ? ""
      : ` ${JSON.stringify(body.error.data).slice(0, 1_000)}`;
    throw new Error(
      `DeepORG MCP ${method} error ${body.error.code ?? "unknown"}: ${body.error.message ?? "unknown error"}${detail}`,
    );
  }
  if (!("result" in body)) {
    throw new Error(`DeepORG MCP ${method} returned no result`);
  }
  return body.result;
}

/** Call one tool exactly as advertised by the caller-visible DeepORG server. */
export async function callGraphjinMcpTool(
  opts: GraphjinMcpRequestOptions,
  input: { name: string; arguments?: Record<string, unknown> },
): Promise<CallToolResult> {
  return CallToolResultSchema.parse(
    await graphjinMcpRequest(opts, "tools/call", {
      name: input.name,
      arguments: input.arguments ?? {},
    }),
  );
}
