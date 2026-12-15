import { createHash } from "node:crypto";
const WORK_SEMANTIC_TRACE_SCHEMA_VERSION =
  "openneko.work.semantic-trace/v1" as const;

type WorkSemanticTraceStatus = "ok" | "error";
type WorkSemanticTraceSource = "trusted-broker" | "trusted-host";

type WorkSemanticTraceBinding = {
  runId: string;
  orgId: string;
  kind: "work" | "workflow" | "agent-job";
};

type WorkSemanticTraceBase = {
  schemaVersion: typeof WORK_SEMANTIC_TRACE_SCHEMA_VERSION;
  /** Invocation order within the bound run. */
  sequence: number;
  timestamp: string;
  runId: string;
  orgId: string;
  runKind: WorkSemanticTraceBinding["kind"];
  source: WorkSemanticTraceSource;
  status: WorkSemanticTraceStatus;
  durationMs: number;
  /** Digest of the model-supplied portion of the request; never the raw body. */
  requestDigest: string;
  /** Digest of the control-plane result; absent when execution threw. */
  responseDigest?: string;
  /** Error class or a content-free logical error category. */
  errorType?: string;
  /** Digest of the error message/result; the text itself is never retained. */
  errorDigest?: string;
};

export type WorkSemanticMemoryEvidence = {
  id: string;
  contentDigest: string;
  layer: "team" | "personal";
  scope?: string;
  kind?: string;
};

export type WorkSemanticTraceEvent =
  | (WorkSemanticTraceBase & {
      operation: "memory.prefetched";
      evidence: {
        returnedCount: number;
        memories: WorkSemanticMemoryEvidence[];
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "memory.search";
      evidence: {
        requestedLimit?: number;
        returnedCount: number;
        memories: WorkSemanticMemoryEvidence[];
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "skill.loaded";
      evidence: {
        id: string;
        contentDigest: string;
        sourceDigest?: string;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "files.search";
      evidence: {
        requestedLimit?: number;
        returnedCount: number;
        files: Array<{ id: string; bodyDigest: string }>;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "workflow.list";
      evidence: {
        requestedLimit?: number;
        total?: number;
        returnedCount: number;
        workflows: Array<{
          id: string;
          definitionDigest: string;
          enabled?: boolean;
          status?: string;
        }>;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "action.policy";
      evidence: {
        kind: string;
        scope: "external" | "internal";
        decision: "allow" | "needs_approval" | "deny" | "no_policy";
        mode?: string;
        targetDigest?: string;
        policyDigest?: string;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "graphjin.tools_list";
      evidence: {
        returnedCount: number;
        catalogDigest?: string;
        tools: Array<{ name: string; schemaDigest: string }>;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "graphjin.catalog" | "graphjin.call";
      evidence: {
        toolName: string;
        argumentsDigest: string;
      };
    })
  | (WorkSemanticTraceBase & {
      operation: "graphjin.execute";
      evidence: {
        toolName: string;
        queryDigest: string;
        variablesDigest?: string;
        operationType: "query" | "mutation" | "subscription" | "unknown";
      };
    });
export type WorkSemanticStepContent = {
  sequence: number;
  operation: WorkSemanticTraceEvent["operation"];
  request: unknown;
  rows?: unknown[];
  rowCount?: number;
  truncated?: boolean;
  error?: string;
};

/** Stable, content-safe digest for requests, results, and fixture definitions. */
export function workSemanticDigest(value: unknown): string {
  return `sha256:${createHash("sha256").update(canonicalJson(value)).digest("hex")}`;
}

function canonicalJson(value: unknown): string {
  const seen = new WeakSet<object>();
  const normalize = (item: unknown): unknown => {
    if (item === null || typeof item === "string" || typeof item === "boolean") {
      return item;
    }
    if (typeof item === "number") {
      return Number.isFinite(item) ? item : String(item);
    }
    if (typeof item === "bigint") return item.toString();
    if (item instanceof Date) return item.toISOString();
    if (Array.isArray(item)) return item.map((entry) => normalize(entry));
    if (typeof item === "object") {
      if (seen.has(item)) return "[circular]";
      seen.add(item);
      const output: Record<string, unknown> = {};
      for (const key of Object.keys(item).sort()) {
        const child = (item as Record<string, unknown>)[key];
        if (
          child === undefined ||
          typeof child === "function" ||
          typeof child === "symbol"
        ) {
          continue;
        }
        output[key] = normalize(child);
      }
      seen.delete(item);
      return output;
    }
    return String(item);
  };
  return JSON.stringify(normalize(value)) ?? "null";
}
