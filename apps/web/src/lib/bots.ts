export type BotSummary = {
  id: string;
  name: string;
  coat: string;
  pattern: "solid" | "patch" | "tabby";
  isDefault: boolean;
  threadId: string | null;
  instructions: string;
  lastMessageAt: string | null;
  /** A message arrived after the user last opened this chat. */
  unread: boolean;
  /** A run is in progress in this chat. */
  running: boolean;
  /** The latest run in this chat failed. */
  lastRunFailed: boolean;
  /** The start of the bot's last message, as one plain line. */
  preview: string;
  /** An approval waits for the person in this chat. */
  needsYou: boolean;
};

export type BotRoutineRun = { id: string; status: string; at: string; summary: string };

export type BotRule = { id: string; kind: "go_ahead" | "ask_first"; text: string };

export type BotWatch = { workflowId: string; workflow: string };

export type GroupMember = Pick<BotSummary, "id" | "name" | "coat" | "pattern">;

export type GroupChat = {
  threadId: string;
  name: string;
  members: GroupMember[];
  lastMessageAt: string;
  preview: string;
  running: boolean;
};

/** The members that a message names with @name, in the order of their first mention. */
export function namedMembers(text: string, members: GroupMember[]): GroupMember[] {
  const lower = text.toLowerCase();
  const hits: { at: number; member: GroupMember }[] = [];
  for (const member of members) {
    const token = `@${member.name.toLowerCase()}`;
    for (let at = lower.indexOf(token); at !== -1; at = lower.indexOf(token, at + 1)) {
      const next = lower[at + token.length];
      if (next !== undefined && /[\p{L}\p{N}]/u.test(next)) continue;
      hits.push({ at, member });
      break;
    }
  }
  return hits.sort((a, b) => a.at - b.at).map((hit) => hit.member);
}

export type BotSchedule = {
  id: string;
  schedule: string;
  instruction: string;
  enabled: boolean;
  nextAt: string | null;
};

export type BotGoal = {
  id: string;
  text: string;
  /** The set times of the checks in words, or "". */
  rhythm: string;
  /** 2: the bot asks before each action. 3: the bot acts where a go-ahead rule covers the action. */
  level: 2 | 3;
  state: "active" | "paused";
  pausedReason: "" | "person" | "no_progress";
  nextAt: string | null;
  progress: { text: string; moved: boolean; value: number | null; at: string }[];
};

/** Why a goal waits, in the words that the person reads. Null for a goal that runs. */
export function goalPauseLabel(goal: Pick<BotGoal, "state" | "pausedReason">): string | null {
  if (goal.state !== "paused") return null;
  return goal.pausedReason === "no_progress" ? "Paused: 5 checks with no new step" : "Paused";
}

export type BotMemory = { id: string; text: string; updatedAt: string };

export type BotRoutine = {
  id: string;
  name: string;
  schedule: string;
  enabled: boolean;
  description: string;
  steps: string[];
  runs: BotRoutineRun[];
  moreRuns: boolean;
};
