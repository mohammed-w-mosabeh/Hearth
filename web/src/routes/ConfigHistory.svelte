<script lang="ts">
  import Lazy from '../components/Lazy.svelte';
  import DiffView from '../components/confhist/DiffView.svelte';
  import FilePanel from '../components/confhist/FilePanel.svelte';
  import { causeText, kindText, stamp } from '../components/confhist/text';
  import UndoDialog from '../components/confhist/UndoDialog.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import { api, ApiError } from '../lib/api';
  import { groups, idTime, read, type Ask, type Commit, type Group, type Hit, type List, type Merge, type Mine, type Point, type Row, type Status, type Timeline } from '../lib/confhist';
  import { failure } from '../lib/errors';
  import { bytes } from '../lib/format';
  import { t, type MessageKey } from '../lib/i18n';
  import { toast } from '../lib/toast.svelte';

  // Everything that changed in /etc, who did it, and the way back
  // (docs/specs/plus.md C1). The broker keeps it and masks what may be secret.
  const TABS = ['timeline', 'mine', 'merges'] as const;
  const SHOW = 12; // files of one cause shown before "show all"
  const UNDO = 500; // the most one undo takes

  let tab = $state<(typeof TABS)[number]>('timeline');
  let status = $state.raw<Status | null>(null);
  let points = $state.raw<Point[] | null>(null);
  let commits = $state.raw<Commit[]>([]);
  let next = $state('');
  let mine = $state.raw<Mine | null>(null);
  let merges = $state.raw<Merge[] | null>(null);
  let merge = $state.raw<Merge | null>(null);
  let made = $state(false);
  let failed = $state('');
  let busy = $state(false);
  let open = $state.raw<string[]>([]);
  let picked = $state.raw<{ snapshot: string; entry: string; path: string; conffile?: boolean } | null>(null);
  let ask = $state.raw<Ask | null>(null);
  let query = $state('');
  let hits = $state.raw<{ hits: Hit[]; more?: boolean } | null>(null);
  let searching = $state(false);

  const why = (err: unknown): string => (err instanceof ApiError && (err.status === 403 || err.status === 503) ? t('ch.needsGroup') : failure(err, 'ch.error'));

  async function load(before = ''): Promise<void> {
    busy = true;
    try {
      const v = await read<Timeline>('timeline', before ? { snapshot: before } : {});
      points = before ? [...(points ?? []), ...v.points] : v.points;
      commits = before ? [...commits, ...v.commits] : v.commits;
      next = v.next ?? '';
      status = await read<Status>('status');
      failed = '';
    } catch (err) {
      failed = why(err);
    } finally {
      busy = false;
    }
  }

  const loadMine = (): Promise<void> => read<Mine>('mine').then((v) => void (mine = v), (err: unknown) => void (failed = why(err)));
  const loadMerges = (): Promise<void> => read<Merge[]>('merges').then((v) => void (merges = v), (err: unknown) => void (failed = why(err)));
  const reload = (): Promise<unknown> => Promise.all([load(), loadMine(), loadMerges()]);

  $effect(() => {
    void reload();
  });

  async function look(): Promise<void> {
    busy = true;
    try {
      const was = status?.last;
      status = await api<Status>('/config/refresh', { method: 'POST' });
      toast(t(status.last === was ? 'ch.nothingNew' : 'ch.found'));
      await reload();
    } catch (err) {
      toast(failure(err, 'ch.error'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  async function search(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (query.trim().length < 2) return;
    searching = true;
    try {
      hits = await api('/config/search', { method: 'POST', body: JSON.stringify({ text: query }) });
    } catch (err) {
      toast(failure(err, 'ch.error'), { tone: 'error' });
    } finally {
      searching = false;
    }
  }

  async function all(p: Point): Promise<void> {
    try {
      const got: Row[] = [];
      for (let page: number | undefined = 0; page !== undefined; ) {
        const l: List = await read<List>('snapshot', { snapshot: p.id, page: String(page) });
        got.push(...l.changes);
        page = l.next;
      }
      points = (points ?? []).map((x) => (x.id === p.id ? { ...x, changes: got, total: got.length } : x));
    } catch (err) {
      toast(failure(err, 'ch.error'), { tone: 'error' });
    }
  }

  async function showMerge(m: Merge): Promise<void> {
    if (merge?.id === m.id) {
      merge = null;
      return;
    }
    try {
      merge = (await read<Merge[]>('merge', { entry: m.id }))[0] ?? null;
    } catch (err) {
      toast(failure(err, 'ch.error'), { tone: 'error' });
    }
  }

  function undo(p: Point, g: Group): void {
    ask = { snapshot: p.id, side: 'old', entries: g.rows.map((r) => r.id) };
  }

  const rows = $derived(mine?.rows.filter((r) => made || !r.made) ?? []);
  const hidden = $derived((mine?.rows.length ?? 0) - rows.length);
  const items = $derived(
    [...(points ?? []).map((p) => ({ key: p.id, time: p.time, point: p, commit: null })), ...commits.map((c) => ({ key: c.hash, time: c.time, point: null, commit: c }))].sort((a, b) => b.time - a.time),
  );
</script>

<header>
  <div>
    <h1>{t('ch.title')}</h1>
    <p>{t('ch.intro')}</p>
    {#if status}<p>{t('ch.store', { n: status.count, size: bytes(status.bytes), max: bytes(status.max_bytes), time: status.looked ? stamp(status.looked) : '–' })}</p>{/if}
  </div>
  <button type="button" class="btn" disabled={busy} onclick={look}>{t('ch.look')}</button>
</header>

<Lazy part="recovery" props={{ here: 'config', seen: status }} />

<form class="row" role="search" onsubmit={search}>
  <input type="search" bind:value={query} maxlength="200" placeholder={t('ch.search')} aria-label={t('ch.search')} />
  <button type="submit" class="btn" disabled={searching || query.trim().length < 2}>{t(searching ? 'ch.searching' : 'ch.searchGo')}</button>
</form>

{#if hits}
  <section class="card" aria-labelledby="ch-hits">
    <div class="row between">
      <h2 id="ch-hits">{t('ch.hits', { n: hits.hits.length })}</h2>
      <button type="button" class="btn" onclick={() => (hits = null)}>{t('ch.close')}</button>
    </div>
    <ul>
      {#each hits.hits as h, i (i)}
        <li>
          <button type="button" class="file" onclick={() => (picked = { snapshot: h.from, entry: h.id, path: h.path })}><bdi dir="ltr">/etc/{h.path}</bdi></button>
          <code dir="ltr">{h.text}</code>
          <span class="muted">{t(h.since ? 'ch.hitSince' : 'ch.hitFrom', { time: stamp(idTime(h.from)) })}{h.since ? '' : ` · ${causeText(h.cause)}`}{h.to ? ` · ${t('ch.hitTo', { time: stamp(idTime(h.to)) })}` : ''}</span>
        </li>
      {/each}
    </ul>
    {#if hits.more}<p class="muted">{t('ch.hitsMore')}</p>{/if}
    <p class="muted">{t('ch.hitsMasked')}</p>
  </section>
{/if}

<div class="row" role="group" aria-label={t('ch.title')}>
  {#each TABS as x (x)}
    <button type="button" class="btn" aria-pressed={tab === x} onclick={() => ((tab = x), (picked = null))}>
      {t(`ch.tab.${x}` as MessageKey)}{x === 'mine' && mine ? ` (${mine.rows.filter((r) => !r.made).length}${mine.more ? '+' : ''})` : x === 'merges' && merges ? ` (${merges.length})` : ''}
    </button>
  {/each}
</div>

{#if failed}
  <EmptyState inline body={failed} />
{:else}
  <div class="split" class:two={picked}>
    <div class="main">
      {#if tab === 'timeline'}
        {#if points === null}
          <Skeleton label={t('ch.loading')} />
        {:else if points.length === 0}
          <EmptyState inline title={t('ch.none')} body={t('ch.noneBody')} />
        {/if}
        <ol>
          {#each items as it (it.key)}
            <li class="card">
              {#if it.commit}
                <h2>{stamp(it.time)} <span class="muted">· {t('ch.etckeeper')}</span></h2>
                <p class="commit"><code dir="ltr">{it.commit.hash.slice(0, 10)}</code> <bdi>{it.commit.subject}</bdi></p>
              {:else if it.point}
                {@const p = it.point}
                <h2>{stamp(p.time)} {#if p.merged}<span class="muted">· {t('ch.merged', { n: p.merged })}</span>{/if}</h2>
                {#if p.since === 0}<p class="muted">{t('ch.first', { n: p.entries })}</p>{/if}
                {#each groups(p.changes) as g (g.key)}
                  {@const key = `${p.id} ${g.key}`}
                  {@const shown = open.includes(key) ? g.rows : g.rows.slice(0, SHOW)}
                  <div class="row between">
                    <h3>{causeText(g.cause)}</h3>
                    {#if g.rows.length <= UNDO && p.changes.length === p.total}
                      <button type="button" class="btn small" onclick={() => undo(p, g)}>{t('ch.undoAll', { n: g.rows.length })}</button>
                    {/if}
                  </div>
                  <ul>
                    {#each shown as r (r.id)}
                      <li>
                        <button type="button" class="file" aria-pressed={picked?.entry === r.id && picked.snapshot === p.id} onclick={() => (picked = { snapshot: p.id, entry: r.id, path: r.path })}><bdi dir="ltr">/etc/{r.path}</bdi></button>
                        <span class="muted">{kindText(r.kind)}</span>
                        {#if r.why}<span class="chip">{t('ch.notKept')}</span>{/if}
                      </li>
                    {/each}
                  </ul>
                  {#if shown.length < g.rows.length}<button type="button" class="btn small" onclick={() => (open = [...open, key])}>{t('ch.showAll', { n: g.rows.length })}</button>{/if}
                {/each}
                {#if p.changes.length < p.total}<button type="button" class="btn small" onclick={() => all(p)}>{t('ch.loadAll', { n: p.total })}</button>{/if}
              {/if}
            </li>
          {/each}
        </ol>
        {#if next}<button type="button" class="btn" disabled={busy} onclick={() => load(next)}>{t('ch.older')}</button>{/if}
      {:else if tab === 'mine'}
        <section class="card">
          <h2>{t('ch.tab.mine')}</h2>
          <p class="muted">{t('ch.mineIntro')}</p>
          {#if mine === null}<Skeleton label={t('ch.loading')} />
          {:else}
            <label class="check"><input type="checkbox" bind:checked={made} /> {t('ch.showMade', { n: made ? mine.rows.filter((r) => r.made).length : hidden })}</label>
            {#each ['changed', 'deleted', 'unread', 'own'] as const as s (s)}
              {@const list = rows.filter((r) => r.state === s)}
              {#if list.length > 0}
                <h3>{t(`ch.state.${s}` as MessageKey, { n: list.length })}</h3>
                <ul>
                  {#each list as r (r.id)}
                    <li>
                      {#if s === 'changed'}<button type="button" class="file" aria-pressed={picked?.entry === r.id} onclick={() => (picked = { snapshot: mine?.snapshot ?? '', entry: r.id, path: r.path, conffile: true })}><bdi dir="ltr">/etc/{r.path}</bdi></button>
                      {:else}<bdi dir="ltr"><code>/etc/{r.path}</code></bdi>{/if}
                      <span class="muted">{r.package ?? ''}</span>
                    </li>
                  {/each}
                </ul>
              {/if}
            {/each}
            {#if mine.more}<p class="muted">{t('ch.mineMore')}</p>{/if}
          {/if}
        </section>
      {:else}
        <section class="card">
          <h2>{t('ch.tab.merges')}</h2>
          <p class="muted">{t('ch.mergesIntro')}</p>
          {#if merges === null}<Skeleton label={t('ch.loading')} />
          {:else if merges.length === 0}<p role="status">{t('ch.noMerges')}</p>
          {:else}
            <ul>
              {#each merges as m (m.id)}
                <li class="merge">
                  <div class="row">
                    <bdi dir="ltr"><code>/etc/{m.target}</code></bdi>
                    <span class="muted">{m.package ?? ''} · {stamp(m.mtime)}</span>
                    <button type="button" class="btn small" aria-expanded={merge?.id === m.id} onclick={() => showMerge(m)}>{t('ch.compare')}</button>
                    <button type="button" class="btn small" onclick={() => (ask = { merge: m.id, keep: 'mine' })}>{t('ch.keepMine')}</button>
                    <button type="button" class="btn small" onclick={() => (ask = { merge: m.id, keep: 'package' })}>{t('ch.takePackage')}</button>
                  </div>
                  <p class="muted">{t('ch.waits', { file: `/etc/${m.path}` })}</p>
                  {#if merge?.id === m.id && merge.detail}<DiffView detail={merge.detail} was={t('ch.mine')} is={t('ch.packages')} />{/if}
                </li>
              {/each}
            </ul>
          {/if}
        </section>
      {/if}
    </div>
    {#if picked}<FilePanel {...picked} onundo={(a) => (ask = a)} onclose={() => (picked = null)} />{/if}
  </div>
{/if}

{#if ask}<UndoDialog {ask} onclose={() => (ask = null)} ondone={() => ((picked = null), (merge = null), void reload())} />{/if}

<style>
  header,
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  header {
    justify-content: space-between;
    align-items: flex-start;
    margin-bottom: var(--space-3);
  }
  .row {
    margin-bottom: var(--space-2);
  }
  .between {
    justify-content: space-between;
  }
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 15px;
    margin: 0 0 var(--space-1);
  }
  h3 {
    font-size: 13px;
    margin: var(--space-2) 0 var(--space-1);
  }
  header p {
    color: var(--text-muted);
    margin: var(--space-1) 0 0;
    max-width: 75ch;
  }
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-bottom: var(--space-3);
    min-width: 0;
  }
  .split {
    display: grid;
    gap: var(--space-3);
    align-items: start;
  }
  .split.two {
    grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
  }
  @media (max-width: 1000px) {
    .split.two {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .main {
    min-width: 0;
  }
  ol,
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  ul li {
    display: flex;
    flex-wrap: wrap;
    gap: 2px var(--space-3);
    align-items: baseline;
    padding: 2px 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  li.merge {
    display: block;
    border-top: 1px solid var(--border);
    padding: var(--space-2) 0;
  }
  .file {
    font-family: var(--font-mono);
    font-size: 13px;
    color: var(--accent);
    background: none;
    border: 0;
    padding: 2px 0;
    cursor: pointer;
    text-align: start;
    overflow-wrap: anywhere;
    max-width: 100%;
  }
  .file[aria-pressed='true'] {
    text-decoration: underline;
  }
  code {
    font-family: var(--font-mono);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
    font-weight: 400;
  }
  .commit {
    margin: 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .chip {
    font-size: 11px;
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 var(--space-2);
  }
  .check {
    font-size: 13px;
  }
  input[type='search'] {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
    flex: 1 1 260px;
    max-width: 520px;
    min-width: 0;
  }
  .btn {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
  .btn.small {
    font-size: 12px;
    padding: 2px var(--space-2);
  }
  .btn[aria-pressed='true'] {
    background: var(--surface-2);
    border-color: var(--text-muted);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
