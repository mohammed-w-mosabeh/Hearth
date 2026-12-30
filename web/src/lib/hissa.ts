// Hissa (metered-network mode): types of internal/hissa and how to show
// them. hearth.db holds the profiles; hearth-netd applies them.

import type { MessageKey } from './i18n';

export type MeterState = 'unmetered' | 'metering' | 'degraded' | 'paused';
export type Policy = 'auto' | 'always' | 'never' | 'watch';
export const POLICIES: readonly Policy[] = ['auto', 'watch', 'always', 'never'];

export type Action = 'allow' | 'block';
export type RuleAction = Action | 'throttle';
export type Period = 'session' | 'day' | 'cycle';
export type FailMode = 'open' | 'closed';

/** A rule's numbers, 0 for none: kB/s each way, and MB both ways. */
export interface Limits {
  rate_kb: number;
  session_mb: number;
  day_mb: number;
  cycle_mb: number;
}

export interface HissaRule extends Limits {
  key: string;
  kind: string;
  name: string;
  action: RuleAction;
}

export interface HissaProfile {
  id: number;
  name: string;
  default_action: Action;
  fail_mode: FailMode;
  /** Hold background updates on the networks that use it. */
  defer_updates: boolean;
  rules: HissaRule[];
}

export interface Usage {
  in: number;
  out: number;
}

export interface HissaNetwork {
  connected: boolean;
  nm_uuid: string;
  name: string;
  ssid: string;
  bssid: string;
  gateway_mac: string;
  kind: string;
  interface: string;
  nm_metered: string;
  policy: Policy;
  metered: boolean;
  /** Hissa works here: metered, or policy watch. */
  active: boolean;
  since: string;
}

export interface HissaStatus {
  available: boolean;
  unavailable?: string;
  network: HissaNetwork;
  state: MeterState;
  reason?: string;
  session_started_at?: string;
  paused: boolean;
  profile: string;
  /** The profile a mode uses in place of the networks' own. */
  mode_profile?: string;
  session: Usage;
  today: Usage;
  /** Bytes in the billing cycle since cycle_start (YYYY-MM-DD). */
  cycle: number;
  cycle_start?: string;
}

export interface HissaApp {
  key: string;
  kind: string;
  name: string;
  session: Usage;
  today: Usage;
  spark: number[];
  /** Set for apps of the current session. */
  action?: RuleAction | 'essential';
  blocked?: number;
  /** Bytes both ways on the current network, as its caps count them. */
  day?: number;
  cycle?: number;
  /** The period whose cap blocks it now. */
  capped?: Period;
  /** The action holds for this session only. */
  once?: boolean;
}

export interface SavedNetwork {
  id: number;
  nm_uuid: string;
  name: string;
  ssid: string;
  bssid: string;
  gateway_mac: string;
  kind: string;
  metered_policy: Policy;
  /** 0 without a profile. */
  profile_id: number;
  /** The data plan, 0 without one, and the day its cycle starts. */
  cycle_cap_mb: number;
  cycle_start_day: number;
  last_seen_at: string;
  /** Why it looks like a phone's hotspot, then the answer; '' when it does not. */
  hotspot: string;
}

export interface HissaEvent {
  id: number;
  ts: string;
  type: string;
  /** '' when it is about the network. */
  key: string;
  name: string;
  network: string;
  detail: { period?: Period; used?: number; cap_mb?: number };
}

/** What topic "hissa" carries. */
export interface HissaLive {
  status: HissaStatus;
  apps?: HissaApp[];
  /** The waiting list changed. */
  deferred?: boolean;
}

/** Who waits, as hearth-netd says it. */
export interface DeferSource {
  source: string;
  state: string;
}

/** One row of the waiting list; ref is "<action> <target>" for Docker. */
export interface Deferred {
  id: number;
  source: string;
  ref: string;
  state: string;
  error?: string;
  released_at?: string;
}

export interface DeferredReply {
  active: boolean;
  sources: DeferSource[];
  rows: Deferred[];
  flatpak_after: boolean;
}

const pick = (known: readonly string[], base: string, v: string, other: MessageKey): MessageKey =>
  known.includes(v) ? (`${base}${v}` as MessageKey) : other;

export const deferTitle = (source: string): MessageKey =>
  pick(['apt', 'snap', 'software', 'docker', 'flatpak', 'sayl'], 'hissa.defer.source.', source, 'hissa.defer.source.other');

export const stateLabel = (state: string): MessageKey =>
  pick(['held', 'free', 'failed', 'waiting', 'running', 'released', 'cancelled'], 'hissa.defer.state.', state, 'hissa.defer.state.waiting');

/** What a queued download is for: "image/pull nginx:1" is "nginx:1". */
export const downloadName = (d: Deferred): string => d.ref.slice(d.ref.indexOf(' ') + 1);

/** The app keys to allow once, for a source that is blocked and not stopped. */
export const freeable = (s: DeferSource): string[] =>
  s.state !== 'held'
    ? []
    : s.source === 'docker'
      ? ['unit:docker.service']
      : s.source === 'software'
        ? ['unit:packagekit.service', 'unit:flatpak-system-helper.service']
        : [];

export const total = (u: Usage | undefined): number => (u ? u.in + u.out : 0);

/** The status strip shows Hissa only while it is metering or should be:
 *  paused counts only on a network that is metered. */
export const showInStrip = (s: HissaStatus | null): boolean =>
  s !== null &&
  s.available &&
  (s.state === 'metering' || s.state === 'degraded' || (s.state === 'paused' && s.network.active));

export const MB = 1_000_000;

/** Bytes per minute lately: the mean of the last five minutes. */
export function burn(spark: readonly number[]): number {
  const last = spark.slice(-5);
  return last.length === 0 ? 0 : last.reduce((a, b) => a + b, 0) / last.length;
}

/** Minutes until used reaches the cap at this pace: 0 once it has, null
 *  without a cap or a pace, or when it is more than 30 days off. */
export function minutesLeft(used: number, capMB: number, perMinute: number): number | null {
  if (capMB <= 0) return null;
  const left = capMB * MB - used;
  if (left <= 0) return 0;
  if (perMinute <= 0) return null;
  const m = left / perMinute;
  return m > 30 * 24 * 60 ? null : m;
}

const PERIODS: readonly Period[] = ['session', 'day', 'cycle'];
const usedIn = (a: HissaApp, p: Period): number => (p === 'session' ? total(a.session) : (a[p] ?? 0));

/** An app's caps that are set, with what it used of each. */
export const caps = (a: HissaApp, r: Limits | undefined): { period: Period; used: number; cap: number }[] =>
  PERIODS.map((p) => ({ period: p, used: usedIn(a, p), cap: r?.[`${p}_mb`] ?? 0 })).filter((c) => c.cap > 0);

/** Minutes until the first of its caps, at its pace; null if none nears.
 *  A session or day may end first: this says only what the pace gives. */
export function firstCap(a: HissaApp, r: Limits | undefined): number | null {
  const pace = burn(a.spark);
  const all = caps(a, r)
    .map((c) => minutesLeft(c.used, c.cap, pace))
    .filter((m) => m !== null);
  return all.length === 0 ? null : Math.min(...all);
}

/** Apps this session blocked that the user has not decided about: no rule
 *  in the profile and no choice for the session. An event tells of one
 *  before the next flush lists it. */
export function undecided(
  p: HissaProfile | undefined,
  apps: readonly HissaApp[],
  events: readonly HissaEvent[],
  since: string | undefined,
): { key: string; name: string }[] {
  if (!p || p.default_action !== 'block' || !since) return [];
  const out = new Map<string, string>();
  const start = Date.parse(since);
  for (const e of events) if (e.type === 'unknown_app' && Date.parse(e.ts) >= start) out.set(e.key, e.name);
  for (const a of apps) {
    if (a.blocked && a.action === 'block') out.set(a.key, a.name);
    if (a.once || a.action === 'essential') out.delete(a.key);
  }
  for (const r of p.rules) out.delete(r.key);
  return [...out].map(([key, name]) => ({ key, name }));
}

const PERIOD_KEYS: Record<Period, MessageKey> = {
  session: 'hissa.period.session',
  day: 'hissa.period.day',
  cycle: 'hissa.period.cycle',
};
export const periodKey = (p: string | undefined): MessageKey =>
  p !== undefined && Object.hasOwn(PERIOD_KEYS, p) ? PERIOD_KEYS[p as Period] : 'hissa.period.session';

const EVENTS: Record<string, MessageKey> = {
  cap_near: 'hissa.event.cap_near',
  cap_reached: 'hissa.event.cap_reached',
  unknown_app: 'hissa.event.unknown_app',
  network_switch: 'hissa.event.network_switch',
  deferred: 'hissa.event.deferred',
  released: 'hissa.event.released',
};
export const eventKey = (e: HissaEvent): MessageKey => {
  if (e.key === '' && e.type === 'cap_near') return 'hissa.event.plan_near';
  if (e.key === '' && e.type === 'cap_reached') return 'hissa.event.plan_reached';
  return Object.hasOwn(EVENTS, e.type) ? (EVENTS[e.type] as MessageKey) : 'hissa.event.other';
};

/** Whether a network with this profile can lose traffic. */
export const canBlock = (p: HissaProfile): boolean =>
  p.default_action === 'block' || p.rules.some((r) => r.action === 'block');

/** The app's own rule in a profile, or 'default'. */
export const ruleFor = (p: HissaProfile, key: string): RuleAction | 'default' =>
  p.rules.find((r) => r.key === key)?.action ?? 'default';

export const usersOf = <N extends { profile_id: number }>(networks: readonly N[], id: number): N[] =>
  networks.filter((n) => n.profile_id === id);

/** profiles with p put in or replaced, by name. */
export const withProfile = (profiles: readonly HissaProfile[], p: HissaProfile): HissaProfile[] =>
  [...profiles.filter((x) => x.id !== p.id), p].sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);

// Two keys stand for more than one app, so they get a name of their own.
const SPECIAL: Record<string, MessageKey> = {
  unknown: 'hissa.app.unknown',
  'docker:forwarded': 'hissa.app.forwarded',
};
export const specialKey = (key: string): MessageKey | undefined =>
  Object.hasOwn(SPECIAL, key) ? SPECIAL[key] : undefined;

/** Apps a rule can be added for: every one seen today or named in another
 *  profile, and the two shared ones, without those p already has. */
export function addable(
  p: HissaProfile,
  apps: readonly HissaApp[],
  profiles: readonly HissaProfile[],
): { key: string; name: string }[] {
  const out = new Map<string, string>(Object.keys(SPECIAL).map((k) => [k, k]));
  for (const a of apps) if (a.action !== 'essential') out.set(a.key, a.name);
  for (const r of profiles.flatMap((x) => x.rules)) if (!out.has(r.key)) out.set(r.key, r.name);
  for (const r of p.rules) out.delete(r.key);
  return [...out].map(([key, name]) => ({ key, name })).sort((a, b) => a.name.localeCompare(b.name));
}

const STATES: Record<MeterState, MessageKey> = {
  unmetered: 'hissa.state.unmetered',
  metering: 'hissa.state.metering',
  degraded: 'hissa.state.degraded',
  paused: 'hissa.state.paused',
};
export const stateKey = (s: string, metered = true): MessageKey =>
  s === 'metering' && !metered ? 'hissa.state.counting' : Object.hasOwn(STATES, s) ? STATES[s as MeterState] : 'hissa.state.unmetered';

const KINDS: Record<string, MessageKey> = {
  desktop: 'hissa.kind.desktop',
  flatpak: 'hissa.kind.flatpak',
  snap: 'hissa.kind.snap',
  unit: 'hissa.kind.unit',
  docker: 'hissa.kind.docker',
  cmd: 'hissa.kind.cmd',
  unknown: 'hissa.kind.unknown',
};
export const kindKey = (k: string): MessageKey =>
  Object.hasOwn(KINDS, k) ? (KINDS[k] as MessageKey) : 'hissa.kind.unknown';

const NETS: Record<string, MessageKey> = {
  wifi: 'hissa.net.wifi',
  ethernet: 'hissa.net.ethernet',
  'usb-tether': 'hissa.net.usb-tether',
  mobile: 'hissa.net.mobile',
};
export const netKindKey = (k: string): MessageKey =>
  Object.hasOwn(NETS, k) ? (NETS[k] as MessageKey) : 'hissa.net.other';

const POLICY_KEYS: Record<Policy, MessageKey> = {
  watch: 'hissa.policy.watch',
  auto: 'hissa.policy.auto',
  always: 'hissa.policy.always',
  never: 'hissa.policy.never',
};
export const policyKey = (p: string): MessageKey =>
  Object.hasOwn(POLICY_KEYS, p) ? POLICY_KEYS[p as Policy] : 'hissa.policy.auto';

const UNAVAILABLE: Record<string, MessageKey> = {
  unavailable: 'helpers.reason.unavailable',
  not_permitted: 'helpers.reason.not_permitted',
  timeout: 'helpers.reason.timeout',
  bad_reply: 'helpers.reason.bad_reply',
};
export const unavailableKey = (code?: string): MessageKey =>
  (code !== undefined && Object.hasOwn(UNAVAILABLE, code) && UNAVAILABLE[code]) || 'helpers.reason.other';

/** A row's label: the network name, else its SSID, else its uuid's start. */
export const networkLabel = (n: { name: string; ssid: string; nm_uuid: string }): string =>
  n.name || n.ssid || n.nm_uuid.slice(0, 8);

/** One SVG path through values (oldest first), scaled to w × h with at
 *  least floor at the top; '' for fewer than two points. */
export function sparkLine(values: readonly number[], w: number, h: number, floor = 1): string {
  if (values.length < 2) return '';
  const top = Math.max(floor, ...values);
  const step = w / (values.length - 1);
  return values
    .map((v, i) => {
      const x = Math.round(i * step * 10) / 10;
      const y = Math.round((h - 0.5 - (Math.max(0, v) / top) * (h - 1)) * 10) / 10;
      return `${i === 0 ? 'M' : 'L'}${x} ${y}`;
    })
    .join(' ');
}

/** Rows filtered by a search over name and key. */
export function filterApps(apps: readonly HissaApp[], q: string): HissaApp[] {
  const s = q.trim().toLowerCase();
  if (!s) return [...apps];
  return apps.filter((a) => a.name.toLowerCase().includes(s) || a.key.toLowerCase().includes(s));
}
