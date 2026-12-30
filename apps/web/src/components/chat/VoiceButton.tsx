import { Mic } from "lucide-react";
import { IconButton } from "@/components/ui/button";
import type { useDictation } from "@/lib/voice/useDictation";

export function VoiceButton({
  dictation,
  size,
  disabled,
}: {
  dictation: ReturnType<typeof useDictation>;
  size: "icon" | "icon-sm";
  disabled?: boolean;
}) {
  if (!dictation.available) return null;
  return (
    <IconButton
      label={dictation.label}
      size={size}
      variant={dictation.speaking ? "danger" : "ghost"}
      aria-pressed={dictation.speaking}
      onClick={dictation.toggle}
      disabled={disabled}
    >
      <Mic size={size === "icon" ? 18 : 15} strokeWidth={2} />
    </IconButton>
  );
}
