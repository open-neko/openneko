let threadId: string | null = null;

/** Marks that the text the start page hands to this chat goes out without a press. */
export function sendOnOpen(thread: string) {
  threadId = thread;
}

export function takeSendOnOpen(thread: string): boolean {
  if (threadId !== thread) return false;
  threadId = null;
  return true;
}
