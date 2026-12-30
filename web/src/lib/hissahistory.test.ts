import { describe, expect, it } from 'vitest';
import { fillDays } from './hissahistory';

describe('fillDays', () => {
  it('names every day of the cycle once, over a month end', () => {
    const d = fillDays({ from: '2027-01-31', to: '2027-03-01', days: [{ day: '2027-02-28', in: 5, out: 1 }] });
    expect(d).toHaveLength(30);
    expect(d[0]).toEqual({ day: '2027-01-31', in: 0, out: 0 });
    expect(d[28]).toEqual({ day: '2027-02-28', in: 5, out: 1 });
    expect(new Set(d.map((x) => x.day)).size).toBe(30);
  });

  it('ends on dates that make no sense', () => {
    expect(fillDays({ from: 'x', to: 'y', days: [] })).toEqual([]);
    expect(fillDays({ from: '0001-01-01', to: '2027-01-01', days: [] })).toHaveLength(62);
  });
});
