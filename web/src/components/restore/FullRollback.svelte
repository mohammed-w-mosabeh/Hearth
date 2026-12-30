<script lang="ts">
  import { onMount } from 'svelte';
  import { preview, run } from '../../lib/actions';
  import { ApiError } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { full, fullError, look, percent, type Preview } from '../../lib/full';
  import { t, type MessageKey } from '../../lib/i18n';
  import Skeleton from '../Skeleton.svelte';

  // The whole system goes back: everything that will change and be lost is
  // shown first, and only that preview can be carried out.
  let { id, when, onclose, ondone }: { id: string; when: string; onclose: () => void; ondone: () => void } = $props();

  const WORD = 'RESTORE';
  const SHOW = 40;
  let dialog: HTMLDialogElement;
  let view = $state.raw<Preview | null>(null);
  let failed = $state('');
  let busy = $state<'' | 'plan' | 'go'>('');
  let typed = $state('');
  let all = $state(false);
  let far = $state(0);

  const packages = $derived(view?.packages ?? []);
  const config = $derived(view?.config ?? []);
  const cut = <T,>(l: readonly T[]): readonly T[] => (all ? l : l.slice(0, SHOW));
  const nothing = $derived(!!view && !view.unfinished && view.write + view.delete === 0);
  const ready = $derived(!!view && !busy && view.blocked === '' && !nothing && typed.trim().toUpperCase() === WORD);

  async function load(): Promise<void> {
    busy = 'plan';
    try {
      view = await look(id);
    } catch (err) {
      view = null;
      failed = failure(err, 'rf.planFailed');
    } finally {
      busy = '';
    }
  }
  onMount(() => {
    dialog.showModal();
    void load();
  });

  $effect(() => {
    if (busy !== 'go') return;
    const timer = setInterval(() => void full().then((l) => (far = l.work ? percent(l.work) : far)).catch(() => undefined), 2000);
    return () => clearInterval(timer);
  });

  async function go(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!ready || !view) return;
    busy = 'go';
    failed = '';
    try {
      const params = { hash: view.hash };
      const p = await preview('restore', 'full-rollback', id, params);
      await run('restore', 'full-rollback', id, params, p.token, WORD);
      ondone(); // the page then asks for the restart
      dialog.close();
    } catch (err) {
      const why = err instanceof ApiError ? fullError(err.message) : null;
      failed = why ? t(`rf.blocked.${why.kind || 'failed'}` as MessageKey, { detail: why.detail }) : failure(err, 'action.failed');
      typed = '';
      ondone();
      await load();
    } finally {
      busy = '';
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="rf-rollback" {onclose} oncancel={(e) => busy === 'go' && e.preventDefault()}>
  <form method="dialog" onsubmit={go}>
    <h2 id="rf-rollback">{t('rf.rollbackTitle', { time: when })}</h2>
    {#if failed}<p class="error" role="alert">{failed}</p>{/if}
    {#if view}
      {@const v = view}
      {#if v.unfinished}<p>{t('rf.unfinished')}</p>{/if}
      {#if v.blocked}
        <p class="refused" role="alert">{t(`rf.blocked.${v.blocked}` as MessageKey, { detail: v.detail })}</p>
      {:else if nothing}
        <p>{t('rf.nothing')}</p>
      {:else}
        <div class="refused">
          <p>{t('rf.lost', { time: when })}</p>
          <p>{t('rf.kept')}</p>
          {#if v.accounts}<p>{t('rf.accounts')}</p>{/if}
          {#if v.kernel && v.kernel !== v.running}<p>{t('rf.kernel', { kernel: v.kernel })}</p>{/if}
          {#if v.boot_stays}<p>{t('rf.bootStays')}</p>{/if}
        </div>
        <p>{t('rf.files', { write: v.write, delete: v.delete, size: bytes(v.bytes) })}</p>
        {#if packages.length > 0}
          <h3>{t('rf.packages', { n: packages.length })}</h3>
          <ul>{#each cut(packages) as p (p.name)}<li><bdi dir="ltr"><strong>{p.name}</strong> {p.now || '–'} → {p.then || '–'}</bdi></li>{/each}</ul>
        {/if}
        {#if config.length > 0}
          <h3>{t('rf.config', { n: config.length })}</h3>
          <ul>{#each cut(config) as c (c.path)}<li><bdi dir="ltr">/{c.path}</bdi> <span class="muted">{t(`rf.do.${c.do}` as MessageKey)}</span></li>{/each}</ul>
        {/if}
        {#if (v.folders ?? []).length > 0}
          <h3>{t('rf.folders')}</h3>
          <ul>{#each cut(v.folders ?? []) as f (f)}<li><bdi dir="ltr">/{f}</bdi></li>{/each}</ul>
        {/if}
        {#if !all && Math.max(packages.length, config.length, v.folders?.length ?? 0) > SHOW}<button type="button" class="btn" onclick={() => (all = true)}>{t('rf.showAll')}</button>{/if}
        <p class="muted">{t('rf.before')} {t('rp.password')}</p>
        <label>{t('confirm.type', { name: WORD })} <input type="text" bind:value={typed} disabled={busy !== ''} autocomplete="off" spellcheck="false" dir="ltr" /></label>
      {/if}
      {#if busy === 'go'}
        <p role="status">{t('rf.going')}</p>
        <progress max="100" value={far} aria-label={t('rf.going')}></progress>
      {/if}
    {:else if !failed}
      <Skeleton label={t('rf.planning')} rows={5} />
      <p class="muted">{t('rf.planningBody')}</p>
    {/if}
    <div class="buttons">
      <button type="button" class="btn" disabled={busy === 'go'} onclick={() => dialog.close()}>{t('confirm.cancel')}</button>
      <button type="submit" class="btn danger" disabled={!ready}>{t('rf.go')}</button>
    </div>
  </form>
</dialog>

<style>
  dialog {
    width: min(720px, calc(100vw - 32px));
    max-height: calc(100vh - 64px);
    overflow: auto;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-4);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  h2 {
    font-size: 17px;
    margin: 0 0 var(--space-3);
  }
  h3 {
    font-size: 13px;
    margin: var(--space-3) 0 var(--space-1);
  }
  p,
  li,
  label {
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  ul {
    margin: 0;
    padding-inline-start: var(--space-4);
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
  }
  .error {
    color: var(--crit);
  }
  .refused {
    border-inline-start: 3px solid var(--crit);
    padding-inline-start: var(--space-3);
  }
  label {
    display: block;
    margin-top: var(--space-2);
  }
  input:not([type="checkbox"], [type="radio"]) {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    justify-content: flex-end;
    margin-top: var(--space-3);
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
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .btn.danger {
    border-color: var(--crit);
    color: var(--crit);
  }
  progress {
    width: 100%;
    accent-color: var(--accent);
  }
</style>
