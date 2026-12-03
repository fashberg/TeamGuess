// Date/time labels for the chat (list rows, date separators, message times).

const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
const DAY = 86_400_000;

/** Whole days between the date and today (0 = today, 1 = yesterday …). */
export const daysAgo = (iso: string, now = new Date()) => Math.round((dayStart(now) - dayStart(new Date(iso))) / DAY);

export const sameDay = (a: string, b: string) => dayStart(new Date(a)) === dayStart(new Date(b));

export const timeLabel = (iso: string, locale: string) =>
  new Date(iso).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });

/** Date separator: "Heute", "Gestern", "Mo., 27. Okt." (+ year when not this year). */
export function dayLabel(iso: string, locale: string, t: (k: "today" | "yesterday") => string) {
  const n = daysAgo(iso);
  if (n === 0) return t("today");
  if (n === 1) return t("yesterday");
  const d = new Date(iso);
  const thisYear = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleDateString(locale, { weekday: "short", day: "numeric", month: "short", ...(thisYear ? {} : { year: "numeric" }) });
}

/** List row: time today, "Gestern", weekday within the week, else a short date. */
export function listTimeLabel(iso: string, locale: string, t: (k: "yesterday") => string) {
  const n = daysAgo(iso);
  if (n <= 0) return timeLabel(iso, locale);
  if (n === 1) return t("yesterday");
  if (n < 7) return new Date(iso).toLocaleDateString(locale, { weekday: "short" });
  return new Date(iso).toLocaleDateString(locale, { day: "2-digit", month: "2-digit", year: "2-digit" });
}
