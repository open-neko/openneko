import { useCallback, useEffect, useRef, useState } from "react";
import type { EngineReply, EngineRequest } from "./engine.worker";
import { VOICE_LANGUAGE_NAMES, useVoiceSettings, type VoiceLanguage } from "./language";
import { canUseVoice, openMicrophone, type Microphone } from "./microphone";
import { hasPack, installPack, readPack, removePacks } from "./packs";
import { EMPTY_TRANSCRIPT, applyVoiceEvents, transcriptText } from "./transcript";
import { turnEnd } from "./turn-end";

const JUDGES_SENTENCES: Record<VoiceLanguage, boolean> = { en: true, ar: false };
/** People press a button as the last word ends, so the microphone stays open this long. */
const TAIL_MS = 400;
const NO_AUDIO_MS = 3000;

export type VoiceState = "idle" | "installing" | "starting" | "listening" | "finishing";

function microphoneProblem(error: unknown): string {
  const name = error instanceof DOMException ? error.name : "";
  if (name === "NotAllowedError") return "Allow the microphone for this site in your browser, then try again.";
  if (name === "NotFoundError") return "No microphone was found on this device.";
  if (name === "NotReadableError") return "Another app is using the microphone. Close it, then try again.";
  return "Voice input could not start. Try again.";
}

/**
 * Speech to text on this device. `onText` gets all the words of this recording each time they change.
 * `onSend` runs after the last words, when the person asked to send or their turn ended.
 */
export function useVoiceInput({
  onText,
  onSend,
}: {
  onText: (text: string) => void;
  onSend: (how: "pressed" | "turn-ended") => void;
}) {
  const settings = useVoiceSettings();
  const language = settings?.language ?? null;
  const [state, setState] = useState<VoiceState>("idle");
  const [progress, setProgress] = useState(0);
  const [notice, setNotice] = useState<string | null>(null);
  const [sendingSoon, setSendingSoon] = useState(false);
  const engine = useRef<{ language: VoiceLanguage; worker: Worker } | null>(null);
  const microphone = useRef<Microphone | null>(null);
  const run = useRef(0);
  const transcript = useRef(EMPTY_TRANSCRIPT);
  const turn = useRef<ReturnType<typeof turnEnd> | null>(null);
  const sendAfter = useRef<"pressed" | "turn-ended" | null>(null);
  const handlers = useRef({ onText, onSend });
  useEffect(() => {
    handlers.current = { onText, onSend };
  });

  const closeMicrophone = useCallback(() => {
    microphone.current?.close();
    microphone.current = null;
  }, []);

  const dropEngine = useCallback(() => {
    engine.current?.worker.terminate();
    engine.current = null;
  }, []);

  /** Stops at once and keeps the text that is in the box. */
  const cancel = useCallback(() => {
    run.current += 1;
    sendAfter.current = null;
    turn.current = null;
    setSendingSoon(false);
    closeMicrophone();
    setState("idle");
  }, [closeMicrophone]);

  const fail = useCallback(
    (message: string) => {
      cancel();
      setNotice(message);
    },
    [cancel],
  );

  useEffect(
    () => () => {
      run.current += 1;
      closeMicrophone();
      dropEngine();
    },
    [closeMicrophone, dropEngine],
  );

  const post = (request: EngineRequest, transfer: Transferable[] = []) =>
    engine.current?.worker.postMessage(request, transfer);

  const stop = useCallback(
    (send: "pressed" | "turn-ended" | null = null) => {
      const id = run.current;
      sendAfter.current = send;
      turn.current = null;
      setSendingSoon(false);
      setState("finishing");
      window.setTimeout(() => {
        if (run.current !== id) return;
        closeMicrophone();
        post({ type: "stop", id });
      }, TAIL_MS);
    },
    [closeMicrophone],
  );

  /** Sends when the last words are in. Returns false when there is nothing to wait for. */
  const sendWhenDone = () => {
    if (state === "listening") stop("pressed");
    else if (state === "finishing") sendAfter.current = "pressed";
    else return false;
    return true;
  };

  async function loadEngine(wanted: VoiceLanguage, live: () => boolean) {
    if (engine.current?.language === wanted) return;
    const pack = await readPack(wanted);
    if (!live()) return;
    dropEngine();
    const worker = new Worker(new URL("./engine.worker.ts", import.meta.url), { type: "module" });
    engine.current = { language: wanted, worker };
    worker.onerror = () => {
      dropEngine();
      fail("Voice input stopped. Try again.");
    };
    worker.onmessage = ({ data }: MessageEvent<EngineReply>) => {
      if (data.type === "error") {
        console.error("voice:", data.message);
        dropEngine();
        if (data.badPack) void removePacks();
        fail("Voice input stopped. Try again.");
      } else if (data.type === "events" && data.id === run.current) {
        transcript.current = applyVoiceEvents(transcript.current, data.events);
        const text = transcriptText(transcript.current);
        turn.current?.read(data.events, text);
        handlers.current.onText(text);
      } else if (data.type === "stopped" && data.id === run.current) {
        setState("idle");
        const send = sendAfter.current;
        sendAfter.current = null;
        if (!transcriptText(transcript.current)) setNotice("No words were heard. Try again.");
        if (send) handlers.current.onSend(send);
      }
    };
    post({ type: "load", ...pack }, [...pack.engines, pack.vad, pack.model]);
  }

  async function start() {
    if (!language) return;
    const id = ++run.current;
    const live = () => run.current === id;
    setNotice(null);
    transcript.current = EMPTY_TRANSCRIPT;
    try {
      if (!(await hasPack(language))) {
        setProgress(0);
        setState("installing");
        await installPack(language, (share) => live() && setProgress(share));
        if (live()) {
          setState("idle");
          setNotice(`${VOICE_LANGUAGE_NAMES[language]} voice is ready. Tap the microphone and talk.`);
        }
        return;
      }
    } catch {
      if (live()) fail("The voice files could not be downloaded. Check your connection, then try again.");
      return;
    }
    if (!live()) return;
    setState("starting");
    let audio = false;
    let early: Float32Array<ArrayBufferLike>[] | null = [];
    try {
      const opened = await openMicrophone({
        onPiece: (pcm) => {
          if (!live()) return;
          audio = true;
          if (early) {
            early.push(pcm);
            return;
          }
          const now = turn.current?.hear(pcm);
          post({ type: "audio", id, pcm }, [pcm.buffer]);
          if (now) setSendingSoon(now === "countdown");
          if (now === "ended") stop("turn-ended");
          if (now === "gave-up") stop();
        },
        onSilent: () => live() && setNotice("No sound from the microphone. Check that it is not muted."),
        onEnded: () => live() && stop(),
      });
      if (!live()) {
        opened.close();
        return;
      }
      microphone.current = opened;
      await loadEngine(language, live);
      if (!live()) return;
      post({ type: "start", id, language });
      for (const pcm of early) post({ type: "audio", id, pcm }, [pcm.buffer]);
      early = null;
      turn.current = turnEnd({ judged: JUDGES_SENTENCES[language], autoSend: settings?.autoSend ?? true });
      setState("listening");
      window.setTimeout(() => {
        if (live() && !audio) fail("No sound comes from the microphone. Check it, then try again.");
      }, NO_AUDIO_MS);
    } catch (error) {
      if (live()) fail(microphoneProblem(error));
    }
  }

  return {
    available: language !== null && canUseVoice(),
    language,
    state,
    progress,
    notice,
    sendingSoon,
    start,
    stop,
    sendWhenDone,
    cancel,
  };
}
