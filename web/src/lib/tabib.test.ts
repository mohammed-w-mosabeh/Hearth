import { describe, expect, it } from 'vitest';
import ar from './i18n/ar.json';
import en from './i18n/en.json';
import { canUndo, canVerify, factKey, findingKey, guidedKey, isPicture, LOCAL_PROBES, mark, modelName, pending, probeKey, recipeTitle, statusKey, worstFirst, type Finding, type Fingerprint, type Fix } from './tabib';

// The helper's own source, so a new finding cannot ship without words.
const sources = import.meta.glob<string>(['../../../internal/helper/{fixd,proto}/*.go', '../../../internal/tabib/*.go'], { query: '?raw', import: 'default', eager: true });
const go = Object.entries(sources)
  .filter(([p]) => !p.endsWith('_test.go'))
  .map(([, text]) => text)
  .join('\n');

const f = (code: string, level: Finding['level']): Finding => ({ code, level, subject: '', package: '' });
const machine = (over: Partial<Fingerprint>): Fingerprint => ({
  sys_vendor: '', product_name: '', product_version: '', board_name: '', bios_version: '', bios_date: '',
  laptop: true, cpu: '', threads: 0, gpus: [], kernel: '', os: '', ...over,
});

describe('words for what the helper says', () => {
  it('has a message for every finding code in the probes', () => {
    const codes = [
      ...go.matchAll(/find\(proto\.Level\w+, "([a-z0-9_]+)"/g),
      ...go.matchAll(/\b(?:skip|skipped|absent)\("([a-z0-9_]+)"/g),
      ...go.matchAll(/Finding\{+Code: "([a-z_]+)"/g),
      ...go.matchAll(/"(pci_[a-z_]+_no_driver)"/g),
    ].map((m) => m[1] as string);
    expect(codes.length).toBeGreaterThan(40);
    expect([...new Set(codes)].filter((c) => findingKey(c) === null)).toEqual([]);
    const used = new Set([...codes, 'probe_not_run']);
    const unused = Object.keys(en).filter((k) => k.startsWith('tabib.finding.') && !used.has(k.slice('tabib.finding.'.length)));
    expect(unused).toEqual([]);
  });
  it('has a name for every probe', () => {
    const keys = [...go.matchAll(/^\tProbe[A-Z]\w+\s+= "([a-z_]+)"/gm)].map((m) => m[1] as string);
    expect(keys).toHaveLength(15);
    expect(keys.filter((k) => probeKey(k) === null)).toEqual([]);
    const guided = keys.slice(8);
    expect(guided.filter((k) => guidedKey('do', k) === null || guidedKey('now', k) === null)).toEqual([]);
    expect(LOCAL_PROBES.filter((k) => !guided.includes(k))).toEqual([]);
  });
  it('takes a picture only as base64', () => {
    expect(isPicture('/9j/4AAQ==')).toBe(true);
    for (const bad of [undefined, '', 'x" onerror="y', 'a,b', '<svg>']) expect(isPicture(bad)).toBe(false);
  });
  it('falls back for codes of a newer helper', () => {
    expect(findingKey('from_the_future')).toBeNull();
    expect(findingKey('__proto__')).toBeNull();
    expect(factKey('health')).toBe('tabib.fact.health');
    expect(statusKey('odd')).toBe('tabib.status.skipped');
    expect(mark('odd')).toBe('stopped');
    expect(mark('constructor')).toBe('stopped');
  });
});

describe('results', () => {
  it('puts the worst finding first and keeps the order otherwise', () => {
    const got = worstFirst([f('a', 'info'), f('b', 'warn'), f('c', 'fail'), f('d', 'warn')]).map((x) => x.code);
    expect(got).toEqual(['c', 'b', 'd', 'a']);
  });
  it('knows which probes are still to come', () => {
    const run = {
      id: 1, kernel: '', started_at: '', state: 'running' as const, counts: {}, probes: ['camera', 'battery'],
      results: [{ probe: 'camera', status: 'pass' as const, evidence: { findings: [], items: [], log: [] } }],
    };
    expect(pending(run)).toEqual(['battery']);
    expect(pending({ id: 2, kernel: '', started_at: '', state: 'finished', counts: {} })).toEqual([]);
  });
});

describe('modelName', () => {
  it('uses the name a person would', () => {
    expect(modelName(machine({ sys_vendor: 'LENOVO', product_name: '82LM', product_version: 'IdeaPad 5 14ALC05' }))).toBe('LENOVO IdeaPad 5 14ALC05');
    expect(modelName(machine({ sys_vendor: 'HP', product_name: 'HP EliteBook 840', product_version: 'A1' }))).toBe('HP EliteBook 840');
    expect(modelName(machine({ board_name: 'B650' }))).toBe('B650');
  });
});

describe('fixes', () => {
  const recipes = import.meta.glob<{ id: string }>('../../../recipes/*.json', { eager: true });
  const engine = Object.values(import.meta.glob<string>('../../../internal/helper/fixd/fix/{engine,units,boot}.go', { query: '?raw', import: 'default', eager: true })).join('\n');

  it('has a title for every shipped recipe, in both languages', () => {
    expect(Object.keys(recipes).length).toBeGreaterThan(10);
    for (const r of Object.values(recipes)) {
      expect(en, r.id).toHaveProperty([`tabib.recipe.${r.id}`]);
      expect(ar, r.id).toHaveProperty([`tabib.recipe.${r.id}`]);
    }
  });

  it('has words for every reason the engine refuses with', () => {
    const codes = [...engine.matchAll(/\b(?:block|refuse)\("([a-z_]+)"/g)].map((m) => m[1] as string);
    expect(codes.length).toBeGreaterThan(8);
    for (const c of new Set(codes)) expect(en, c).toHaveProperty([`tabib.blocked.${c}`]);
  });

  const fix = (over: Partial<Fix>): Fix => ({
    id: 1, recipe: 'touchpad-smbus', title: 'T', risk: 'system', takes: 'reboot', verify: 'touchpad', state: 'applied',
    created_at: '', reverted_at: '', paths: [], packages: [], rebooted: false, error: '', ...over,
  });

  it('offers undo where something is left on the system', () => {
    expect(canUndo(fix({}))).toBe(true);
    expect(canUndo(fix({ state: 'failed' }))).toBe(true);
    expect(canUndo(fix({ state: 'failed', reverted_at: 'x' }))).toBe(false);
    expect(canUndo(fix({ state: 'failed', recipe: 'unknown' }))).toBe(false);
    expect(canUndo(fix({ state: 'reverted' }))).toBe(false);
  });

  it('offers the check only once the fix can have taken effect', () => {
    expect(canVerify(fix({}))).toBe(false);
    expect(canVerify(fix({ rebooted: true }))).toBe(true);
    expect(canVerify(fix({ takes: 'now' }))).toBe(true);
    expect(canVerify(fix({ takes: 'now', state: 'reverted' }))).toBe(false);
  });

  it('shows an own recipe by its own title', () => {
    expect(recipeTitle({ id: 'touchpad-smbus', title: 'Mine', local: true })).toBe('Mine');
    expect(recipeTitle({ id: 'constructor', title: 'Mine' })).toBe('Mine');
  });
});
