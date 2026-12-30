<script lang="ts">
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import Emergency from '../components/fusha/Emergency.svelte';
  import Ghosts from '../components/fusha/Ghosts.svelte';
  import GrowthView from '../components/fusha/Growth.svelte';
  import HeldList from '../components/fusha/HeldList.svelte';
  import List from '../components/fusha/List.svelte';
  import Map from '../components/fusha/Map.svelte';
  import Overview from '../components/fusha/Overview.svelte';
  import Prefs from '../components/fusha/Prefs.svelte';
  import Projects from '../components/fusha/Projects.svelte';
  import Review from '../components/fusha/Review.svelte';
  import System from '../components/fusha/System.svelte';
  import type { Plan as Confirm } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { preselected, quickWins, reasonKey, weight, type Finding, type Ghost, type Growth, type Held, type Package, type PastPlan, type Plan, type Project, type Reason, type Scan, type Summary } from '../lib/fusha';
  import { data } from '../lib/format';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import { href, router } from '../lib/router.svelte';
  import { ignored, letter } from '../lib/shortcuts';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';

  // Disk space (docs/specs/fusha.md 6). What is ticked holds across the
  // tabs; the bar at the bottom adds it up and opens the review.
  let { live }: { live: Live } = $props();

  const TABS = [
    'overview', 'map', 'projects', 'caches', 'files',
    'system', 'ghost', 'growth', 'held', 'settings',
  ];
  const GROUPS: Record<string, string[]> = {
    overview: ['projects', 'tools', 'ai', 'editors', 'desktop', 'files', 'system', 'docker'],
    projects: ['projects'],
    caches: ['tools', 'ai', 'editors', 'desktop'],
    files: ['files'],
    system: ['system', 'docker'],
  };
  const tab = $derived(TABS.includes(router.q) ? router.q : 'overview');

  let sum = $state.raw<Summary | null>(null);
  let findings = $state.raw<Finding[]>([]);
  let projects = $state.raw<Project[]>([]);
  let packages = $state.raw<Package[]>([]);
  let ghosts = $state.raw<Ghost[] | null>(null);
  let growth = $state.raw<Growth | null>(null);
  let held = $state.raw<{ held: Held[]; past: PastPlan[] } | null>(null);
  let chosen = $state.raw<Set<number>>(new Set());
  let progress = $state.raw<Scan | null>(null);
  let plan = $state.raw<Plan | null>(null);
  let ask = $state.raw<{ plan: Confirm; title: string; body: string; verb: string; run: () => Promise<void> } | null>(null);
  let mapped = $state(0);
  let failed = $state('');
  let busy = $state(false);
  let loaded = $state(false); // the findings too, not the summary alone

  const post = <T,>(path: string, body: unknown = {}, method = 'POST'): Promise<T> => api<T>(`/fusha${path}`, { method, body: JSON.stringify(body) });

  async function load(): Promise<void> {
    try {
      sum = await api<Summary>('/fusha/summary');
      progress = sum.running ?? null;
      const [f, p] = await Promise.all([api<{ items: Finding[] }>('/fusha/findings'), api<{ items: Project[] }>('/fusha/projects')]);
      findings = f.items;
      projects = p.items;
      chosen = preselected(f.items);
      loaded = true;
      failed = '';
    } catch (err) {
      failed = failure(err, 'fusha.failed');
    }
  }
  $effect(() => {
    void load();
    return live.subscribe('fusha', (raw) => {
      const s = raw as Scan;
      progress = s.status === 'running' ? s : null;
      if (s.status === 'failed') toast(t(reasonKey[s.reason ?? 'failed']), { tone: 'error' });
      if (s.status !== 'running') void load();
    });
  });

  // ?q=review: an alert, Home or Ctrl+K sent the user here to see the plan.
  $effect(() => {
    if (router.q !== 'review' || !loaded || plan || busy) return;
    location.hash = href(router.id, 'overview');
    const wins = quickWins(findings).map((f) => f.id);
    if (wins.length > 0) void review(true, wins);
    else if (chosen.size > 0) void review(false);
  });

  // The slower lists load when their tab opens.
  $effect(() => {
    if (tab === 'ghost') void guard(async () => void (ghosts = (await api<{ items: Ghost[] }>('/fusha/ghost')).items));
    else if (tab === 'growth') void guard(() => grow(''));
    else if (tab === 'held') void guard(loadHeld);
    else if (tab === 'system') void guard(async () => void (packages = (await api<{ items: Package[] }>('/fusha/packages')).items));
  });
  const grow = async (mount: string): Promise<void> => void (growth = await api<Growth>(`/fusha/growth?days=90&mount=${encodeURIComponent(mount)}`));
  const allGhosts = (): Promise<void> =>
    guard(async () => {
      const r = await post<{ items: Ghost[]; reason?: Reason }>('/ghost');
      if (r.reason) toast(t(reasonKey[r.reason]), { tone: 'error' });
      else ghosts = r.items;
    });
  const loadHeld = async (): Promise<void> => void (held = await api<{ held: Held[]; past: PastPlan[] }>('/fusha/ops'));

  // A cleanup may still run when the tab opens: started before a reload, or
  // from the terminal.
  $effect(() => {
    if (tab !== 'held' || !held?.past.some((p) => p.status === 'running')) return;
    const again = setTimeout(() => void loadHeld().catch(() => held && (held = { ...held })), 1000);
    return () => clearTimeout(again);
  });

  /** Runs one request at a time and says what went wrong. */
  async function guard(run: () => Promise<void>): Promise<void> {
    busy = true;
    try {
      await run();
    } catch (err) {
      toast(failure(err, 'fusha.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  const scan = (scope: string, root: string): Promise<void> => guard(async () => void (progress = await post<Scan>('/scans', { scope, root })));
  const stop = (s: Scan): Promise<void> => guard(async () => void (await post(`/scans/${s.id}`, {}, 'DELETE')));
  let picked: number[] = [];
  const review = (skip: boolean, ids = [...chosen]): Promise<void> =>
    guard(async () => {
      picked = ids;
      plan = await post<Plan>('/plans', { findings: ids, mode: skip ? 'emergency' : 'hold' });
    });

  function run(typed: string): Promise<void> {
    const p = plan;
    return guard(async () => {
      if (!p) return;
      await post(`/plans/${p.id}/execute`, { token: p.token, confirm: typed });
      plan = null;
      location.hash = href(router.id, 'held');
      for (;;) {
        await loadHeld();
        if (held?.past.find((x) => x.id === p.id)?.status !== 'running') break;
        await new Promise((r) => setTimeout(r, 1000));
      }
      await load();
    });
  }

  const one = (name: string, detail: string): Confirm => ({ token: '', items: [{ id: name, name, detail }], blocked: [] }) as unknown as Confirm;

  const restore = (h: Held): Promise<void> =>
    guard(async () => {
      const r = await api<{ token: string; to: string }>(`/fusha/ops/${h.id}/restore`);
      ask = {
        plan: one(h.title, r.to),
        title: t('fusha.restore.title'),
        body: t(r.to === h.path ? 'fusha.restore.body' : 'fusha.restore.taken'),
        verb: t('fusha.restore'),
        run: async () => {
          await post(`/ops/${h.id}/restore`, { token: r.token });
          await Promise.all([loadHeld(), load()]);
        },
      };
    });

  const rebuild = (p: Project): Promise<void> =>
    guard(async () => {
      const r = await api<{ token: string; command: string; metered: boolean }>(`/fusha/projects/${p.id}/rebuild`);
      ask = {
        plan: one(r.command, p.path),
        title: t('fusha.rebuild.title'),
        body: t(r.metered ? 'fusha.rebuild.metered' : 'fusha.rebuild.body'),
        verb: t('fusha.rebuild'),
        run: async () => {
          await post(`/projects/${p.id}/rebuild`, { token: r.token });
          toast(t('fusha.rebuild.started'));
          await load();
        },
      };
    });

  const keep = (body: { project?: number; finding?: number }, on: boolean): Promise<void> =>
    guard(async () => {
      await post('/keep', body, on ? 'POST' : 'DELETE');
      await load();
    });

  const shown = $derived(findings.filter((f) => GROUPS[tab]?.includes(f.group)));
  const low = $derived(sum?.mounts.filter((m) => m.low) ?? []);
  const age = $derived(sum?.user?.finished ? new Date(sum.user.finished).toLocaleString(locale()) : '');
  const total = $derived(weight(findings, chosen));
</script>

<svelte:window
  onkeydown={(e) => {
    if (!e.defaultPrevented && !ignored(e) && letter(e) === 'r' && chosen.size > 0 && !plan && !busy) void review(false);
  }}
/>

<div class="fusha">
  <header>
    <div>
      <h1>{t('fusha.title')}</h1>
      <p class="muted" role="status">
        {#if progress}{t('fusha.scanning', { n: progress.files.toLocaleString('en'), size: data(progress.bytes) })}{:else if age}{t('fusha.scanned', { when: age })}{/if}
      </p>
    </div>
    {#if progress}
      {@const p = progress}
      <button type="button" disabled={busy} onclick={() => stop(p)}>{t('fusha.scan.stop')}</button>
    {:else if sum}
      <button type="button" disabled={busy} onclick={() => scan('user', '')}>{t('fusha.scan')}</button>
    {/if}
  </header>

  <nav aria-label={t('fusha.title')}>
    {#each TABS as x (x)}<a href={href(router.id, x)} aria-current={x === tab ? 'page' : undefined}>{t(`fusha.tab.${x}` as MessageKey)}</a>{/each}
  </nav>

  {#if failed}
    <p role="status">{failed}</p>
  {:else if !sum}
    <Skeleton label={t('fusha.title')} />
  {:else}
    {#if tab === 'overview'}
      {#if low.length > 0}<Emergency mounts={low} {findings} {busy} onfree={(ids) => review(true, ids)} />{/if}
      <Overview {sum} onsystem={(m) => scan('system', m.path)} onghost={() => (location.hash = href(router.id, 'ghost'))} />
    {/if}
    {#if tab === 'map'}
      {@const maps = [sum.user, ...sum.mounts.map((m) => m.scan)].filter((x) => x !== undefined)}
      {@const at = maps.find((x) => x.id === mapped) ?? maps[0]}
      {#if maps.length > 1}
        <p>
          {#each maps as x (x.id)}<button type="button" aria-pressed={x === at} onclick={() => (mapped = x.id)}>{x.scope === 'user' ? t('fusha.map.home') : x.root}</button>&nbsp;{/each}
        </p>
      {/if}
      {#if at}{#key at.id}<Map scan={at} />{/key}{:else}<EmptyState title={t('fusha.noscan')} body={t('fusha.noscan.body')} />{/if}
    {:else if tab === 'ghost'}
      {#if ghosts}<Ghosts items={ghosts} {busy} onall={allGhosts} />{/if}
    {:else if tab === 'growth'}
      {#if growth}<GrowthView {growth} mounts={sum.mounts.map((m) => m.path)} onmount={(m) => guard(() => grow(m))} />{/if}
    {:else if tab === 'held'}
      {#if held}<HeldList held={held.held} past={held.past} {busy} onrestore={restore} />{/if}
    {:else if tab === 'settings'}
      <Prefs />
    {:else}
      {#if tab === 'projects'}<Projects {projects} onkeep={(p) => keep({ project: p.id }, !p.keep)} onrebuild={rebuild} />{/if}
      {#if tab === 'system'}<System trash={sum.trash} {packages} />{/if}
      {#if !sum.user && shown.length === 0}<EmptyState title={t('fusha.noscan')} body={t('fusha.noscan.body')} />{:else}<List items={shown} {chosen} by={tab === 'caches' ? 'group' : 'label'} onchoose={(v) => (chosen = v)} onkeep={(f) => keep({ finding: f.id }, true)} onalone={(f) => review(false, [f.id])} />{/if}
    {/if}
    {#if GROUPS[tab]}
      <footer>
        <span role="status">{t('fusha.chosen', { n: chosen.size, size: data(total) })}</span>
        <button type="button" class="go" disabled={busy || chosen.size === 0} onclick={() => review(false)}>{t('fusha.review')}</button>
      </footer>
    {/if}
  {/if}

  <Review {plan} {busy} onmode={(skip) => review(skip, picked)} onrun={run} onclose={() => (plan = null)} />
</div>
<ConfirmDialog
  plan={ask?.plan ?? null}
  title={ask?.title ?? ''}
  body={ask?.body ?? ''}
  verb={ask?.verb ?? ''}
  oncancel={() => (ask = null)}
  onconfirm={() => {
    const a = ask;
    ask = null;
    if (a) void guard(a.run);
  }}
/>

<style>
  header {
    display: flex;
    justify-content: space-between;
    align-items: start;
  }
  nav {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-4);
    margin: var(--space-3) 0 var(--space-4);
    border-bottom: 1px solid var(--border);
  }
  nav a {
    padding: var(--space-1) 0;
    color: var(--text-muted);
    text-decoration: none;
  }
  nav a[aria-current] {
    color: var(--text);
    box-shadow: 0 2px 0 var(--accent);
  }
  footer {
    position: sticky;
    inset-block-end: calc(-1 * var(--space-5));
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-top: var(--space-4);
    padding: var(--space-3) var(--space-4);
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
  }
  /* What the parts of this page share. */
  .fusha :global {
    h1 {
      font-size: 22px;
    }
    h2 {
      font-size: 15px;
      margin-bottom: var(--space-1);
    }
    h3 {
      font-size: 13px;
      margin: var(--space-3) 0 var(--space-1);
    }
    p {
      margin: var(--space-1) 0 var(--space-2);
    }
    .muted {
      color: var(--text-muted);
      font-size: 12px;
      font-weight: 400;
    }
    .lock {
      color: var(--info);
      font-size: 12px;
    }
    .card {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: var(--radius-m);
      padding: var(--space-3) var(--space-4);
      margin-bottom: var(--space-4);
    }
    .rows {
      list-style: none;
      margin: 0;
      padding: 0;
    }
    .rows li {
      display: flex;
      gap: var(--space-3);
      align-items: start;
      padding: var(--space-2) 0;
      border-top: 1px solid var(--border);
    }
    .rows label,
    .rows .who {
      flex: 1;
      min-width: 0;
      overflow-wrap: anywhere;
    }
    .rows label > span,
    .path {
      display: block;
    }
    .size {
      white-space: nowrap;
      font-family: var(--font-mono);
      font-size: 13px;
    }
    dl {
      display: grid;
      grid-template-columns: 1fr auto;
      gap: var(--space-1) var(--space-3);
      margin: var(--space-2) 0;
      font-size: 13px;
    }
    dd {
      margin: 0;
      font-family: var(--font-mono);
    }
    table {
      width: 100%;
      border-collapse: collapse;
      font-size: 13px;
    }
    th,
    td {
      padding: var(--space-2);
      text-align: start;
      vertical-align: top;
      border-bottom: 1px solid var(--border);
    }
    .num {
      text-align: end;
    }
    button,
    input:not([type='checkbox']),
    textarea {
      font: inherit;
      font-size: 13px;
      color: var(--text);
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: var(--radius-s);
      padding: 2px var(--space-2);
    }
    button {
      font-family: var(--font-ui);
      cursor: pointer;
    }
    button:disabled {
      opacity: 0.6;
      cursor: default;
    }
    button[aria-pressed='true'] {
      border-color: var(--text);
    }
    .go {
      background: var(--accent);
      border-color: var(--accent);
      color: var(--accent-contrast);
    }
    .link {
      padding: 0;
      border: 0;
      background: none;
      text-align: start;
      text-decoration: underline;
    }
  }
</style>
