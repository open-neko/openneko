/** The quiet line under the name of a bot: what it does now, or when it works next. */
export function botStatusLine(input: {
  running: boolean;
  nextAts: (string | null)[];
  now: Date;
  locale?: string;
  timeZone?: string;
  /** It is night for the person and the bot has no work in hand. */
  asleep?: boolean;
}): string {
  if (input.running) return "Writing";
  const now = input.now.getTime();
  const next = input.nextAts
    .map((at) => (at ? Date.parse(at) : NaN))
    .filter((at) => Number.isFinite(at) && at > now)
    .sort((a, b) => a - b)[0];
  if (next === undefined) return "Free";
  const zone = input.timeZone ? { timeZone: input.timeZone } : {};
  const day = new Intl.DateTimeFormat("en-CA", { ...zone, year: "numeric", month: "2-digit", day: "2-digit" });
  const time = new Intl.DateTimeFormat(input.locale, { ...zone, hour: "numeric", minute: "2-digit" }).format(next);
  const today = day.format(now);
  const tomorrow = day.format(now + 24 * 60 * 60 * 1000);
  const when = day.format(next);
  if (input.asleep && (when === today || when === tomorrow)) return `Asleep until ${time}`;
  if (when === today) return `Next routine at ${time}`;
  if (when === tomorrow) return `Next routine tomorrow at ${time}`;
  const date = new Intl.DateTimeFormat(input.locale, { ...zone, weekday: "short", day: "numeric", month: "short" }).format(next);
  return `Next routine on ${date} at ${time}`;
}
