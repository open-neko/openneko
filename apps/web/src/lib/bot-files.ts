export type BotFile = {
  name: string;
  href: string;
  kind: "file" | "media";
  from: "bot" | "you";
  sizeBytes: number;
  at: string;
};

export type BotFileFilter = "all" | "media" | "file";

const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

/** The files that match the filter and the search text, in two groups by age. */
export function groupBotFiles(files: BotFile[], filter: BotFileFilter, search: string, now: number) {
  const text = search.trim().toLowerCase();
  const shown = files.filter(
    (file) => (filter === "all" || file.kind === filter) && (text === "" || file.name.toLowerCase().includes(text)),
  );
  const recent = shown.filter((file) => now - Date.parse(file.at) < WEEK_MS);
  return { recent, older: shown.filter((file) => !recent.includes(file)) };
}

export function fileSizeLabel(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
