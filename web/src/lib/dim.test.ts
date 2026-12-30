import { describe, expect, it } from 'vitest';
import tokens from '../styles/tokens.css?raw';
import { coloursOf, contrast, dimFor, parseColour, type RGB } from './dim';

const pick = (name: string): RGB[] => [...tokens.matchAll(new RegExp(`${name}: (#[0-9a-f]{6});`, 'g'))].map((m) => parseColour(m[1] as string) as RGB);
const over = (p: RGB, page: RGB, a: number): RGB => p.map((c, i) => c * (1 - a) + (page[i] as number) * a) as unknown as RGB;

describe('dimming the background', () => {
  it('knows the contrast of black and white', () => expect(contrast([0, 0, 0], [255, 255, 255])).toBeCloseTo(21));

  it('leaves text readable on any picture, in both themes', () => {
    const noise = new Uint8ClampedArray(4 * 5000).map((_, i) => (i * 7919 + (i >> 3) * 104729) % 256);
    const pictures = [new Uint8ClampedArray([255, 255, 255, 255, 0, 0, 0, 255]), new Uint8ClampedArray([255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255]), noise];
    for (const theme of [0, 1]) {
      const [page, text, muted] = ['--bg', '--text', '--text-muted'].map((n) => pick(n)[theme] as RGB) as [RGB, RGB, RGB];
      for (const px of pictures) {
        const a = dimFor(coloursOf(px), page, [text, muted]);
        for (let i = 0; i < px.length; i += 4) {
          const under = over([px[i] as number, px[i + 1] as number, px[i + 2] as number], page, a);
          expect(contrast(text, under)).toBeGreaterThanOrEqual(4.5);
          expect(contrast(muted, under)).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  it('dims a picture like the page itself no more than half', () => {
    const page: RGB = [20, 18, 15];
    expect(dimFor([page], page, [[237, 230, 218]])).toBe(0.5);
  });
  it('reads colours', () => expect([parseColour('#0a0b0c'), parseColour('rgb(1, 2, 3)'), parseColour('red')]).toEqual([[10, 11, 12], [1, 2, 3], null]));
});
