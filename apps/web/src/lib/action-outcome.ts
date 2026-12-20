const ERROR_DETAILS = "\n\nDetails: ";
const PREFLIGHT = "action preflight failed: ";

// Splits an error into the sentence for people and the technical text that
// core puts after "Details:".
export function splitActionError(error: string | null | undefined): { message: string; details: string } {
  const text = (error ?? "").startsWith(PREFLIGHT) ? (error ?? "").slice(PREFLIGHT.length) : (error ?? "");
  const at = text.indexOf(ERROR_DETAILS);
  return at < 0 ? { message: text, details: "" } : { message: text.slice(0, at), details: text.slice(at + ERROR_DETAILS.length) };
}

// Turns an executor error into a sentence an operator can act on. The raw
// error stays available as technical detail.
export function describeActionFailure(error: string | null | undefined, system = "the target system"): string {
  const { message, details } = splitActionError(error);
  if (details) return message;
  const text = message;
  if (/\b(Ask an admin|An admin can)\b/.test(text)) return text;
  if (/fetch failed|ECONNREFUSED|ENOTFOUND|EAI_AGAIN|connection refused|getaddrinfo|socket hang up/i.test(text)) {
    return `OpenNeko could not reach ${system}, so it changed nothing. Ask a follow-up to propose it again once ${system} is back.`;
  }
  if (/timeout|timed out|ETIMEDOUT/i.test(text)) {
    return `${system.charAt(0).toUpperCase()}${system.slice(1)} did not answer in time. OpenNeko changed nothing.`;
  }
  if (/\b(401|403)\b|unauthori[sz]ed|forbidden/i.test(text)) {
    return `${system.charAt(0).toUpperCase()}${system.slice(1)} refused OpenNeko's credentials. OpenNeko changed nothing.`;
  }
  if (/reconcil/i.test(text)) {
    return `OpenNeko sent the change but could not confirm the result in ${system}. Check the record before you retry.`;
  }
  return `The change did not run in ${system}. OpenNeko changed nothing.`;
}

// An API action runs in a company system. Its card speaks in the approver's
// words, and its technical parts stay in the details.
export const API_ACTION_KIND = "graphjin.api_mutation";

export function systemForActionKind(kind: string, system?: string | null): string {
  if (system) return system;
  if (kind === API_ACTION_KIND) return "the company system";
  return "the target system";
}

export type ActionOutcome =
  | "waiting"
  | "approved"
  | "completed"
  | "needs_check"
  | "partial"
  | "failed"
  | "rejected";

export const OUTCOME_LABEL: Record<ActionOutcome, string> = {
  waiting: "Waiting for you",
  approved: "Approved",
  completed: "Completed",
  needs_check: "Needs checking",
  partial: "Partly applied",
  failed: "Failed",
  rejected: "Rejected",
};

// The request status says whether a person decided. The executor result
// says what happened in the target system. A change-set that the system
// accepted but OpenNeko could not confirm is not complete.
export function actionOutcome(status: string, executionResultStatus?: string | null): ActionOutcome {
  if (status === "pending_approval") return "waiting";
  if (status === "rejected") return "rejected";
  if (status === "failed") return "failed";
  if (executionResultStatus === "reconcile_required") return "needs_check";
  if (executionResultStatus === "partially_applied") return "partial";
  if (executionResultStatus === "failed") return "failed";
  if (status === "executed") return "completed";
  return "approved";
}

export function describeOutcome(
  outcome: ActionOutcome,
  error: string | null | undefined,
  system: string,
): string | null {
  if (outcome === "failed") return describeActionFailure(error, system);
  if (outcome === "needs_check") {
    return `${system.charAt(0).toUpperCase()}${system.slice(1)} accepted the change, but OpenNeko could not confirm the new values. Check the record in ${system} before you retry.`;
  }
  if (outcome === "partial") {
    return `Some rows changed in ${system} and some did not. Check the rows that failed before you retry.`;
  }
  return null;
}
