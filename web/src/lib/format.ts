import type { Evidence } from "../api/model.gen";

// Fixed three-letter months, so dates line up in columns whatever the
// browser's locale data says ("Sep", never "Sept").
const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

const day = (d: Date) => `${d.getUTCDate()} ${months[d.getUTCMonth()]} ${d.getUTCFullYear()}`;

const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** 26 Nov, or 26 Nov 2025 in another year: a day in local time, as headings and lists give it. */
export function shortDay(d: Date, now: Date = new Date()): string {
  const year = d.getFullYear() === now.getFullYear() ? "" : ` ${d.getFullYear()}`;
  return `${d.getDate()} ${months[d.getMonth()]}${year}`;
}

/** Wed: the day of the week in local time, in English whatever the browser's locale. */
export function weekday(d: Date): string {
  return weekdays[d.getDay()] ?? "";
}

/** 7 Oct 2024, in UTC. */
export function formatDate(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : day(d);
}

/** "due 1 Dec 2026", or "overdue since 7 Oct 2024" once the date has passed. */
export function dueText(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return `due ${iso}`;
  return d.getTime() < now.getTime() ? `overdue since ${day(d)}` : `due ${day(d)}`;
}

/** 0.97 → 97%. */
export function percent(p: number): string {
  // A decider's probability is never certain: it reads >99% or <1%, never 100% or 0%.
  if (p >= 0.995) return ">99%";
  if (p < 0.005) return "<1%";
  return `${Math.round(p * 100)}%`;
}

/** file:line, file, or "" when the evidence has no file. */
export function location(e: Evidence): string {
  if (!e.file) return "";
  return e.line ? `${e.file}:${e.line}` : e.file;
}

/** Where a page was published, short enough to read: host and path. */
export function sourceName(u: string): string {
  try {
    const url = new URL(u);
    return (url.hostname.replace(/^www\./, "") + url.pathname).replace(/\/$/, "");
  } catch {
    return u;
  }
}
