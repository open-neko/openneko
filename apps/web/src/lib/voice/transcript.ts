export type VoiceWord = { text: string; join?: boolean };
export type VoiceEvent =
  | { type: "commit" | "replace"; words: VoiceWord[] }
  | { type: "partial"; open: VoiceWord[]; tail: VoiceWord[] }
  | { type: "eou"; p: number };

export type Transcript = { final: VoiceWord[]; open: VoiceWord[] };

export const EMPTY_TRANSCRIPT: Transcript = { final: [], open: [] };

export function applyVoiceEvents(transcript: Transcript, events: VoiceEvent[]): Transcript {
  let { final, open } = transcript;
  for (const event of events) {
    if (event.type === "commit") [final, open] = [[...final, ...event.words], []];
    else if (event.type === "replace") [final, open] = [event.words, []];
    else if (event.type === "partial") open = [...event.open, ...event.tail];
  }
  return { final, open };
}

export function transcriptText({ final, open }: Transcript): string {
  return [...final, ...open].reduce((text, word) => text + (text && !word.join ? " " : "") + word.text, "").trim();
}

/** The draft with the spoken text in place of the selection, and the caret after it. */
export function insertSpoken(before: string, spoken: string, after: string): { value: string; caret: number } {
  if (!spoken) return { value: before + after, caret: before.length };
  const lead = before && !/\s$/.test(before) ? " " : "";
  const trail = after && !/^\s/.test(after) ? " " : "";
  const head = before + lead + spoken;
  return { value: head + trail + after, caret: head.length };
}
