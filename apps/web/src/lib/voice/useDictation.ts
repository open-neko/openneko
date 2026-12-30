import { useEffect, useRef, type RefObject } from "react";
import { flushSync } from "react-dom";
import { VOICE_LANGUAGE_NAMES } from "./language";
import { insertSpoken } from "./transcript";
import { useVoiceInput } from "./useVoiceInput";

/** Voice input for one text box. The words go in at the caret. A new `boxKey` stops it. */
export function useDictation({
  inputRef,
  text,
  onChange,
  onSend,
  boxKey,
}: {
  inputRef: RefObject<HTMLInputElement | HTMLTextAreaElement | null>;
  text: string;
  onChange: (value: string, caret: number) => void;
  onSend: (how: "pressed" | "turn-ended") => void;
  boxKey: string;
}) {
  const spokenAt = useRef({ before: "", after: "" });
  const onText = (spoken: string) => {
    const { value, caret } = insertSpoken(spokenAt.current.before, spoken, spokenAt.current.after);
    flushSync(() => onChange(value, caret));
    const input = inputRef.current;
    input?.setSelectionRange(caret, caret);
    if (input && caret === value.length) {
      input.scrollTop = input.scrollHeight;
      input.scrollLeft = input.scrollWidth;
    }
  };
  const voice = useVoiceInput({ onText, onSend });
  const { cancel, state } = voice;
  const speaking = state !== "idle" && state !== "installing";
  useEffect(() => cancel, [boxKey, cancel]);

  return {
    available: voice.available,
    speaking,
    notice: voice.notice,
    label:
      state === "listening"
        ? "Stop voice input"
        : state === "idle"
          ? `Speak in ${voice.language ? VOICE_LANGUAGE_NAMES[voice.language] : "your language"}`
          : "Cancel voice input",
    hint: {
      idle: null,
      installing: `Voice pack ${Math.round(voice.progress * 100)}%`,
      starting: "Getting ready…",
      listening: voice.sendingSoon ? "Sending…" : "Listening…",
      finishing: "Finishing…",
    }[state],
    toggle() {
      if (state === "listening") return voice.stop();
      if (state !== "idle") return cancel();
      const input = inputRef.current;
      const start = input?.selectionStart ?? text.length;
      const end = input?.selectionEnd ?? start;
      spokenAt.current = { before: text.slice(0, start), after: text.slice(end) };
      void voice.start();
    },
    /** Call before the person types. */
    interrupt() {
      if (speaking) cancel();
    },
    /** Sends now, or after the last spoken words are in the box. */
    send() {
      if (voice.sendWhenDone()) return;
      if (speaking) cancel();
      onSend("pressed");
    },
  };
}
