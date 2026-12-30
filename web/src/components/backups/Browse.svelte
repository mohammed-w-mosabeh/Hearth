<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { preview, run as act, type Plan } from '../../lib/actions';
  import { crumbs, ended, job, type Answer, type Ask, type Backup, type Do, type Job, type Node, type Peek, type Restored, type Size, type StoredRun } from '../../lib/backups';
  import { bytes } from '../../lib/format';
  import { locale, t } from '../../lib/i18n';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import Progress from './Progress.svelte';
  import { why, word } from './words';

  // The stored runs as a list of files, and the way back out of them. Each
  // look is a job, since restic has to open the backup for it.
  let { backup, home, onclose }: { backup: Backup; home: string; onclose: () => void } = $props();

  let alive = true;
  onDestroy(() => (alive = false));

  let runs = $state.raw<StoredRun[] | null>(null);
  let snapshot = $state('');
  // svelte-ignore state_referenced_locally
  let path = $state(backup.folders[0] ?? home);
  let nodes = $state.raw<{ nodes: Node[]; more: boolean } | null>(null);
  let query = $state('');
  let hits = $state.raw<{ of: string; file: boolean; nodes: Node[]; more: boolean } | null>(null);
  let picked = $state.raw<ReadonlySet<string>>(new Set());
  let peek = $state.raw<{ node: Node; peek: Peek } | null>(null);
  let want = $state.raw<{ snapshot: string; paths: string[] } | null>(null);
  let place = $state(false);
  // svelte-ignore state_referenced_locally
  let to = $state(home);
  let size = $state.raw<{ size: Size; ask: string } | null>(null);
  let plan = $state.raw<Plan | null>(null);
  let result = $state.raw<Restored | null>(null);
  let working = $state.raw<Job | null>(null);
  let busy = $state(false);
  let failed = $state('');

  // Only read by the code, so nothing has to follow it.
  // eslint-disable-next-line svelte/prefer-svelte-reactivity
  const seen = new Map<string, { nodes: Node[]; more: boolean }>();
  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const when = (id = ''): number => runs?.find((r) => r.snapshot === id)?.time ?? 0;
  const base = (p: string): string => p.slice(p.lastIndexOf('/') + 1);
  const others = $derived(new Set(runs?.map((r) => r.host)).size > 1);

  async function step(work: () => Promise<void>): Promise<void> {
    if (busy) return;
    busy = true;
    failed = '';
    try {
      await work();
    } catch (err) {
      if (alive) failed = why(err);
    } finally {
      busy = false;
      working = null;
    }
  }
  /** Runs one look; a code in the answer is shown and ends the step. */
  async function look(what: Do, ask: Ask): Promise<Answer & { sized?: string }> {
    const a = await job(what, backup.id, ask, (j) => (working = j ?? null), () => alive);
    return said(a);
  }
  function said<T extends Answer>(a: T): T {
    if (a.code && a.code !== 'files') {
      failed = word(a.code) + (a.detail && a.code === 'failed' ? ` ${a.detail}` : '');
      throw new Done();
    }
    return a;
  }
  class Done extends Error {}
  const safely = (work: () => Promise<void>): Promise<void> => step(() => work().catch((err: unknown) => { if (!(err instanceof Done)) throw err; }));

  async function open(at: string): Promise<void> {
    const key = `${snapshot} ${at}`;
    let l = seen.get(key);
    if (!l) {
      l = (await look('list', { snapshot, path: at })).found ?? { nodes: [], more: false };
      l.nodes.sort((a, b) => Number(b.type === 'dir') - Number(a.type === 'dir') || (a.name ?? '').localeCompare(b.name ?? '', locale()));
      seen.set(key, l);
    }
    path = at;
    nodes = l;
    hits = null;
    peek = null;
  }
  onMount(() => {
    void safely(async () => {
      runs = (await look('runs', {})).runs ?? [];
      snapshot = runs[0]?.snapshot ?? '';
      if (snapshot) await open(path);
    });
  });
  function other(id: string): void {
    snapshot = id;
    picked = new Set();
    want = null;
    nodes = null;
    void safely(async () => {
      // The folder may not be in that run: then the folders of the backup.
      try {
        await open(path);
      } catch (err) {
        if (!(err instanceof Done) || path === (backup.folders[0] ?? home)) throw err;
        failed = '';
        await open(backup.folders[0] ?? home);
      }
    });
  }
  function find(ask: Ask): void {
    void safely(async () => {
      const f = (await look('find', ask)).found;
      hits = { of: ask.path ?? ask.query ?? '', file: !!ask.path, nodes: f?.nodes ?? [], more: !!f?.more };
      peek = null;
    });
  }
  function pick(p: string, on: boolean): void {
    picked = new Set(on ? [...picked, p] : [...picked].filter((x) => x !== p));
  }
  function show(node: Node, id: string): void {
    void safely(async () => {
      const p = (await look('peek', { snapshot: id, path: node.path })).peek;
      if (p) peek = { node, peek: p };
    });
  }
  function choose(id: string, paths: string[]): void {
    want = { snapshot: id, paths };
    size = null;
    result = null;
    failed = '';
  }
  function measure(): void {
    const w = want;
    if (!w) return;
    void safely(async () => {
      const a = await look('size', { snapshot: w.snapshot, paths: w.paths, time: when(w.snapshot), ...(place ? { place } : { to: to.trim() }) });
      if (a.size) size = { size: a.size, ask: a.sized ?? '' };
    });
  }
  function restore(token?: string, typed?: string): void {
    const s = size;
    plan = null;
    if (!s) return;
    void safely(async () => {
      await act('backup', place ? 'replace' : 'restore', backup.id, { ask: s.ask }, token, typed);
      size = null;
      const a = said(await ended('restore', backup.id, (j) => (working = j ?? null), () => alive));
      result = a.restored ?? null;
      want = null;
      picked = new Set();
    });
  }
  function askPlace(): void {
    const s = size;
    if (s) void safely(async () => { plan = await preview('backup', 'replace', backup.id, { ask: s.ask }); });
  }
</script>

<header>
  <div>
    <h1>{t('fb.browse')}</h1>
    <p>{backup.name}</p>
  </div>
  <button type="button" class="btn" onclick={onclose}>{t('fb.back')}</button>
</header>

{#if working}<Progress job={working} />{:else if busy}<p role="status">{t('fb.phase.open')}</p>{/if}
{#if failed}<p class="trouble crit" role="alert"><span aria-hidden="true">▲</span> {failed}</p>{/if}

{#if result}
  <section class="card" aria-labelledby="fb-res" data-testid="restored">
    <h2 id="fb-res">{result.bad_count > 0 ? t('fb.r.partly') : t('fb.r.done')}</h2>
    <p>{t('fb.r.files', { n: result.files })}, {bytes(result.bytes)}{#if result.dir}. {t('fb.r.in')} <bdi dir="ltr">{result.dir}</bdi>{/if}</p>
    {#if result.trashed.length > 0}<p>{t('fb.r.trashed', { n: result.trashed.length })}</p>{/if}
    {#if result.bad_count > 0}<p class="bad">{t('fb.t.bad', { n: result.bad_count })}</p>
      <ul>{#each result.bad as b (b.path)}<li><bdi dir="ltr">{b.path}</bdi></li>{/each}</ul>{/if}
  </section>
{/if}

{#if want}
  <form class="card" onsubmit={(e) => { e.preventDefault(); measure(); }}>
    <h2>{t('fb.r.title', { n: want.paths.length, time: stamp(when(want.snapshot)) })}</h2>
    <ul>{#each want.paths.slice(0, 20) as p (p)}<li><bdi dir="ltr">{p}</bdi></li>{/each}{#if want.paths.length > 20}<li>{t('fb.more', { n: want.paths.length - 20 })}</li>{/if}</ul>
    <fieldset disabled={busy}>
      <legend>{t('fb.r.where')}</legend>
      <label><input type="radio" name="fb-to" checked={!place} onchange={() => { place = false; size = null; }} /> {t('fb.r.new')}</label>
      {#if !place}<label class="sub">{t('fb.r.to')} <input type="text" id="fb-to" bind:value={to} oninput={() => (size = null)} dir="ltr" spellcheck="false" autocomplete="off" /></label>{/if}
      <label><input type="radio" name="fb-to" checked={place} onchange={() => { place = true; size = null; }} /> {t('fb.r.place')}</label>
      {#if place}<p class="sub muted">{t('fb.r.placeBody')}</p>{/if}
    </fieldset>
    {#if size}
      <p>{t('fb.r.size', { n: size.size.files, size: bytes(size.size.bytes) })} {#if size.size.free >= 0}{t('fb.free', { size: bytes(size.size.free) })}{/if}</p>
      {#if size.size.there.length > 0}<p>{t('fb.r.there')}</p>
        <ul>{#each size.size.there.slice(0, 20) as p (p)}<li><bdi dir="ltr">{p}</bdi></li>{/each}</ul>{/if}
    {/if}
    <div class="row">
      {#if size}
        <button type="button" class="btn primary" disabled={busy} onclick={() => (place ? askPlace() : restore())}>{t('fb.r.go')}</button>
      {:else}
        <button type="submit" class="btn primary" disabled={busy || (!place && !to.trim())}>{t('fb.r.measure')}</button>
      {/if}
      <button type="button" class="btn" disabled={busy} onclick={() => (want = null)}>{t('confirm.cancel')}</button>
    </div>
  </form>
{/if}

{#if runs?.length === 0}
  <p>{t('fb.never')}</p>
{:else if runs}
  <div class="row tools">
    <label for="fb-run">{t('fb.run')}</label>
    <select id="fb-run" value={snapshot} disabled={busy} onchange={(e) => other(e.currentTarget.value)}>
      {#each runs as r (r.snapshot)}<option value={r.snapshot}>{stamp(r.time)}{others ? ` · ${r.host}` : ''}</option>{/each}
    </select>
    <form class="row" role="search" onsubmit={(e) => { e.preventDefault(); if (query.trim().length > 1) find({ query: query.trim() }); }}>
      <input type="search" id="fb-find" bind:value={query} placeholder={t('fb.find')} aria-label={t('fb.find')} spellcheck="false" autocomplete="off" />
      <button type="submit" class="btn" disabled={busy || query.trim().length < 2}>{t('fb.findGo')}</button>
    </form>
  </div>

  {#if hits}
    <section class="card" aria-labelledby="fb-hits">
      <div class="row between">
        <h2 id="fb-hits">{t(hits.file ? 'fb.versionsOf' : 'fb.hits', { name: hits.file ? base(hits.of) : hits.of, n: hits.nodes.length })}</h2>
        <button type="button" class="btn small" onclick={() => (hits = null)}>{t('fb.backToFiles')}</button>
      </div>
      {#if hits.nodes.length === 0}<p>{t('fb.noHits')}</p>{/if}
      <ul class="hits">
        {#each hits.nodes.slice(0, 500) as n, i (i)}
          <li>
            <bdi dir="ltr">{hits.file ? stamp(Date.parse(n.mtime)) : n.path}</bdi>
            <span class="muted">{#if n.type === 'file'}{bytes(n.size)}, {/if}{t('fb.inRun', { time: stamp(when(n.snapshot)) })}</span>
            <span class="row">
              {#if n.type === 'file'}<button type="button" class="btn small" disabled={busy} onclick={() => show(n, n.snapshot ?? '')} aria-label={`${t('fb.peek')}: ${n.path}`}>{t('fb.peek')}</button>{/if}
              <button type="button" class="btn small" disabled={busy} onclick={() => choose(n.snapshot ?? '', [n.path])} aria-label={`${t('fb.restore')}: ${n.path}`}>{t('fb.restore')}</button>
            </span>
          </li>
        {/each}
      </ul>
      {#if hits.more || hits.nodes.length > 500}<p class="muted">{t('fb.tooMany')}</p>{/if}
    </section>
  {:else if nodes}
    <section class="card" aria-labelledby="fb-at">
      <h2 id="fb-at" class="crumbs"><bdi dir="ltr">{#each crumbs(path) as c, i (c.path)}{#if i > 1}<span aria-hidden="true">/</span>{/if}<button type="button" class="link" disabled={busy || c.path === path} onclick={() => safely(() => open(c.path))}>{c.name}</button>{/each}</bdi></h2>
      <div class="scroll"><table>
        <thead><tr><th>{t('fb.col.name')}</th><th>{t('fb.col.size')}</th><th>{t('fb.col.changed')}</th><th><span class="sr">{t('fb.col.more')}</span></th></tr></thead>
        <tbody>
          {#each nodes.nodes as n (n.path)}
            <tr>
              <td><input type="checkbox" checked={picked.has(n.path)} onchange={(e) => pick(n.path, e.currentTarget.checked)} aria-label={t('fb.pick', { name: n.name ?? '' })} />
                {#if n.type === 'dir'}<button type="button" class="link" disabled={busy} onclick={() => safely(() => open(n.path))}><span aria-hidden="true">▸</span> <bdi>{n.name}</bdi></button>
                {:else if n.type === 'file'}<button type="button" class="link" disabled={busy} onclick={() => show(n, snapshot)} title={t('fb.peek')}><bdi>{n.name}</bdi></button>
                {:else}<bdi>{n.name}</bdi>{/if}</td>
              <td>{n.type === 'file' ? bytes(n.size) : ''}</td>
              <td>{stamp(Date.parse(n.mtime))}</td>
              <td>{#if n.type === 'file'}<button type="button" class="btn small" disabled={busy} onclick={() => find({ path: n.path })} aria-label={`${t('fb.versions')}: ${n.name ?? ''}`}>{t('fb.versions')}</button>{/if}</td>
            </tr>
          {/each}
        </tbody>
      </table></div>
      {#if nodes.nodes.length === 0}<p>{t('fb.emptyFolder')}</p>{/if}
      {#if nodes.more}<p class="muted">{t('fb.tooMany')}</p>{/if}
      <div class="row foot"><button type="button" class="btn primary" disabled={busy || picked.size === 0} onclick={() => choose(snapshot, [...picked])}>{t('fb.restoreN', { n: picked.size })}</button></div>
    </section>
  {/if}

  {#if peek}
    <section class="card" aria-labelledby="fb-peek">
      <div class="row between"><h2 id="fb-peek"><bdi dir="ltr">{base(peek.node.path)}</bdi></h2><button type="button" class="btn small" onclick={() => (peek = null)}>{t('fb.close')}</button></div>
      {#if peek.peek.kind === 'text'}<pre dir="auto">{peek.peek.text ?? ''}</pre>
      {:else if peek.peek.kind === 'picture'}<img src={peek.peek.url} alt={t('fb.pictureOf', { name: base(peek.node.path) })} />
      {:else}<p>{t('fb.noPeek')}</p>{/if}
      {#if peek.peek.more && peek.peek.kind === 'text'}<p class="muted">{t('fb.peekMore')}</p>{/if}
    </section>
  {/if}
{/if}
<ConfirmDialog {plan} title={t('fb.r.sure')} verb={t('fb.r.go')} body={t('fb.r.placeBody')} onconfirm={(typed) => restore(plan?.token, typed)} oncancel={() => (plan = null)} />

<style>
  header, .row { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  header, .between { justify-content: space-between; }
  header { align-items: flex-start; margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); overflow-wrap: anywhere; }
  p, li, label, td, th, legend, select, input { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; }
  header p, .muted { color: var(--text-muted); }
  ul { margin: var(--space-1) 0; padding-inline-start: var(--space-4); }
  .hits { list-style: none; padding: 0; }
  .hits li { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; justify-content: space-between; padding: var(--space-1) 0; border-bottom: 1px solid var(--border); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: var(--space-3) 0; min-width: 0; }
  .tools { margin: var(--space-3) 0; }
  .trouble { border-inline-start: 3px solid var(--crit); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .bad { color: var(--crit); }
  fieldset { border: 0; padding: 0; margin: var(--space-2) 0; display: grid; gap: var(--space-1); }
  .sub { margin-inline-start: var(--space-4); }
  .scroll { overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; }
  th { text-align: start; color: var(--text-muted); font-weight: 500; }
  th, td { padding: var(--space-1) var(--space-2); border-bottom: 1px solid var(--border); }
  td:not(:first-child) { white-space: nowrap; }
  td:first-child { min-width: 12em; }
  .foot { margin-top: var(--space-3); }
  .link { font: inherit; font-size: 13px; color: var(--accent); background: none; border: 0; padding: 2px; cursor: pointer; text-align: start; overflow-wrap: anywhere; }
  .link:disabled { color: var(--text); cursor: default; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  pre { font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; max-height: 24em; overflow: auto; }
  img { max-width: 100%; max-height: 24em; }
  input[type='text'], input[type='search'], select { font: inherit; font-size: 13px; color: var(--text); background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); max-width: 100%; }
  input[type='text'] { width: 24em; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
