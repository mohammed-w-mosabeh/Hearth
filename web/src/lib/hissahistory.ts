// The history card of Hissa: one network, one billing cycle.
import type { Usage } from './hissa';

export interface DayUsage extends Usage {
  day: string; // YYYY-MM-DD, local time
}

export interface HissaHistory {
  from: string;
  to: string;
  cap_mb: number;
  total: Usage;
  days: DayUsage[];
  apps: (Usage & { key: string; name: string })[];
  earlier: boolean;
}

/** Every day of the cycle in order, with nothing for those without traffic. */
export function fillDays(h: Pick<HissaHistory, 'from' | 'to' | 'days'>): DayUsage[] {
  const known = new Map(h.days.map((d) => [d.day, d]));
  const out: DayUsage[] = [];
  // In UTC, where every day has 24 hours.
  const end = Date.parse(`${h.to}T00:00:00Z`);
  for (let at = Date.parse(`${h.from}T00:00:00Z`); at <= end && out.length < 62; at += 86_400_000) {
    const day = new Date(at).toISOString().slice(0, 10);
    out.push(known.get(day) ?? { day, in: 0, out: 0 });
  }
  return out;
}
