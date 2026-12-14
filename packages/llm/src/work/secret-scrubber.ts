// Env-value scrubber for agent output. Built from the deployment secrets
// store (@neko/secrets). Applied at every sink that persists or
// displays agent output — tool_end output, message content,
// action_execution.error, fence emitters — so accidentally-leaked
// secrets get replaced with [REDACTED] before they hit
// work_memory, run replays, or the Briefing.
//
// Defense-in-depth, NOT the first line of defence. The first line is
// the agent sandbox + its network egress policy + the secrets file that
// the agent never sees. The scrubber catches
// verbatim leaks (the 95% case: `env | grep TOKEN`, a tool's stderr
// echoing the value on auth failure, agent paraphrasing the value into
// a message). It does NOT catch transformations (base64, URL-encode,
// partial echo).

const REDACTED_PLACEHOLDER = "[REDACTED]";

/** Values shorter than this are not scrubbed to avoid false positives. */
const MIN_REDACTED_LENGTH = 8;

export interface Scrubber {
  (text: string): string;
}

const NOOP_SCRUBBER: Scrubber = (s) => s;

/**
 * Builds a scrubber that replaces every occurrence of any value in
 * `values` with `[REDACTED]`. Values shorter than 8 chars are
 * discarded (e.g. a plugin storing `KEY=x` would otherwise match `x`
 * everywhere — the scrubber would be noise). Duplicates are removed.
 * Longest-first ordering ensures longer values mask shorter
 * substrings (matters when one secret is a substring of another).
 */
export function createScrubber(values: readonly string[]): Scrubber {
  const usable = [...new Set(values)].filter(
    (v) => typeof v === "string" && v.length >= MIN_REDACTED_LENGTH,
  );
  if (usable.length === 0) return NOOP_SCRUBBER;
  usable.sort((a, b) => b.length - a.length);
  const rx = new RegExp(usable.map(escapeRegex).join("|"), "g");
  return (s) => {
    if (typeof s !== "string" || s.length === 0) return s;
    return s.replace(rx, REDACTED_PLACEHOLDER);
  };
}

/**
 * POSIX regex metachar escape. Kept exported for tests; the scrubber
 * uses it internally to build a safe alternation regex from raw
 * secret values that may contain `.`, `?`, `[`, `(`, `$`, etc.
 */
function escapeRegex(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}
