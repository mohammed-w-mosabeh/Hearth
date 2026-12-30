<script lang="ts">
  import type { Plan } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { unavailableKey } from '../lib/hissa';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import {
    blockedKey,
    canUndo,
    canVerify,
    fixMark,
    kindKey,
    probeKey,
    recipeTitle,
    stateKey,
    takesKey,
    type DryRun,
    type Fix,
    type FixesReply,
    type Recipe,
    type TabibLive,
  } from '../lib/tabib';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import StatusMark from './StatusMark.svelte';

  // Fixes (docs/specs/hissa-tabib.md, Phase 7): recipes for this machine,
  // a preview of every change before it is made, and the history with an
  // undo for each. runKey changes when a check ended, as that decides
  // which recipes are needed.
  let { live, busy, runKey }: { live: Live; busy: boolean; runKey: string } = $props();

  let fixes = $state.raw<FixesReply | null>(null);
  let failed = $state('');
  let sending = $state(false);
  let looking = $state(''); // the recipe being previewed
  let dry = $state.raw<DryRun | null>(null);
  let undo = $state.raw<{ fix: Fix; plan: Plan } | null>(null);
  let sleep = $state.raw<{ fix: Fix; plan: Plan } | null>(null);
  let dialog: HTMLDialogElement;

  async function load(): Promise<void> {
    try {
      fixes = await api<FixesReply>('/tabib/fixes');
      failed = '';
    } catch (err) {
      if (fixes === null) failed = failure(err, 'tabib.error');
    }
  }

  $effect(() => {
    void runKey;
    void load();
  });
  $effect(() =>
    live.subscribe('tabib', (data) => {
      const l = data as TabibLive | null;
      if (l?.fixes || l?.guided) void load();
    }),
  );
  const going = $derived(fixes?.going);
  // An update can be lost, and the command line tool may hold the lock.
  $effect(() => {
    if (!going && fixes?.unavailable !== 'busy') return;
    const timer = setInterval(() => void load(), 3000);
    return () => clearInterval(timer);
  });
  $effect(() => {
    if (dry && !dialog.open) dialog.showModal();
    else if (!dry && dialog.open) dialog.close();
  });

  const needed = $derived((fixes?.recipes ?? []).filter((r) => r.needed === 'yes' || r.fix > 0));
  const others = $derived((fixes?.recipes ?? []).filter((r) => r.needed !== 'yes' && r.fix === 0));
  const idle = $derived(!sending && !busy && !going && looking === '');

  async function preview(r: Recipe): Promise<void> {
    looking = r.id;
    try {
      dry = await api<DryRun>(`/tabib/recipes/${encodeURIComponent(r.id)}/dry-run`, { method: 'POST' });
    } catch (err) {
      toast(failure(err, 'tabib.fix.preview_failed'), { tone: 'error' });
    } finally {
      looking = '';
    }
  }

  async function send(path: string, body: object, words: MessageKey): Promise<void> {
    sending = true;
    try {
      await api(`/tabib/fixes${path}`, { method: 'POST', body: JSON.stringify(body) });
    } catch (err) {
      toast(failure(err, words), { tone: 'error' });
    } finally {
      sending = false;
      await load();
    }
  }

  function apply(): void {
    if (!dry || dry.blocked) return;
    const body = { recipe: dry.recipe.id, plan: dry.plan, confirm: true };
    dry = null;
    void send('', body, 'tabib.fix.failed');
  }

  const list = (f: Fix): Plan => ({
    summary: '',
    items: [...f.paths, ...f.packages].map((p) => ({ id: p, name: p })),
    blocked: [],
    risk: 'reversible',
  });

  function verify(f: Fix): void {
    if (f.verify === 'sleep') {
      sleep = { fix: f, plan: { summary: '', items: [{ id: 'sleep', name: t('tabib.probe.sleep') }], blocked: [], risk: 'reversible' } };
      return;
    }
    void send(`/${f.id}/verify`, {}, 'tabib.start.failed');
  }

  const probe = (key: string): string => {
    const k = probeKey(key);
    return k ? t(k) : key;
  };
  /** What to do next for a fix that is in place. */
  const hint = (f: Fix): string => {
    if (f.state !== 'applied' && f.state !== 'trial') return '';
    if (f.state === 'trial') return f.rebooted ? t('tabib.fix.trial_check', { probe: probe(f.verify) }) : t('tabib.fix.trial_restart');
    if (f.takes === 'reboot' && !f.rebooted) return t('tabib.fix.restart');
    if (f.takes === 'login') return t('tabib.fix.login');
    return t('tabib.fix.check_it', { probe: probe(f.verify) });
  };
  const outcome = $derived.by(() => {
    const l = fixes?.last;
    if (!l?.error) return '';
    return t(blockedKey(l.error), { detail: l.detail ?? '' });
  });
</script>

{#snippet offer(r: Recipe)}
  <li>
    <div class="row">
      <b>{recipeTitle(r)}</b>
      {#if r.local}<span class="muted">{t('tabib.fix.local')}</span>{/if}
      {#if r.fix > 0}
        <span class="muted end">{t('tabib.fix.in_place')}</span>
      {:else}
        <button type="button" class="btn end" aria-label="{t('tabib.fix.preview')}: {recipeTitle(r)}" disabled={!idle} onclick={() => void preview(r)}>
          {t(looking === r.id ? 'tabib.fix.looking' : 'tabib.fix.preview')}
        </button>
      {/if}
    </div>
    <p class="muted small">{t(takesKey(r.takes))}</p>
  </li>
{/snippet}

<section class="card" aria-labelledby="tabib-fixes">
  <h2 id="tabib-fixes">{t('tabib.fixes')}</h2>
  <p class="muted">{t('tabib.fixes.intro')}</p>
  {#if failed}<p class="muted" role="status">{failed}</p>{/if}
  <p class="now" role="status">
    {#if going}{t(going.op === 'apply' ? 'tabib.fix.applying' : going.op === 'revert' ? 'tabib.fix.reverting' : 'tabib.running')}{:else}{outcome}{/if}
  </p>
  {#if fixes && !fixes.available && !going}
    <p class="muted">{fixes.unavailable === 'busy' ? t('tabib.blocked.busy') : t(unavailableKey(fixes.unavailable))}</p>
  {/if}
  {#if fixes?.available}
    {#if needed.length === 0}
      <p class="muted">{t(others.some((r) => r.needed === 'no') ? 'tabib.fixes.none' : 'tabib.fixes.check_first')}</p>
    {/if}
    <ul>
      {#each needed as r (r.id)}{@render offer(r)}{/each}
    </ul>
    {#if others.length > 0}
      <details>
        <summary>{t('tabib.fixes.others', { n: others.length })}</summary>
        <ul>
          {#each others as r (r.id)}{@render offer(r)}{/each}
        </ul>
      </details>
    {/if}
    {#each fixes.bad as b (b)}
      <p class="muted small">{t('tabib.fixes.bad')} <bdi>{b}</bdi></p>
    {/each}
  {/if}

  {#if fixes && fixes.fixes.length > 0}
    <h3>{t('tabib.fix.history')}</h3>
    <ul>
      {#each fixes.fixes as f (f.id)}
        <li>
          <div class="row">
            <StatusMark kind={fixMark(f)} label={t(stateKey(f.state))} />
            <b>{recipeTitle({ id: f.recipe, title: f.title })}</b>
            <span class="muted" aria-hidden="true">{t(stateKey(f.state))}</span>
            <span class="end buttons">
              {#if canVerify(f)}
                <button type="button" class="btn" aria-label="{t('tabib.fix.verify')}: {recipeTitle({ id: f.recipe, title: f.title })}" disabled={!idle || !fixes.available} onclick={() => verify(f)}>{t('tabib.fix.verify')}</button>
              {/if}
              {#if canUndo(f)}
                <button type="button" class="btn" aria-label="{t('tabib.fix.undo')}: {recipeTitle({ id: f.recipe, title: f.title })}" disabled={!idle || !fixes.available} onclick={() => (undo = { fix: f, plan: list(f) })}>{t('tabib.fix.undo')}</button>
              {/if}
            </span>
          </div>
          {#if hint(f)}<p>{hint(f)}</p>{/if}
          {#if f.error}<p class="bad"><bdi>{f.error}</bdi></p>{/if}
          <details>
            <summary>{t('tabib.fix.details')}</summary>
            <p class="muted small">
              {t('tabib.fix.number', { n: f.id })} · {new Date(f.created_at).toLocaleString(locale())}
              {#if f.reverted_at}· {t('tabib.fix.undone_at', { time: new Date(f.reverted_at).toLocaleString(locale()) })}{/if}
            </p>
            <ul class="paths" dir="ltr">
              {#each [...f.paths, ...f.packages] as p (p)}<li>{p}</li>{/each}
            </ul>
          </details>
        </li>
      {/each}
    </ul>
    <p class="muted small">{t('tabib.fix.terminal')} <code dir="ltr">sudo hearth-tabib revert-all</code></p>
  {/if}
</section>

<dialog bind:this={dialog} aria-labelledby="tabib-dry-title" onclose={() => (dry = null)}>
  {#if dry}
    <h2 id="tabib-dry-title">{recipeTitle(dry.recipe)}</h2>
    {#if dry.blocked}
      <p class="bad" role="alert">{t(blockedKey(dry.blocked), { detail: dry.detail })}</p>
    {:else}
      <p class="muted">{t('tabib.dry.intro')}</p>
    {/if}
    <ul class="changes">
      {#each dry.changes as c, i (i)}
        <li>
          <span class="muted">{t(kindKey(c.kind))}</span>
          <code dir="ltr">{c.target}</code>
          {#if c.kind === 'setting'}
            <p dir="ltr">{c.before} → {c.content}</p>
          {:else if c.content}
            <pre dir="ltr">{c.content}</pre>
          {/if}
        </li>
      {/each}
    </ul>
    {#if !dry.blocked && dry.recipe.risk === 'boot'}<p><b>{t('tabib.dry.boot')}</b></p>{/if}
    {#if !dry.blocked}<p>{t(takesKey(dry.recipe.takes))} {t('tabib.dry.undo')}</p>{/if}
    <p class="muted small">{t('tabib.dry.sources')} {#each dry.recipe.sources as s (s)}<bdi class="source">{s}</bdi>{/each}</p>
    <div class="buttons last">
      <button type="button" class="btn" onclick={() => (dry = null)}>{t('confirm.cancel')}</button>
      {#if !dry.blocked}<button type="button" class="btn primary" onclick={apply}>{t('tabib.fix.apply')}</button>{/if}
    </div>
  {/if}
</dialog>

<ConfirmDialog
  plan={undo?.plan ?? null}
  title={t('tabib.fix.undo_title')}
  verb={t('tabib.fix.undo')}
  body={t('tabib.fix.undo_body')}
  onconfirm={() => {
    const id = undo?.fix.id;
    undo = null;
    if (id) void send(`/${id}/revert`, { confirm: true }, 'tabib.fix.undo_failed');
  }}
  oncancel={() => (undo = null)}
/>
<ConfirmDialog
  plan={sleep?.plan ?? null}
  title={t('tabib.sleep.title')}
  verb={t('tabib.sleep.verb')}
  body={t('tabib.sleep.body')}
  onconfirm={() => {
    const id = sleep?.fix.id;
    sleep = null;
    if (id) void send(`/${id}/verify`, { confirm: true }, 'tabib.start.failed');
  }}
  oncancel={() => (sleep = null)}
/>

<style>
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-top: var(--space-4);
  }
  h2 {
    margin: 0 0 var(--space-2);
    font-size: 1rem;
  }
  h3 {
    margin: var(--space-3) 0 0;
    font-size: 14px;
  }
  p {
    margin: var(--space-1) 0;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
  }
  .small {
    font-size: 12px;
  }
  .bad {
    color: var(--crit);
  }
  .now {
    font-weight: 600;
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0;
    padding: 0;
  }
  li {
    border-top: 1px solid var(--border);
    padding: var(--space-2) 0;
  }
  .paths li {
    border: 0;
    padding: 0;
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .row,
  .buttons {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--space-2);
  }
  .end {
    margin-inline-start: auto;
  }
  summary {
    cursor: pointer;
    font-size: 13px;
    color: var(--text-muted);
  }
  code {
    font-size: 12px;
    overflow-wrap: anywhere;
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
    white-space: nowrap;
  }
  .btn.primary {
    color: var(--accent-contrast);
    background: var(--accent);
    border-color: var(--accent);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
  dialog {
    width: min(640px, calc(100vw - 32px));
    padding: var(--space-5);
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    box-shadow: var(--shadow);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 35%);
  }
  .changes {
    max-height: 45vh;
    overflow: auto;
  }
  pre {
    margin: var(--space-1) 0 0;
    padding: var(--space-2);
    background: var(--bg);
    border-radius: var(--radius-s);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .source {
    display: block;
  }
  .last {
    justify-content: flex-end;
    margin-top: var(--space-3);
  }
</style>
