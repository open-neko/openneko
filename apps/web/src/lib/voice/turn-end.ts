import type { VoiceEvent } from "./transcript";

const RATE = 16_000;
const QUIET_SECONDS = 2;
const QUIET_SECONDS_UNJUDGED = 4;
const COUNTDOWN_SECONDS = 2;
const GIVE_UP_SECONDS = 10;
const FLOOR_SECONDS = 3;
const LOUD_OVER_FLOOR = 4;
const LOUD_LEVEL = 0.004;
/** A key click is one or two loud pieces of 40 ms. A voice gives more. */
const VOICE_WINDOW = 6;
const VOICE_PIECES = 4;

/** Words that never end a request, in English and Arabic. The engine often scores them as complete. */
const OPEN_WORDS = new Set(
  (
    "a an the and or but nor so if because for of to from with without by at into between than as " +
    "which whose my our your their his its is are was were um uh er " +
    "و أو ثم لكن في من إلى الى على عن مع بين حتى أن ان إن التي الذي الذين كل"
  ).split(" "),
);

function endsOpen(text: string): boolean {
  const word = text.match(/[\p{L}\p{M}']+(?=[\p{P}\s]*$)/u)?.[0];
  return word !== undefined && OPEN_WORDS.has(word.toLowerCase());
}

export type Turn = "talking" | "countdown" | "ended" | "gave-up";

/**
 * Decides from the sound and the engine events when a person has finished.
 * `judged`: the pack says at each pause if the sentence sounds complete.
 * A pack without that waits for a longer silence. Without `autoSend`, and
 * after an unfinished sentence, a long silence gives up and sends nothing.
 */
export function turnEnd({ judged, autoSend }: { judged: boolean; autoSend: boolean }) {
  let now = 0;
  let lastSound = 0;
  let complete = !judged;
  let text = "";
  let loud: boolean[] = [];
  let levels: { at: number; level: number }[] = [];
  const wait = judged ? QUIET_SECONDS : QUIET_SECONDS_UNJUDGED;

  return {
    hear(pcm: Float32Array): Turn {
      now += pcm.length / RATE;
      let sum = 0;
      for (const sample of pcm) sum += sample * sample;
      const level = Math.sqrt(sum / pcm.length);
      levels = levels.filter(({ at }) => at > now - FLOOR_SECONDS);
      levels.push({ at: now, level });
      const floor = Math.min(...levels.map((entry) => entry.level));
      loud = [...loud, level > Math.max(LOUD_LEVEL, floor * LOUD_OVER_FLOOR)].slice(-VOICE_WINDOW);
      if (loud.filter(Boolean).length >= VOICE_PIECES) lastSound = now;
      const quiet = now - lastSound;
      if (!autoSend || !text || !complete || endsOpen(text)) return quiet < GIVE_UP_SECONDS ? "talking" : "gave-up";
      if (quiet < wait) return "talking";
      return quiet < wait + COUNTDOWN_SECONDS ? "countdown" : "ended";
    },
    read(events: VoiceEvent[], nextText: string) {
      for (const event of events) {
        if (judged && event.type === "eou") complete = event.p > 0.5;
      }
      const plain = (value: string) => value.replace(/[\p{P}\s]/gu, "").toLowerCase();
      if (plain(nextText) !== plain(text)) lastSound = now;
      text = nextText;
    },
  };
}
