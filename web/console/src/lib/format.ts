const when = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone: "UTC" });

/** A timestamp the way the console writes it: "Dec 12, 09:00 UTC". */
export function formatWhen(iso: string) {
  return `${when.format(new Date(iso))} UTC`;
}

const units: [Intl.RelativeTimeFormatUnit, number][] = [
  ["day", 86_400_000],
  ["hour", 3_600_000],
  ["minute", 60_000],
];

/** How long ago iso was, in its largest whole unit: "3 hours ago". */
export function ago(iso: string, now = Date.now()) {
  const ms = now - new Date(iso).getTime();
  const rtf = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
  for (const [unit, size] of units) {
    if (ms >= size) return rtf.format(-Math.floor(ms / size), unit);
  }
  return "just now";
}
