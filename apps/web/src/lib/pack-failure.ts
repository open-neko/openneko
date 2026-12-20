export class PackFailure extends Error {
  constructor(message: string, readonly diagnostic?: unknown) {
    super(message);
  }
}

export function failureSentence(error: unknown): string {
  const text = (error instanceof Error ? error.message : String(error)).trim();
  if (!text) return "OpenNeko gave no reason.";
  const sentence = text.charAt(0).toUpperCase() + text.slice(1);
  return /[.!?]$/.test(sentence) ? sentence : `${sentence}.`;
}
