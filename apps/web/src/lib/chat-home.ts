import type { NekoState } from "@neko/avatars";
import type { BotSummary } from "@/lib/bots";
import type { Daypart } from "@/lib/daypart";

/** The name to greet a person by, or nothing when the account has no real name. */
export function greetName(name: string | null | undefined): string {
  const first = (name ?? "").trim().split(/\s+/)[0] ?? "";
  if (!first || first.includes("@") || first.toLowerCase() === "you") return "";
  return first;
}

export type CoworkerStatus = "needs-you" | "working" | "news" | "problem" | "quiet";

export function coworkerStatus(bot: BotSummary): CoworkerStatus {
  if (bot.needsYou) return "needs-you";
  if (bot.running) return "working";
  if (bot.unread) return "news";
  if (bot.lastRunFailed) return "problem";
  return "quiet";
}

/** The face of a coworker on the home: a coworker with nothing to do sleeps at night. */
export function coworkerFace(bot: BotSummary, daypart: Daypart): NekoState {
  const status = coworkerStatus(bot);
  if (status === "needs-you") return "listening";
  if (status === "working") return "working";
  if (status === "news") return "speaking";
  if (status === "problem") return "error";
  return daypart === "night" ? "sleeping" : "idle";
}

/** The face of the bot that owns the home. */
export function homeFace(coworkers: BotSummary[], daypart: Daypart): NekoState {
  if (coworkers.some((bot) => bot.needsYou)) return "listening";
  if (coworkers.some((bot) => bot.lastRunFailed && !bot.running)) return "idle";
  return daypart === "night" ? "idle" : "happy";
}
