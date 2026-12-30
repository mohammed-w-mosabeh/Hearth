import { describe, expect, it } from 'vitest';
import { guess, isNumber, nameOf, plainHttp, reachable, shown, step, tone, why } from './cards';
import { loadStrings } from './i18n';

const f = (format = '', rest = {}) => ({ label: 'x', path: '', format: format as never, ...rest });

describe('live cards', () => {
  it('shows a number in its unit', () => {
    expect(shown(f(), 1234567)).toBe('1,234,567');
    expect(shown(f(), 3.14159)).toBe('3.14');
    expect(shown(f('percent'), 4.25)).toBe('4.3%');
    expect(shown(f('percent'), 81.4)).toBe('81%');
    expect(shown(f('bytes'), 1536)).toBe('1.5 KiB');
    expect(shown(f('bitrate'), 1_250_000)).toBe('1.3 Mbit/s');
    expect(shown(f('duration'), 0.015)).toBe('15 ms');
    expect(shown(f('duration'), 5400)).toBe('1 h 30 min');
    expect(shown(f('date'), 1_800_000_000)).toMatch(/2027/);
    expect(shown(f('date'), 1_800_000_000_000)).toMatch(/2027/);
    expect(shown(f(), NaN)).toBe('–');
  });

  it('warns from a limit on, upwards or downwards', () => {
    expect([79, 80, 95].map((n) => tone(f('', { warn: 80, bad: 95 }), n))).toEqual(['', 'warn', 'bad']);
    expect([30, 20, 5].map((n) => tone(f('', { warn: 20, bad: 5, lower: true }), n))).toEqual(['', 'warn', 'bad']);
    expect(tone(f(), 1e9)).toBe('');
  });

  it('writes the path of a clicked value as hearthd reads it', () => {
    expect(step(step(step('', 'data'), 0), 'queue_size')).toBe('data[0].queue_size');
    expect(step('a', 'b.c')).toBe('a["b.c"]');
    expect(step('', '9 lives')).toBe('["9 lives"]');
    expect(['ok', '', 'a"b', 'a]b', 'a\u0000'].map(reachable)).toEqual([true, false, false, false, false]);
  });

  it('knows a number when it sees one, and what it may mean', () => {
    expect([1, '42', true, '7%', '2026-12-23T10:00:00Z'].every(isNumber)).toBe(true);
    expect(['', 'x', null, {}, '1.2.3'].some(isNumber)).toBe(false);
    expect([guess('used_percent', 4), guess('size', 5e6), guess('uptime', 9), guess('created_at', '2026-12-23T10:00:00Z'), guess('count', 3)]).toEqual(['percent', 'bytes', 'duration', 'date', '']);
    expect(nameOf('queueSize_total')).toBe('Queue size total');
  });

  it('warns about plain http outside this machine only', () => {
    expect(['http://nas.lan/', 'http://10.0.0.2:81'].every(plainHttp)).toBe(true);
    expect(['https://nas.lan/', 'http://localhost:1', 'http://127.0.0.1', 'http://[::1]:80/', 'x'].some(plainHttp)).toBe(false);
  });

  it('says why there is no number', async () => {
    await loadStrings('launchcards');
    expect(why({ reason: 'status', code: 502 })).toBe('The app answered with 502.');
    expect(why({ reason: 'cert_name' })).toContain('certificate');
    expect(why({ reason: 'something new' })).toBe('The app could not be read.');
  });
});
