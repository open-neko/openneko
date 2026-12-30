import { useEffect, useSyncExternalStore } from "react";

export type VoiceLanguage = "en" | "ar";

export const VOICE_LANGUAGE_NAMES: Record<VoiceLanguage, string> = { en: "English", ar: "Arabic" };

export function languageFor(saved: unknown, browser: string): VoiceLanguage {
  if (saved === "en" || saved === "ar") return saved;
  return /^ar\b/i.test(browser) ? "ar" : "en";
}

export type VoiceSettings = { language: VoiceLanguage; autoSend: boolean };

let current: VoiceSettings | null = null;
let loading: Promise<void> | null = null;
const listeners = new Set<() => void>();

function set(settings: VoiceSettings) {
  current = settings;
  for (const listener of listeners) listener();
}

function load() {
  loading ??= fetch("/api/v1/settings/voice", { cache: "no-store" })
    .then(async (res) => {
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const body = (await res.json()) as { language: string | null; autoSend: boolean };
      set({ language: languageFor(body.language, navigator.language), autoSend: body.autoSend });
    })
    .catch(() => {
      loading = null;
      if (!current) set({ language: languageFor(null, navigator.language), autoSend: true });
    });
}

export async function saveVoiceSettings(change: Partial<VoiceSettings>) {
  const res = await fetch("/api/v1/settings/voice", {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(change),
  });
  if (!res.ok) throw new Error("Your voice setting could not be saved. Try again.");
  const body = (await res.json()) as { language: string | null; autoSend: boolean };
  set({ language: languageFor(body.language, navigator.language), autoSend: body.autoSend });
}

/** The voice settings of this person, or null until they are known. */
export function useVoiceSettings(): VoiceSettings | null {
  useEffect(load, []);
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => current,
    () => null,
  );
}
