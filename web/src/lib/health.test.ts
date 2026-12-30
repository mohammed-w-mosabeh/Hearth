import { describe, expect, it } from 'vitest';
import type { AlertEvent } from './alerts';
import { FEED_SOURCES, MAX_SNOOZED, RULES, SNOOZE_MS, collect, queue, readSnoozed, score, severity, snooze, unchecked, type Item, type Source } from './health';
import en from './i18n/en.json';
import type { Report } from './security';
import type { Unit } from './services';

const unit = (name: string, active: string): Unit => ({
  name,
  scope: 'system',
  load: 'loaded',
  active,
  sub: active,
});

const alert = (id: number, severity: AlertEvent['severity'], ended?: number): AlertEvent => ({
  id,
  rule_id: 1,
  rule_name: 'Hot',
  metric: 'temp',
  instance: 'cpu',
  severity,
  op: '>',
  threshold: 80,
  value: 90,
  peak: 91,
  started_at: 1,
  ...(ended === undefined ? {} : { ended_at: ended }),
  notified: false,
});

const security = (
  findings: {
    id: string;
    code: string;
    severity?: 'info' | 'warning' | 'critical';
    subject?: string;
  }[],
): Report => ({
  time: 1,
  counts: {},
  cves: { installed: false, list: [], fixed: 0, remote: 0 },
  checks: [...new Set(findings.map((f) => f.id))].map((id) => ({
    id,
    status: 'warning',
    findings: findings
      .filter((f) => f.id === id)
      .map((f) => ({
        code: f.code,
        severity: f.severity ?? 'warning',
        ...(f.subject === undefined ? {} : { subject: f.subject }),
      })),
  })),
});

const item = (id: string, source: Item['source']): Item => ({
  id,
  source,
  subject: id,
  action: { kind: 'open', route: 'home' },
});

describe('health', () => {
  it('is 100 with nothing to report', () => {
    expect(score(collect({ units: [], alerts: [] }))).toEqual({
      score: 100,
      deductions: [],
    });
  });

  it('collects every source', () => {
    const items = collect({
      units: [unit('a.service', 'failed'), unit('b.service', 'active')],
      alerts: [alert(1, 'critical'), alert(2, 'warning', 5), alert(3, 'info')],
      security: security([
        {
          id: 'updates',
          code: 'updates.security',
          severity: 'critical',
          subject: '4',
        },
        {
          id: 'updates',
          code: 'updates.other',
          severity: 'info',
          subject: '9',
        },
        { id: 'listeners', code: 'listener.exposed', subject: 'tcp 22' },
        { id: 'restart', code: 'restart.services', severity: 'info' },
      ]),
      forecasts: {
        disks: [
          { mount: '/', days: 3, per_day: 1, window_days: 7 },
          { mount: '/home', days: 30, per_day: 1, window_days: 7 },
        ],
        batteries: {},
      },
      smart: {
        status: 'ok',
        disks: [
          {
            device: 'sda',
            model: 'X',
            supported: true,
            failing: true,
            testing: false,
          },
        ],
      },
      lynis: {
        installed: true,
        schedule: 'off',
        running: false,
        history: [
          { time: 9, index: 60, warnings: 0, suggestions: 0 },
          { time: 8, index: 70, warnings: 0, suggestions: 0 },
        ],
      },
    });
    expect(items.map((i) => [i.id, i.source, i.subject])).toEqual([
      ['unit:system/a.service', 'unit', 'a.service'],
      ['alert:1', 'alert.critical', 'Hot (cpu)'],
      ['alert:3', 'alert.info', 'Hot (cpu)'],
      ['updates.security', 'updates', '4'],
      ['listener:tcp 22', 'listener', 'tcp 22'],
      ['restart', 'restart', 'services'],
      ['forecast:/', 'forecast', '/'],
      ['smart:sda', 'smart', 'sda (X)'],
      ['lynis:9', 'lynis', '70 → 60'],
    ]);
    expect(items[0]?.action).toEqual({
      kind: 'unit',
      unit: unit('a.service', 'failed'),
    });
    // 10 + 15 + 0 + 15 + 5 + 5 + 15 + 25 + 10
    expect(score(items).score).toBe(0);
  });

  it('weighs a failed test more than a late proof, and a service that is down as itself', () => {
    const items = collect({
      backups: { items: [{ backup: 'a', name: 'Home', kind: 'unproven' }, { backup: 'b', name: 'Photos', kind: 'broken' }, { backup: 'c', name: 'Mail', kind: 'overdue' }] },
      alerts: [{ id: 7, metric: 'service.down', instance: 'NAS', rule_name: 'Service down', severity: 'warning', started_at: 1, value: 1 } as never],
    } as never);
    expect(items.map((i) => [i.source, i.subject, severity(i.source)])).toEqual([['service', 'NAS', 'warning'], ['proof', 'Home', 'warning'], ['test', 'Photos', 'failed'], ['fileBackup', 'Mail', 'warning']]);
    expect(items[0]?.action).toEqual({ kind: 'open', route: 'launcher' });
    expect(score(items).score).toBe(50); // 10 + 10 + 20 + 10
  });

  it('does not count a listener behind a firewall', () => {
    expect(
      collect({
        security: security([
          {
            id: 'listeners',
            code: 'listener.exposed',
            severity: 'info',
            subject: 'tcp 22',
          },
        ]),
      }),
    ).toEqual([]);
  });

  it('caps each source and never goes below 0', () => {
    const units = Array.from({ length: 9 }, (_, i) => item(`unit:${i}`, 'unit'));
    const r = score(units);
    expect(r).toEqual({
      score: 100 - RULES.unit.cap,
      deductions: [{ source: 'unit', count: 9, points: RULES.unit.cap }],
    });
    const smart = Array.from({ length: 9 }, (_, i) => item(`smart:${i}`, 'smart'));
    expect(score([...units, ...smart, item('u', 'updates'), item('f', 'forecast'), item('g', 'forecast')]).score).toBe(0);
  });

  it('counts unhealthy apps, failed backups and found updates', () => {
    const last = (ok: boolean) => ({ at: '2026-11-06T03:00:00Z', scheduled: true, ok });
    const items = collect({
      apps: [
        { name: 'cloud', state: 'partial', unhealthy: ['cloud-db-1'], backup: last(false), updates: ['web'], scheduled: true },
        { name: 'wiki', state: 'running', unhealthy: [], backup: last(true), updates: [], scheduled: false },
        { name: 'new', state: 'stopped', unhealthy: [], backup: null, updates: [], scheduled: false },
      ],
    });
    expect(items.map((i) => [i.id, i.source, i.subject])).toEqual([
      ['app:cloud', 'app', 'cloud (cloud-db-1)'],
      ['backup:cloud:2026-11-06T03:00:00Z', 'backup', 'cloud'],
      ['update:cloud', 'appUpdate', 'cloud (web)'],
    ]);
    expect(items.every((i) => i.action.kind === 'open' && i.action.route === 'stacks')).toBe(true);
    // 10 + 15 + 5
    expect(score(items).score).toBe(70);
    expect(unchecked({ apps: null })).toEqual(['apps']);
    // Every id passes the server's home.snoozed check (internal/api/settings.go).
    for (const i of items) expect(i.id).toMatch(/^[a-z][a-z.]{0,31}:/);
  });

  it('lists what it could not read', () => {
    expect(unchecked({ units: null, alerts: [], security: undefined })).toEqual(['units']);
  });

  it('a rising hardening index deducts nothing', () => {
    const history = [
      { time: 9, index: 70, warnings: 0, suggestions: 0 },
      { time: 8, index: 60, warnings: 0, suggestions: 0 },
    ];
    expect(
      collect({
        lynis: { installed: true, schedule: 'off', running: false, history },
      }),
    ).toEqual([]);
  });
});

describe('needs attention', () => {
  const now = 1_000_000;

  it('puts the most serious first and hides what is snoozed', () => {
    const items = [item('r', 'restart'), item('l', 'listener'), item('u', 'unit'), item('v', 'unit')];
    expect(queue(items, {}, now).map((i) => i.id)).toEqual(['u', 'v', 'l', 'r']);
    expect(queue(items, { u: now + 1, l: now - 1 }, now).map((i) => i.id)).toEqual(['v', 'l', 'r']);
  });

  it('snoozes for 24 h and drops what has ended', () => {
    expect(snooze({ old: now - 1, kept: now + 5 }, 'x', now)).toEqual({
      kept: now + 5,
      x: now + SNOOZE_MS,
    });
  });

  it('keeps at most the allowed number', () => {
    let s = {};
    for (let i = 0; i < MAX_SNOOZED + 5; i++) s = snooze(s, `id${i}`, now + i);
    const ids = Object.keys(s);
    expect(ids).toHaveLength(MAX_SNOOZED);
    expect(ids).not.toContain('id0');
    expect(ids).toContain(`id${MAX_SNOOZED + 4}`);
  });

  it('reads only a well-formed stored value', () => {
    expect(readSnoozed(null, now)).toEqual({});
    expect(readSnoozed({ until: [1] }, now)).toEqual({});
    expect(readSnoozed({ until: { a: now + 1, b: 'x', c: 1.5, d: now - 1 } }, now)).toEqual({ a: now + 1 });
  });
});

describe('health strings and mode approvals', () => {
  it('has a label and an item text for every source and feed', () => {
    const keys = en as Record<string, string>;
    for (const source of Object.keys(RULES) as Source[]) {
      expect(keys).toHaveProperty([`health.src.${source}`]);
      if (!source.startsWith('alert.') && source !== 'restart') expect(keys).toHaveProperty([`health.item.${source}`]);
    }
    for (const feed of Object.keys(FEED_SOURCES)) expect(keys).toHaveProperty([`health.feed.${feed}`]);
    expect(keys).toHaveProperty(['health.open.modes']);
  });
  it('lists a waiting approval without lowering the score', () => {
    const items = collect({ modes: [{ id: 7, mode: 'battery', name: 'Battery', reason: 'battery' }, { id: 8, mode: 'gone', name: '', reason: 'wifi' }] });
    expect(items.map((i) => [i.id, i.subject])).toEqual([
      ['approval:7', 'Battery'],
      ['approval:8', 'gone'],
    ]);
    expect(items[0]?.action).toEqual({ kind: 'open', route: 'modes' });
    expect(score(items).score).toBe(100);
    expect(unchecked({ modes: null })).toEqual(['modes']);
  });
  it('lists an automation approval apart, opening the Automations page', () => {
    const items = collect({ automations: [{ id: 3, automation_id: 9, name: 'Heat' }] });
    expect(items.map((i) => [i.id, i.source, i.subject])).toEqual([['auto-approval:3', 'autoApproval', 'Heat']]);
    expect(items[0]?.action).toEqual({ kind: 'open', route: 'automations' });
    expect(score(items).score).toBe(100);
  });
});

describe('disk space on Home', () => {
  const mount = (path: string, used: number, rebuild: number) => ({ path, size: 100e9, used, free: 100e9 - used, reclaim: { rebuild } });
  it('lists a full disk with something to clean, and leaves the score alone', () => {
    const items = collect({ space: { mounts: [mount('/', 95e9, 14e9), mount('/home', 80e9, 14e9), mount('/boot', 95e9, 5e6)] } as never });
    expect(items).toEqual([{ id: 'space:/', source: 'space', subject: '/', size: '14 GB', action: { kind: 'open', route: 'fusha', q: 'review' } }]);
    expect(score(items).score).toBe(100);
  });
});

describe('Tailscale on Home', () => {
  it('puts what the whole internet can open first, and an ending sign-in below', () => {
    const items = collect({ tailnet: { items: [{ kind: 'expires', at: 5 }, { kind: 'public', n: 2 }] } });
    expect(items.map((i) => [i.id, i.source, i.subject])).toEqual([['tail:expires:5', 'tailKey', ''], ['funnel:2', 'funnel', '2']]);
    expect(queue(items, {}, 0)[0]?.source).toBe('funnel');
    expect(score(items).score).toBe(80);
    expect(unchecked({ tailnet: null })).toEqual(['tailnet']);
  });
});
