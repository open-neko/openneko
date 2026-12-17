import { currentTool, stepLabel } from "./work-step-label";
import type { TimelineItem } from "./work-types";

const PLAIN: Record<string, string> = {
  "Starting Ax…": "Reading your message",
  "Retrieving relevant context…": "Reading your message",
  "Reading your question": "Reading your message",
  "Preparing secure agent workspace…": "Thinking",
  "Agent is working…": "Thinking",
  "Working out the first step": "Thinking",
  "Asked the company agent…": "Looking it up",
  "Putting the findings together": "Putting it together",
  "Writing the answer": "Writing",
  "Fixing a chart": "Drawing a chart",
  "Waiting for another question to finish…": "Finishing your earlier question first",
};

const FALLBACK = "Thinking";

/**
 * The line beside the typing dots of a bot. It names the step that the bot
 * is on in plain words. A status that is not in the list is the bot's own
 * plan, which a person must not read, so it shows as the fallback.
 */
export function botLiveLine(items: TimelineItem[], lastStatus: string | null, statusIsNewest: boolean): string {
  if (statusIsNewest && lastStatus) return PLAIN[lastStatus] ?? FALLBACK;
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i];
    if (item.kind === "progress") return FALLBACK;
    if (item.kind === "tools") {
      const tool = currentTool(item.tools.filter((t) => !t.approval));
      if (tool) return stepLabel(tool);
    }
  }
  return lastStatus ? (PLAIN[lastStatus] ?? FALLBACK) : "Reading your message";
}
