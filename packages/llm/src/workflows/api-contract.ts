class WorkflowApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly retryAfterSeconds?: number;

  constructor(
    code: string,
    message: string,
    status: number,
    retryAfterSeconds?: number,
  ) {
    super(message);
    this.name = "WorkflowApiError";
    this.code = code;
    this.status = status;
    this.retryAfterSeconds = retryAfterSeconds;
  }
}

export type CompiledWorkflowBatchColumn = {
  name: string;
  path: string;
  default?: string | number | boolean | null;
};

/**
 * Operator-authored, workflow-native batch shape. This belongs to the
 * workflow definition itself: a workflow may use no skills, one skill, or
 * several skills without changing this contract.
 */
export type WorkflowApiBatchDefinition = {
  recordsField?: string;
  columns: CompiledWorkflowBatchColumn[];
};

type CompiledWorkflowBatchContract = {
  version: 1;
  compiled: true;
  compiler: "workflow";
  recordsField: string;
  columns: CompiledWorkflowBatchColumn[];
};

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

const UNSAFE_PATH_PARTS = new Set(["__proto__", "prototype", "constructor"]);

/**
 * Batch execution is fail-closed. The workflow save boundary compiles an
 * explicit workflow-native batch definition into this small deterministic
 * projection contract. Skills are deliberately not part of readiness: a
 * workflow may use zero, one, or many of them. Arbitrary prompt prose is never
 * interpreted as a batch program.
 */
function parseCompiledWorkflowBatchContract(
  outputContract: Record<string, unknown> | null | undefined,
): CompiledWorkflowBatchContract | null {
  const raw = outputContract?.apiBatch;
  if (!isPlainObject(raw)) return null;
  if (
    raw.version !== 1 ||
    raw.compiled !== true ||
    raw.compiler !== "workflow"
  ) {
    return null;
  }
  const recordsField =
    typeof raw.recordsField === "string" &&
    /^[a-zA-Z][a-zA-Z0-9_]{0,63}$/.test(raw.recordsField)
      ? raw.recordsField
      : "records";
  if (
    !Array.isArray(raw.columns) ||
    raw.columns.length === 0 ||
    raw.columns.length > 64
  ) {
    return null;
  }
  const seen = new Set<string>();
  const columns: CompiledWorkflowBatchColumn[] = [];
  for (const candidate of raw.columns) {
    if (!isPlainObject(candidate)) return null;
    const name = candidate.name;
    const path = candidate.path;
    if (
      typeof name !== "string" ||
      name.length === 0 ||
      name.length > 80 ||
      /[\r\n]/.test(name) ||
      seen.has(name) ||
      typeof path !== "string" ||
      path.length === 0 ||
      path.length > 256
    ) {
      return null;
    }
    const parts = path.split(".");
    if (
      parts.some(
        (part) =>
          !/^[a-zA-Z0-9_-]{1,80}$/.test(part) || UNSAFE_PATH_PARTS.has(part),
      )
    ) {
      return null;
    }
    const fallback = candidate.default;
    if (
      fallback !== undefined &&
      fallback !== null &&
      typeof fallback !== "string" &&
      typeof fallback !== "number" &&
      typeof fallback !== "boolean"
    ) {
      return null;
    }
    seen.add(name);
    columns.push({
      name,
      path,
      ...(fallback !== undefined ? { default: fallback } : {}),
    });
  }
  return {
    version: 1,
    compiled: true,
    compiler: "workflow",
    recordsField,
    columns,
  };
}

/**
 * Compile an explicit workflow batch definition at the trusted save boundary.
 * Callers cannot mark arbitrary payloads as compiled, and invalid/unsafe
 * projections never reach workflow storage.
 */
export function compileWorkflowApiBatchContract(
  definition: WorkflowApiBatchDefinition,
): CompiledWorkflowBatchContract {
  const parsed = parseCompiledWorkflowBatchContract({
    apiBatch: {
      version: 1,
      compiled: true,
      compiler: "workflow",
      recordsField: definition.recordsField ?? "records",
      columns: definition.columns,
    },
  });
  if (!parsed) {
    throw new WorkflowApiError(
      "invalid_batch_contract",
      "The workflow batch definition is invalid or unsafe.",
      400,
    );
  }
  return parsed;
}
