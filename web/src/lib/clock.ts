import { useEffect, useState } from "react";

/** The time now, renewed every period, for timers that count while you watch. */
export function useNow(period = 1000): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const t = window.setInterval(() => setNow(new Date()), period);
    return () => window.clearInterval(t);
  }, [period]);
  return now;
}

/** "3m 12s", "1h 04m", or "12s": how long since a time. */
export function elapsed(since: string, now: Date): string {
  const s = Math.max(0, Math.floor((now.getTime() - new Date(since).getTime()) / 1000));
  if (Number.isNaN(s)) return "";
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${String(s % 60).padStart(2, "0")}s`;
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, "0")}m`;
}

/** "in 23 min", "in under a minute", or "due now": how long until a time. */
export function until(at: string, now: Date): string {
  const m = Math.ceil((new Date(at).getTime() - now.getTime()) / 60_000);
  if (Number.isNaN(m)) return "";
  if (m <= 0) return "due now";
  if (m === 1) return "in under a minute";
  if (m < 90) return `in ${m} min`;
  return `in ${Math.round(m / 60)} h`;
}
