// How much the picture behind the Launcher is dimmed: as little as leaves
// all text on it readable, whatever is under a letter.

export type RGB = readonly [number, number, number];

const linear = (c: number): number => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
const luminance = ([r, g, b]: RGB): number => 0.2126 * linear(r / 255) + 0.7152 * linear(g / 255) + 0.0722 * linear(b / 255);

/** The WCAG contrast of two colours, 1 to 21. */
export function contrast(a: RGB, b: RGB): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

const mix = (p: RGB, over: RGB, alpha: number): RGB => [0, 1, 2].map((i) => (p[i] as number) * (1 - alpha) + (over[i] as number) * alpha) as unknown as RGB;

/** The colours of a picture's pixels (RGBA bytes), four bits a channel. The
 *  two ends of each step count, so no real colour is worse than these. */
export function coloursOf(rgba: Uint8ClampedArray): RGB[] {
  const seen = new Set<number>();
  for (let i = 0; i + 3 < rgba.length; i += 4) seen.add((((rgba[i] as number) >> 4) << 8) | (((rgba[i + 1] as number) >> 4) << 4) | ((rgba[i + 2] as number) >> 4));
  return [...seen].flatMap((c): RGB[] => {
    const low: RGB = [(c >> 8) << 4, ((c >> 4) & 15) << 4, (c & 15) << 4];
    return [low, [low[0] + 15, low[1] + 15, low[2] + 15]];
  });
}

/** How opaque a layer of the page's colour must be (0.5 to 1, in hundredths)
 *  so that each text colour reaches min on every colour of the picture. */
export function dimFor(colours: readonly RGB[], page: RGB, texts: readonly RGB[], min = 4.5): number {
  const ok = (alpha: number): boolean => colours.every((c) => {
    const under = mix(c, page, alpha);
    return texts.every((x) => contrast(x, under) >= min);
  });
  let [low, high] = [50, 100];
  while (low < high) {
    const mid = (low + high) >> 1;
    if (ok(mid / 100)) high = mid;
    else low = mid + 1;
  }
  return low / 100;
}

/** "#14120f" or "rgb(20, 18, 15)". */
export function parseColour(s: string): RGB | null {
  const hex = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(s.trim());
  if (hex) return [1, 2, 3].map((i) => parseInt(hex[i] as string, 16)) as unknown as RGB;
  const rgb = /^rgba?\((\d+)[, ]+(\d+)[, ]+(\d+)/.exec(s.trim());
  return rgb ? ([1, 2, 3].map((i) => Number(rgb[i])) as unknown as RGB) : null;
}
