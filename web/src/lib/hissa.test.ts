import { describe, expect, it } from 'vitest';
import {
  addable,
  burn,
  canBlock,
  caps,
  eventKey,
  filterApps,
  firstCap,
  kindKey,
  MB,
  minutesLeft,
  netKindKey,
  networkLabel,
  periodKey,
  POLICIES,
  policyKey,
  ruleFor,
  showInStrip,
  sparkLine,
  specialKey,
  stateKey,
  total,
  undecided,
  unavailableKey,
  usersOf,
  withProfile,
  type HissaApp,
  type HissaEvent,
  type HissaProfile,
  type HissaStatus,
  deferTitle,
  downloadName,
  freeable,
  stateLabel,
} from './hissa';
import en from './i18n/en.json';
import ar from './i18n/ar.json';

const status = (over: Partial<HissaStatus>): HissaStatus => ({
  available: true,
  network: {
    connected: true,
    nm_uuid: '3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d',
    name: 'Phone',
    ssid: 'Phone',
    bssid: '',
    gateway_mac: '',
    kind: 'wifi',
    interface: 'wlp2s0',
    nm_metered: 'guess-yes',
    policy: 'auto',
    metered: true,
    active: true,
    since: '',
  },
  state: 'metering',
  paused: false,
  profile: '',
  session: { in: 1, out: 2 },
  today: { in: 3, out: 4 },
  cycle: 0,
  ...over,
});

describe('hissa', () => {
  it('shows in the strip only while metering or degraded', () => {
    expect(showInStrip(null)).toBe(false);
    expect(showInStrip(status({}))).toBe(true);
    expect(showInStrip(status({ state: 'degraded' }))).toBe(true);
    expect(showInStrip(status({ state: 'unmetered' }))).toBe(false);
    expect(showInStrip(status({ available: false }))).toBe(false);
    const paused = status({ state: 'paused', paused: true });
    expect(showInStrip(paused)).toBe(true);
    expect(showInStrip({ ...paused, network: { ...paused.network, metered: false, active: false } })).toBe(false);
  });
  it('has a message for every state, kind, network kind, policy and reason, in both languages', () => {
    const keys = [
      ...['unmetered', 'metering', 'degraded', 'paused', 'x', '__proto__'].map((x) => stateKey(x)),
      ...['desktop', 'flatpak', 'snap', 'unit', 'docker', 'cmd', 'unknown', 'toString'].map(kindKey),
      ...['wifi', 'ethernet', 'usb-tether', 'mobile', 'other', ''].map(netKindKey),
      ...[...POLICIES, 'constructor'].map(policyKey),
      ...['unavailable', 'not_permitted', 'timeout', 'bad_reply', 'internal', undefined].map(unavailableKey),
    ];
    for (const k of keys) {
      expect(en).toHaveProperty([k]);
      expect(ar).toHaveProperty([k]);
    }
    expect(kindKey('toString')).toBe('hissa.kind.unknown');
  });
  it('adds up usage', () => {
    expect(total({ in: 5, out: 7 })).toBe(12);
    expect(total(undefined)).toBe(0);
  });
  it('labels a network', () => {
    expect(networkLabel({ name: 'Home', ssid: 'x', nm_uuid: 'u' })).toBe('Home');
    expect(networkLabel({ name: '', ssid: 'Cafe', nm_uuid: 'u' })).toBe('Cafe');
    expect(networkLabel({ name: '', ssid: '', nm_uuid: '3f6d1c2a-8b4e' })).toBe('3f6d1c2a');
  });
  it('draws a sparkline', () => {
    expect(sparkLine([], 64, 16)).toBe('');
    expect(sparkLine([5], 64, 16)).toBe('');
    expect(sparkLine([0, 10], 64, 16)).toBe('M0 15.5 L64 0.5');
    expect(sparkLine([0, 0], 64, 16)).toBe('M0 15.5 L64 15.5');
    expect(sparkLine([-3, 2], 10, 16, 4)).toBe('M0 15.5 L10 8');
  });
  it('filters apps', () => {
    const a = (key: string, name: string): HissaApp => ({
      key,
      kind: 'desktop',
      name,
      session: { in: 0, out: 0 },
      today: { in: 0, out: 0 },
      spark: [],
    });
    const apps = [a('desktop:firefox', 'Firefox'), a('docker:pihole', 'pihole')];
    expect(filterApps(apps, '').length).toBe(2);
    expect(filterApps(apps, 'FIRE').map((x) => x.key)).toEqual(['desktop:firefox']);
    expect(filterApps(apps, 'docker').map((x) => x.key)).toEqual(['docker:pihole']);
  });

  const profile = (over: Partial<HissaProfile>): HissaProfile => ({
    id: 1,
    name: 'Travel',
    default_action: 'allow',
    fail_mode: 'open',
    defer_updates: false,
    rules: [],
    ...over,
  });
  const none = { rate_kb: 0, session_mb: 0, day_mb: 0, cycle_mb: 0 };
  const fox = { key: 'desktop:firefox', kind: 'desktop', name: 'Firefox', ...none };

  it('knows which profiles can block', () => {
    expect(canBlock(profile({}))).toBe(false);
    expect(canBlock(profile({ default_action: 'block' }))).toBe(true);
    expect(canBlock(profile({ rules: [{ ...fox, action: 'allow' }] }))).toBe(false);
    expect(canBlock(profile({ rules: [{ ...fox, action: 'block' }] }))).toBe(true);
  });
  it('finds an app’s rule and a profile’s networks', () => {
    const p = profile({ rules: [{ ...fox, action: 'block' }] });
    expect(ruleFor(p, fox.key)).toBe('block');
    expect(ruleFor(p, 'unknown')).toBe('default');
    expect(usersOf([{ profile_id: 1 }, { profile_id: 0 }], 1).length).toBe(1);
  });
  it('puts a profile in its place', () => {
    const list = [profile({ id: 1, name: 'A' }), profile({ id: 2, name: 'C' })];
    expect(withProfile(list, profile({ id: 3, name: 'B' })).map((p) => p.id)).toEqual([1, 3, 2]);
    expect(withProfile(list, profile({ id: 1, name: 'Z' })).map((p) => p.name)).toEqual(['C', 'Z']);
  });
  it('offers apps without a rule, never essentials', () => {
    const zero = { in: 0, out: 0 };
    const a = (key: string, action?: HissaApp['action']): HissaApp => ({
      key,
      kind: 'unit',
      name: key,
      session: zero,
      today: zero,
      spark: [],
      ...(action ? { action } : {}),
    });
    const p = profile({ rules: [{ ...fox, action: 'block' }] });
    const other = profile({ id: 2, rules: [{ key: 'cmd:curl', kind: 'cmd', name: 'curl', action: 'allow', ...none }] });
    const keys = addable(p, [a(fox.key), a('unit:cups'), a('unit:systemd-resolved', 'essential')], [p, other]).map((x) => x.key);
    expect(keys.sort()).toEqual(['cmd:curl', 'docker:forwarded', 'unit:cups', 'unknown']);
  });
  it('names the shared keys in both languages', () => {
    for (const k of ['unknown', 'docker:forwarded']) {
      expect(en).toHaveProperty([specialKey(k) ?? '']);
      expect(ar).toHaveProperty([specialKey(k) ?? '']);
    }
    expect(specialKey('constructor')).toBeUndefined();
  });

  const app = (over: Partial<HissaApp>): HissaApp => ({
    ...fox,
    session: { in: 0, out: 0 },
    today: { in: 0, out: 0 },
    spark: [],
    ...over,
  });
  it('forecasts from the last five minutes', () => {
    expect(burn([])).toBe(0);
    expect(burn([900, 1, 2, 3, 4, 5])).toBe(3);
    expect(burn([4])).toBe(4);
    expect(minutesLeft(40 * MB, 50, 2 * MB)).toBe(5);
    expect(minutesLeft(50 * MB, 50, 2 * MB)).toBe(0);
    expect(minutesLeft(0, 0, 5)).toBeNull(); // no cap
    expect(minutesLeft(0, 50, 0)).toBeNull(); // no traffic
    expect(minutesLeft(0, 10_000, 1)).toBeNull(); // years away
  });
  it('finds the cap an app reaches first', () => {
    const a = app({ session: { in: 10 * MB, out: 0 }, day: 80 * MB, cycle: 100 * MB, spark: [MB, MB] });
    const r = { ...none, session_mb: 50, day_mb: 100, cycle_mb: 5000 };
    expect(caps(a, r).map((c) => [c.period, c.used / MB, c.cap])).toEqual([
      ['session', 10, 50],
      ['day', 80, 100],
      ['cycle', 100, 5000],
    ]);
    expect(firstCap(a, r)).toBe(20);
    expect(firstCap(a, none)).toBeNull();
    expect(firstCap(a, undefined)).toBeNull();
    expect(firstCap(app({}), r)).toBeNull();
  });
  it('asks once about each app stopped by the default', () => {
    const p = profile({ default_action: 'block', rules: [{ ...fox, action: 'block' }] });
    const since = '2026-12-21T08:00:00Z';
    const ev = (key: string, ts: string, type = 'unknown_app'): HissaEvent => ({ id: 1, ts, type, key, name: key, network: 'Phone', detail: {} });
    const apps = [
      app({ blocked: 9, action: 'block' }), // has a rule
      app({ key: 'desktop:steam', name: 'Steam', blocked: 9, action: 'block' }),
      app({ key: 'desktop:zoom', name: 'Zoom', blocked: 9, action: 'allow', once: true }),
      app({ key: 'desktop:slack', name: 'Slack', action: 'block' }), // sent nothing
    ];
    const events = [
      ev('desktop:discord', '2026-12-21T09:00:00Z'),
      ev('desktop:steam', '2026-12-21T09:00:00Z'),
      ev('desktop:zoom', '2026-12-21T09:00:00Z'),
      ev('desktop:old', '2026-12-20T09:00:00Z'),
      ev('desktop:cap', '2026-12-21T09:00:00Z', 'cap_near'),
    ];
    expect(undecided(p, apps, events, since)).toEqual([
      { key: 'desktop:discord', name: 'desktop:discord' },
      { key: 'desktop:steam', name: 'Steam' },
    ]);
    expect(undecided(profile({}), apps, events, since)).toEqual([]);
    expect(undecided(p, apps, events, undefined)).toEqual([]);
    expect(undecided(undefined, apps, events, since)).toEqual([]);
  });
  it('names events and periods in both languages', () => {
    const e = (type: string, key = 'desktop:a'): HissaEvent => ({ id: 1, ts: '', type, key, name: '', network: '', detail: {} });
    const keys = [
      ...['cap_near', 'cap_reached', 'unknown_app', 'network_switch', 'constructor'].map((x) => eventKey(e(x))),
      ...['cap_near', 'cap_reached'].map((x) => eventKey(e(x, ''))),
      ...['session', 'day', 'cycle', 'toString', undefined].map(periodKey),
    ];
    for (const k of keys) {
      expect(en).toHaveProperty([k]);
      expect(ar).toHaveProperty([k]);
    }
    expect(eventKey(e('cap_near', ''))).toBe('hissa.event.plan_near');
  });

  it('names what waits and what may be let through', () => {
    const d = { id: 1, source: 'docker', ref: 'image/pull ghcr.io/a/b:1', state: 'waiting' };
    expect(downloadName(d)).toBe('ghcr.io/a/b:1');
    expect(freeable({ source: 'docker', state: 'held' })).toEqual(['unit:docker.service']);
    expect(freeable({ source: 'software', state: 'held' })).toHaveLength(2);
    expect(freeable({ source: 'docker', state: 'free' })).toEqual([]);
    expect(freeable({ source: 'apt', state: 'held' })).toEqual([]);
    for (const l of [en, ar] as Record<string, string>[]) {
      for (const x of ['apt', 'snap', 'software', 'docker', 'flatpak', 'sayl', 'new']) expect(l[deferTitle(x)]).toBeTruthy();
      for (const x of ['held', 'free', 'failed', 'waiting', 'running', 'released', 'cancelled', 'new']) expect(l[stateLabel(x)]).toBeTruthy();
    }
  });
});

it('says that a watched network is counted, not metered', () => {
  const s = status({ state: 'metering' });
  const watched = status({ state: 'paused', network: { ...s.network, policy: 'watch', metered: false } });
  expect(stateKey('metering', false)).toBe('hissa.state.counting');
  expect(stateKey('paused', false)).toBe('hissa.state.paused');
  expect(policyKey('watch')).toBe('hissa.policy.watch');
  expect(showInStrip(watched)).toBe(true);
  expect(showInStrip({ ...watched, network: { ...watched.network, active: false } })).toBe(false);
});
