// QR codes for short addresses (ISO/IEC 18004): byte mode, error correction
// level M, versions 1 to 10. Written for Hearth so that no library is needed.

/** Per version: error correction words of a block, then [blocks, data words]. */
const BLOCKS: readonly (readonly [number, ...(readonly [number, number])[]])[] = [
  [10, [1, 16]], [16, [1, 28]], [26, [1, 44]], [18, [2, 32]], [24, [2, 43]], [16, [4, 27]], [18, [4, 31]],
  [22, [2, 38], [2, 39]], [22, [3, 36], [2, 37]], [26, [4, 43], [1, 44]],
];
const ALIGN: readonly (readonly number[])[] = [[], [6, 18], [6, 22], [6, 26], [6, 30], [6, 34], [6, 22, 38], [6, 24, 42], [6, 26, 46], [6, 28, 50]];

const EXP = new Uint8Array(512);
const LOG = new Uint8Array(256);
for (let i = 0, x = 1; i < 255; i++) {
  EXP[i] = EXP[i + 255] = x;
  LOG[x] = i;
  x = (x << 1) ^ (x & 0x80 ? 0x11d : 0);
}
const at = (a: ArrayLike<number>, i: number): number => a[i] ?? 0;
const mul = (a: number, b: number): number => (a && b ? at(EXP, at(LOG, a) + at(LOG, b)) : 0);

function correction(data: number[], n: number): number[] {
  let gen = [1];
  for (let i = 0; i < n; i++) {
    const next = [...gen, 0];
    gen.forEach((g, j) => (next[j + 1] = at(next, j + 1) ^ mul(g, at(EXP, i))));
    gen = next;
  }
  const rest = [...data, ...Array<number>(n).fill(0)];
  for (let i = 0; i < data.length; i++) {
    const f = at(rest, i);
    if (f) gen.forEach((g, j) => (rest[i + j] = at(rest, i + j) ^ mul(g, f)));
  }
  return rest.slice(data.length);
}

/** The remainder of the check bits of the format and version fields. */
function check(value: number, poly: number, bits: number): number {
  let r = value << bits;
  for (let i = 31; i >= bits; i--) if (r & (1 << i)) r ^= poly << (i - bits);
  return (value << bits) | r;
}

const MASKS: readonly ((r: number, c: number) => boolean)[] = [
  (r, c) => (r + c) % 2 === 0, (r) => r % 2 === 0, (_, c) => c % 3 === 0, (r, c) => (r + c) % 3 === 0, (r, c) => (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0,
  (r, c) => ((r * c) % 2) + ((r * c) % 3) === 0, (r, c) => (((r * c) % 2) + ((r * c) % 3)) % 2 === 0, (r, c) => (((r + c) % 2) + ((r * c) % 3)) % 2 === 0,
];

function words(bytes: Uint8Array, version: number): number[] {
  const [ec, ...groups] = BLOCKS[version - 1] ?? [0];
  const total = groups.reduce((n, [b, d]) => n + b * d, 0);
  const bits: number[] = [];
  const put = (v: number, n: number): void => {
    for (let i = n - 1; i >= 0; i--) bits.push((v >> i) & 1);
  };
  put(4, 4);
  put(bytes.length, version < 10 ? 8 : 16);
  bytes.forEach((b) => put(b, 8));
  put(0, Math.min(4, total * 8 - bits.length));
  while (bits.length % 8) bits.push(0);
  for (let i = 0; bits.length < total * 8; i++) put(i % 2 ? 0x11 : 0xec, 8);
  const data = Array.from({ length: total }, (_, i) => bits.slice(i * 8, i * 8 + 8).reduce((v, b) => v * 2 + b, 0));
  const blocks: number[][] = [];
  for (const [b, d] of groups) for (let i = 0; i < b; i++) blocks.push(data.splice(0, d));
  const out: number[] = [];
  const weave = (list: number[][]): void => {
    for (let i = 0; i < Math.max(...list.map((l) => l.length)); i++) for (const l of list) if (i < l.length) out.push(at(l, i));
  };
  weave(blocks);
  weave(blocks.map((b) => correction(b, ec)));
  return out;
}

function penalty(m: boolean[][]): number {
  const n = m.length;
  let sum = 0;
  let dark = 0;
  const lines = [...m, ...m.map((_, c) => m.map((row) => row[c] ?? false))];
  for (const line of lines) {
    for (let i = 0; i < n; ) {
      let j = i;
      while (j < n && line[j] === line[i]) j++;
      if (j - i >= 5) sum += j - i - 2;
      i = j;
    }
    const s = line.map(Number).join('');
    for (let i = 0; i + 11 <= n; i++) if (['10111010000', '00001011101'].includes(s.slice(i, i + 11))) sum += 40;
  }
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) {
    if (m[r]?.[c]) dark++;
    if (r && c && m[r]?.[c] === m[r - 1]?.[c] && m[r]?.[c] === m[r]?.[c - 1] && m[r]?.[c] === m[r - 1]?.[c - 1]) sum += 3;
  }
  return sum + Math.floor(Math.abs((dark * 100) / (n * n) - 50) / 5) * 10;
}

function draw(data: number[], version: number, mask: number): boolean[][] {
  const n = 17 + 4 * version;
  const m = Array.from({ length: n }, () => Array<boolean | undefined>(n).fill(undefined));
  const set = (r: number, c: number, v: boolean): void => {
    const row = m[r];
    if (row && c >= 0 && c < n) row[c] = v;
  };
  for (const [r0, c0] of [[0, 0], [0, n - 7], [n - 7, 0]] as const)
    for (let r = -1; r < 8; r++) for (let c = -1; c < 8; c++) {
      const d = Math.max(Math.abs(r - 3), Math.abs(c - 3));
      set(r0 + r, c0 + c, d !== 2 && d < 4);
    }
  const spots = ALIGN[version - 1] ?? [];
  for (const r0 of spots) for (const c0 of spots) {
    if (m[r0]?.[c0] !== undefined) continue; // a corner
    for (let r = -2; r < 3; r++) for (let c = -2; c < 3; c++) set(r0 + r, c0 + c, Math.max(Math.abs(r), Math.abs(c)) !== 1);
  }
  for (let i = 8; i < n - 8; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }
  const format = check(mask, 0x537, 10) ^ 0x5412;
  for (let i = 0; i < 15; i++) {
    const v = ((format >> i) & 1) === 1;
    set(i < 6 ? i : i < 8 ? i + 1 : n - 15 + i, 8, v);
    set(8, i < 8 ? n - 1 - i : i < 9 ? 7 : 14 - i, v);
  }
  set(n - 8, 8, true);
  if (version > 6) {
    const info = check(version, 0x1f25, 12);
    for (let i = 0; i < 18; i++) {
      const v = ((info >> i) & 1) === 1;
      set(Math.floor(i / 3), (i % 3) + n - 11, v);
      set((i % 3) + n - 11, Math.floor(i / 3), v);
    }
  }
  const flip = MASKS[mask] ?? (() => false);
  let bit = 0;
  let up = true;
  for (let right = n - 1; right > 0; right -= 2) {
    if (right === 6) right--;
    for (let k = 0; k < n; k++) for (const c of [right, right - 1]) {
      const r = up ? n - 1 - k : k;
      if (m[r]?.[c] !== undefined) continue;
      const v = ((at(data, bit >> 3) >> (7 - (bit & 7))) & 1) === 1;
      bit++;
      set(r, c, v !== flip(r, c));
    }
    up = !up;
  }
  return m.map((row) => row.map(Boolean));
}

/** The dark cells of a text's code, or null if it is too long for one here. */
export function qr(text: string): boolean[][] | null {
  const bytes = new TextEncoder().encode(text);
  const version = BLOCKS.findIndex(([, ...g], i) => bytes.length + (i < 9 ? 2 : 3) <= g.reduce((s, [b, d]) => s + b * d, 0)) + 1;
  if (version === 0) return null;
  const data = words(bytes, version);
  const all = MASKS.map((_, i) => draw(data, version, i));
  return all.reduce((best, m) => (penalty(m) < penalty(best) ? m : best));
}

/** An SVG path of the cells, one unit each, with the quiet zone around. */
export const qrPath = (m: boolean[][]): string => m.map((row, r) => row.map((v, c) => (v ? `M${c + 4} ${r + 4}h1v1h-1z` : '')).join('')).join('');
