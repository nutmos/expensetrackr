// Dates and times: the values of date and time inputs ("YYYY-MM-DD",
// "HH:MM"), the API's timestamps, and one friendly format for the whole page.
// Everything is in the device's time zone.

export type DateValue = string | Date | null | undefined;

export const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const pad2 = (value: number) => String(value).padStart(2, "0");

// ---- Input values ----------------------------------------------------------

export const toMonth = (date: Date): string => `${date.getFullYear()}-${pad2(date.getMonth() + 1)}`;
export const toDay = (date: Date): string => `${toMonth(date)}-${pad2(date.getDate())}`;
export const toTime = (date: Date): string => `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;

/** A "YYYY-MM-DD" value as it is, anything else as "". */
export const dayOrEmpty = (value: string | null | undefined): string => (value && /^\d{4}-\d{2}-\d{2}$/.test(value) ? value : "");

/**
 * The entered day ("YYYY-MM-DD") and time ("HH:MM", any seconds ignored) as a
 * Date, or null if either is missing or invalid.
 */
export function parseDayTime(day: string, time: string): Date | null {
  const dayMatch = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day || "");
  const timeMatch = /^(\d{2}):(\d{2})/.exec(time || "");
  if (!dayMatch || !timeMatch) return null;
  const date = new Date(+dayMatch[1], +dayMatch[2] - 1, +dayMatch[3], +timeMatch[1], +timeMatch[2], 0, 0);
  return isNaN(date.getTime()) ? null : date;
}

// ---- Time zone -------------------------------------------------------------

/** "+08:00" for the given instant: per date, so daylight saving is handled. */
export function utcOffset(date: Date): string {
  const offsetMinutes = -date.getTimezoneOffset();
  const size = Math.abs(offsetMinutes);
  return `${offsetMinutes >= 0 ? "+" : "-"}${pad2(Math.floor(size / 60))}:${pad2(size % 60)}`;
}

/** RFC 3339 with the device's offset, e.g. 2026-10-06T21:06:00+08:00. */
export const toRFC3339 = (date: Date, seconds = 0): string => `${toDay(date)}T${toTime(date)}:${pad2(seconds)}${utcOffset(date)}`;

/** The device's IANA time zone, or "" if the browser can't name it. */
function zoneName(): string {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) { return ""; } // old browser
}
/** The device's time zone: an IANA name, or its current UTC offset. */
export const deviceTimeZone = (): string => zoneName() || utcOffset(new Date());

/** The first and last instant of whole days, as RFC 3339; "" stays "". */
export function dayBounds(from: string, to: string): { from: string; to: string } {
  const first = parseDayTime(from, "00:00"), last = parseDayTime(to, "23:59");
  return { from: first ? toRFC3339(first) : "", to: last ? toRFC3339(last, 59) : "" };
}

/**
 * Adds a whole-day date filter (inclusive bounds, either may be empty) to
 * params: the dates go as they are with tz=<IANA zone>. If the browser can't
 * name its zone, the bounds are sent as RFC 3339 instants.
 */
export function setDateRange(params: URLSearchParams, from: string, to: string): void {
  const zone = zoneName();
  const bounds = zone ? { from, to } : dayBounds(from, to);
  if (bounds.from) params.set("from", bounds.from);
  if (bounds.to) params.set("to", bounds.to);
  if (zone && (from || to)) params.set("tz", zone);
}

// ---- Display ---------------------------------------------------------------
// "06 Oct 2026 21:06" (DD MMM YYYY HH:mm), or "06 Oct 2026 9:06 PM" when the
// device uses a 12-hour clock (issues #163, #234). The raw value if it can't
// be read.

let hour12Cache: boolean | null = null;
/**
 * Whether the device prefers a 12-hour clock. Browsers expose the setting
 * through the default locale's hour cycle (h11/h12 = 12-hour); falls back to
 * checking for "AM"/"PM" in a formatted time.
 */
function uses12Hour(): boolean {
  if (hour12Cache !== null) return hour12Cache;
  hour12Cache = false;
  try {
    const format = new Intl.DateTimeFormat(undefined, { hour: "numeric" });
    const resolved = format.resolvedOptions();
    if (resolved.hourCycle) hour12Cache = resolved.hourCycle === "h11" || resolved.hourCycle === "h12";
    else if (typeof resolved.hour12 === "boolean") hour12Cache = resolved.hour12;
    else hour12Cache = format.formatToParts(new Date(2000, 0, 1, 13)).some((part) => part.type === "dayPeriod");
  } catch (_) { /* old browser: keep 24-hour */ }
  return hour12Cache;
}

const clockText = (hours: number, minutes: number) => (uses12Hour()
  ? `${hours % 12 || 12}:${pad2(minutes)} ${hours < 12 ? "AM" : "PM"}`
  : `${pad2(hours)}:${pad2(minutes)}`);

function display(value: DateValue, format: (date: Date) => string): string {
  if (value === null || value === undefined || value === "") return "";
  const date = value instanceof Date ? value : new Date(value);
  return isNaN(date.getTime()) ? String(value) : format(date);
}

const dateText = (date: Date) => `${pad2(date.getDate())} ${MONTHS[date.getMonth()]} ${date.getFullYear()}`;
const timeText = (date: Date) => clockText(date.getHours(), date.getMinutes());

export const fmtDate = (value: DateValue): string => display(value, dateText);
export const fmtDateTime = (value: DateValue): string => display(value, (date) => `${dateText(date)} ${timeText(date)}`);

/** The time of day; also of a bare "HH:MM" (a time input's value). */
export function fmtTime(value: DateValue): string {
  const clock = typeof value === "string" ? /^(\d{2}):(\d{2})(?::\d{2}(?:\.\d+)?)?$/.exec(value) : null;
  return clock ? clockText(Number(clock[1]), Number(clock[2])) : display(value, timeText);
}

/** "06 Oct 2026", or "06 Oct", from a calendar day "2026-10-06" (no time zone shift). */
export function fmtDay(day: string, withYear = true): string {
  const [year, month, dayOfMonth] = day.split("-").map(Number);
  return `${pad2(dayOfMonth)} ${MONTHS[month - 1]}${withYear ? ` ${year}` : ""}`;
}
