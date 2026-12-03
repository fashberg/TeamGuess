// Partial dates (family birth/death dates): "YYYY-MM-DD" (full), "--MM-DD" (day and month, year unknown) or "YYYY"
// (year only); null / "" = unknown. Parsing, formatting, comparing and ages (year only → January 1, like the backend).

export type DatePrecision = "full" | "day_month" | "year";
export const DATE_PRECISIONS: DatePrecision[] = ["full", "day_month", "year"];

export interface PartialDate { precision: DatePrecision; year: number | null; month: number | null; day: number | null }

const FULL = /^(\d{4})-(\d{2})-(\d{2})$/;
const DAY_MONTH = /^--(\d{2})-(\d{2})$/;
const YEAR = /^(\d{4})$/;
const pad = (n: number) => String(n).padStart(2, "0");

/** Days of a month; without a year February has 29 (a birthday on Feb 29 is possible). */
export const daysInMonth = (month: number, year?: number | null) => (month === 2 && !year ? 29 : new Date(Date.UTC(year || 2000, month, 0)).getUTCDate());

/** Contract string → parts; null for empty or malformed values (also impossible dates like 2023-02-30). */
export function parsePartialDate(s?: string | null): PartialDate | null {
  if (!s) return null;
  let m = FULL.exec(s);
  if (m) {
    const [y, mo, d] = [+m[1], +m[2], +m[3]];
    return mo >= 1 && mo <= 12 && d >= 1 && d <= daysInMonth(mo, y) ? { precision: "full", year: y, month: mo, day: d } : null;
  }
  m = DAY_MONTH.exec(s);
  if (m) {
    const [mo, d] = [+m[1], +m[2]];
    return mo >= 1 && mo <= 12 && d >= 1 && d <= daysInMonth(mo) ? { precision: "day_month", year: null, month: mo, day: d } : null;
  }
  m = YEAR.exec(s);
  return m ? { precision: "year", year: +m[1], month: null, day: null } : null;
}

/** Parts → contract string ("" when incomplete). */
export function toPartialDateString(p: Partial<PartialDate> & { precision: DatePrecision }): string {
  const { year, month, day } = p;
  if (p.precision === "year") return year ? String(year).padStart(4, "0") : "";
  if (!month || !day) return "";
  if (p.precision === "day_month") return `--${pad(month)}-${pad(day)}`;
  return year ? `${String(year).padStart(4, "0")}-${pad(month)}-${pad(day)}` : "";
}

export const partialDatePrecision = (s?: string | null): DatePrecision | null => parsePartialDate(s)?.precision ?? null;
/** Year of a full or year-only date; null for day/month only. */
export const partialDateYear = (s?: string | null): number | null => parsePartialDate(s)?.year ?? null;

/** "14.03.1982" / "14. März" / "1982" (numeric); "14. März 1982" (long); "14. Mär 1982" (short). */
export function formatPartialDate(s: string | null | undefined, locale: string, style: "numeric" | "long" | "short" = "numeric"): string | null {
  const p = parsePartialDate(s);
  if (!p) return s || null;
  if (p.precision === "year") return String(p.year);
  const date = new Date(Date.UTC(p.year ?? 2000, p.month! - 1, p.day!));
  const month = style === "short" ? "short" : style === "long" || p.precision === "day_month" ? "long" : "2-digit";
  return new Intl.DateTimeFormat(locale, {
    day: style === "numeric" && p.precision === "full" ? "2-digit" : "numeric", month,
    ...(p.precision === "full" ? { year: "numeric" } : {}), timeZone: "UTC",
  }).format(date);
}

/** Comparable point in time: year only → January 1. null without a year. */
function anchor(p: PartialDate | null): { y: number; m: number; d: number } | null {
  if (!p || p.year == null) return null;
  return { y: p.year, m: p.month ?? 1, d: p.day ?? 1 };
}

/** Age in full years (until the date of death if given; year only → January 1). approx = a year-only date was involved.
 *  null when the birth year is unknown or the date of death has no year. */
export function partialDateAge(birth?: string | null, death?: string | null, now: Date = new Date()): { years: number; approx: boolean } | null {
  const bp = parsePartialDate(birth);
  const b = anchor(bp);
  if (!b) return null;
  const dp = death ? parsePartialDate(death) : null;
  if (death && !dp?.year) return null;
  const e = anchor(dp) ?? { y: now.getFullYear(), m: now.getMonth() + 1, d: now.getDate() };
  let years = e.y - b.y;
  if (e.m < b.m || (e.m === b.m && e.d < b.d)) years--;
  return { years: Math.max(0, years), approx: bp!.precision === "year" || dp?.precision === "year" };
}

/** Order of two partial dates: <0 / 0 / >0, 0 when it can't be told (same year with a year-only date),
 *  null when not comparable (a day/month-only date has no year). */
export function comparePartialDates(a?: string | null, b?: string | null): number | null {
  const pa = parsePartialDate(a), pb = parsePartialDate(b);
  if (!pa || !pb || pa.year == null || pb.year == null) return null;
  if (pa.year !== pb.year || pa.precision === "year" || pb.precision === "year") return pa.year - pb.year;
  return (pa.month! - pb.month!) || (pa.day! - pb.day!);
}

/** In the future (full date after today, year after this year); day/month only never is. */
export function isFuturePartialDate(s?: string | null, now: Date = new Date()): boolean {
  const p = parsePartialDate(s);
  if (!p || p.year == null) return false;
  if (p.precision === "year") return p.year > now.getFullYear();
  return s! > `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

/** Valid for saving: empty, or a well-formed date that is not in the future. */
export const isValidPartialDate = (s?: string | null) => !s || (!!parsePartialDate(s) && !isFuturePartialDate(s));
