import { describe, expect, it, vi } from 'vitest';
import { cardDiffers, cardPrinted, fullError, percent, setupParams, type List } from './full';

describe('full restore points', () => {
  it('writes the choices as the server reads them', () => {
    expect(setupParams({ on: true, auto: false, keep: 5, place: 'ab-1', binds: { 'var/lib/flatpak': false, opt: true } })).toEqual({
      on: 'true', auto: 'false', keep: '5', place: 'ab-1', binds: '+opt\n-var/lib/flatpak',
    });
    expect(setupParams({ on: false, auto: false, keep: 5, place: '', binds: {} }).binds).toBe('');
  });
  it('reads why a restore was refused', () => {
    expect(fullError('full_kernel_modules\n6.12.1')).toEqual({ kind: 'kernel_modules', detail: '6.12.1' });
    expect(fullError('something else')).toBeNull();
    expect(fullError('full_<b>')).toBeNull();
  });
  it('remembers what was printed and says what is different now', () => {
    const kept = new Map<string, string>();
    vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) });
    const card = { system: 'Debian 13', model: 'X1', uefi: true, hidden: true, seconds: 5, root_locked: true, beside: '/home/p' };
    const v = { card, menu: true } as unknown as List;
    expect(cardDiffers(v)).toEqual([]); // never printed
    cardPrinted(v);
    expect(cardDiffers({ ...v, card: { ...card, system: 'Debian 13.1' } })).toEqual([]);
    expect(cardDiffers({ ...v, card: { ...card, seconds: 0, beside: '/mnt/p' } })).toEqual(['menu', 'beside']);
    kept.set('hearth.rescueCard', 'not json');
    expect(cardDiffers(v)).toEqual([]);
    vi.unstubAllGlobals();
  });
  it('knows how far the work is', () => {
    expect(percent({ done: 1, total: 3 })).toBe(33);
    expect(percent({ done: 5, total: 0 })).toBe(0);
    expect(percent({ done: 9, total: 3 })).toBe(100);
  });
});
