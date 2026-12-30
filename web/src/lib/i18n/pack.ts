// The production build ships the strings packed (see i18nPack in
// vite.config.ts): keys share long prefixes, so each is written as one dot
// per part it shares with the key before it, then the rest; the other
// languages are only their texts, in the order of en.json's keys. This
// saves about 5 KB gzipped of the bundle, and 17 KB for Arabic.

export const packKeys = (keys: readonly string[]): string => {
  let before: string[] = [];
  return keys
    .map((k) => {
      const parts = k.split('.');
      let n = 0;
      while (n < parts.length - 1 && parts[n] === before[n]) n++;
      before = parts;
      return '.'.repeat(n) + parts.slice(n).join('.');
    })
    .join('\n');
};

/** The keys in packed, after the names of the first renamed ones. */
export const unpackKeys = (packed: string, renamed = 0): string[] => {
  let before: string[] = [];
  const long = packed.split('\n').map((line) => {
    const rest = line.replace(/^\.+/, '');
    before = [...before.slice(0, line.length - rest.length), ...rest.split('.')];
    return before.join('.');
  });
  return [...Array.from({ length: renamed }, (_, i) => i.toString(36)), ...long];
};

export const zip = (keys: readonly string[], texts: readonly string[]): Record<string, string> =>
  Object.fromEntries(keys.map((k, i) => [k, texts[i] as string]));

/** Short names for the keys the build may rename: those the sources only ever
 *  use as t('key'). A key that also stands somewhere else (a table, a
 *  comparison, a server's answer), or that a name built at run time could
 *  match, keeps its name. */
export function shortKeys(keys: readonly string[], sources: readonly string[]): Map<string, string> {
  const all = sources.join('\n');
  const direct = new Map<string, number>();
  for (const m of all.matchAll(DIRECT)) direct.set(m[1] as string, (direct.get(m[1] as string) ?? 0) + 1);
  const quoted = new Map<string, number>();
  const stems = new Set<string>();
  for (const m of all.matchAll(/(['"`])([\w.-]+?)(\1|\$\{)/g)) {
    const s = m[2] as string;
    if (m[3] === m[1] && !s.endsWith('.')) quoted.set(s, (quoted.get(s) ?? 0) + 1);
    else stems.add(s);
  }
  const built = [...stems];
  const free = keys.filter((k) => direct.has(k) && direct.get(k) === quoted.get(k) && !built.some((b) => k.startsWith(b)));
  return new Map(free.map((k, i) => [k, i.toString(36)]));
}

const DIRECT = /\bt\(\s*'([\w.-]+)'/g;

/** code with every direct use of a renamed key written short. */
export const renameKeys = (code: string, short: ReadonlyMap<string, string>): string =>
  code.replace(DIRECT, (whole, k: string) => (short.has(k) ? whole.replace(`'${k}'`, `'${short.get(k)}'`) : whole));
