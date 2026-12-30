import { useEffect, useState } from "react";
import { Alert } from "@/components/ui/alert";
import { Field, NativeSelect } from "@/components/ui/field";
import { Section } from "@/components/ui/section";
import { Switch } from "@/components/ui/switch";
import {
  VOICE_LANGUAGE_NAMES,
  saveVoiceSettings,
  useVoiceSettings,
  type VoiceLanguage,
} from "@/lib/voice/language";
import { canUseVoice } from "@/lib/voice/microphone";
import { hasPack, installPack } from "@/lib/voice/packs";

/** The language a person speaks. A change installs its voice pack in this browser. */
export function VoiceSettings() {
  const settings = useVoiceSettings();
  const language = settings?.language ?? null;
  const [installed, setInstalled] = useState<VoiceLanguage | null>(null);
  const [progress, setProgress] = useState<number | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const usable = canUseVoice();

  useEffect(() => {
    if (!language || !usable) return;
    let current = true;
    void hasPack(language).then((found) => current && setInstalled(found ? language : null));
    return () => {
      current = false;
    };
  }, [language, usable]);

  async function choose(next: VoiceLanguage) {
    setError(null);
    setProgress(0);
    try {
      await saveVoiceSettings({ language: next });
      if (usable) {
        await installPack(next, setProgress);
        setInstalled(next);
      }
    } catch (e) {
      setError(
        e instanceof Error && e.message.startsWith("Your voice setting")
          ? e.message
          : "The voice files could not be downloaded. The microphone in a chat will try again.",
      );
    } finally {
      setProgress(null);
    }
  }

  async function chooseAutoSend(autoSend: boolean) {
    setError(null);
    setSaving(true);
    try {
      await saveVoiceSettings({ autoSend });
    } catch {
      setError("Your voice setting could not be saved. Try again.");
    } finally {
      setSaving(false);
    }
  }

  const status = !usable
    ? "This browser has no voice input. OpenNeko needs an https address for it."
    : progress !== null
      ? `Getting your voice pack, ${Math.round(progress * 100)}%`
      : installed && installed === language
        ? `${VOICE_LANGUAGE_NAMES[installed]} is ready in this browser.`
        : "The first tap on the microphone in a chat downloads about 35 MB.";

  return (
    <Section title="Voice">
      {error ? (
        <Alert variant="destructive" className="mb-3">
          {error}
        </Alert>
      ) : null}
      <Field label="Language you speak" htmlFor="profile-voice-language">
        <NativeSelect
          id="profile-voice-language"
          value={language ?? ""}
          disabled={!language || progress !== null}
          onChange={(event) => void choose(event.target.value as VoiceLanguage)}
        >
          {language ? null : <option value="">Loading…</option>}
          {Object.entries(VOICE_LANGUAGE_NAMES).map(([code, name]) => (
            <option key={code} value={code}>
              {name}
            </option>
          ))}
        </NativeSelect>
      </Field>
      <p className="you-copy mt-2" role="status">
        {status}
      </p>
      <div className="mt-4 flex items-center justify-between gap-4">
        <span id="profile-voice-auto-send" className="text-ui-body text-text">
          Send when I stop talking
        </span>
        <Switch
          aria-labelledby="profile-voice-auto-send"
          checked={settings?.autoSend ?? true}
          disabled={!settings || saving}
          onCheckedChange={(on) => void chooseAutoSend(on)}
        />
      </div>
      <p className="you-copy mt-1">You can pause to think. It shows “Sending…” first, and you can talk or type to stop it.</p>
      <p className="you-copy mt-3">Your words become text on this device. The recording never leaves it.</p>
    </Section>
  );
}
