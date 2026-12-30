<script lang="ts">
  import { onMount } from 'svelte';
  import { preview, run } from '../../lib/actions';
  import { ApiError } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { t, type MessageKey } from '../../lib/i18n';
  import { itemId, mayChoose, plan, rollbackError, type Item, type Plan } from '../../lib/restore';
  import Skeleton from '../Skeleton.svelte';

  // What going back to a point would do, in full, before anything happens. The
  // server carries out only the plan that is shown here.
  let { id, when, onclose, ondone }: { id: string; when: string; onclose: () => void; ondone: () => void } = $props();

  const WORD = 'roll back';
  let dialog: HTMLDialogElement;
  let view = $state.raw<Plan | null>(null);
  let include = $state.raw<string[]>([]);
  let failed = $state('');
  let lines = $state.raw<string[]>([]);
  let busy = $state<'' | 'plan' | 'go'>('');
  let done = $state(false);
  let typed = $state('');

  const ready = $derived(view !== null && !busy && view.blocked.length === 0 && view.back.length + view.remove.length > 0 && typed.trim().toLowerCase() === WORD);

  async function load(): Promise<void> {
    busy = 'plan';
    try {
      view = await plan(id, include);
    } catch (err) {
      view = null;
      failed = failure(err, 'rp.error');
    } finally {
      busy = '';
    }
  }

  onMount(() => {
    dialog.showModal();
    void load();
  });

  function choose(i: Item, on: boolean): void {
    include = on ? [...include, itemId(i)] : include.filter((x) => x !== itemId(i));
    void load();
  }

  async function go(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!ready || !view) return;
    busy = 'go';
    failed = '';
    lines = [];
    const params = { hash: view.hash, include: include.join(',') };
    try {
      const p = await preview('restore', 'rollback', id, params);
      await run('restore', 'rollback', id, params, p.token);
      done = true;
      ondone();
    } catch (err) {
      const why = err instanceof ApiError ? rollbackError(err.message) : null;
      if (why) {
        failed = t(`rp.failed.${why.kind}` as MessageKey);
        lines = why.lines;
      } else failed = failure(err, 'action.failed');
      if (err instanceof ApiError && (err.status === 409 || why)) {
        typed = '';
        await load();
        ondone();
      }
    } finally {
      busy = '';
    }
  }
</script>

{#snippet rows(title: string, items: Item[])}
  {#if items.length > 0}
    <h3>{title}</h3>
    <ul>{#each items as i (itemId(i))}<li><bdi dir="ltr"><strong>{i.name}</strong> {i.now ?? ''}{i.now && i.then ? ' → ' : ''}{i.then ?? ''}</bdi></li>{/each}</ul>
  {/if}
{/snippet}

<dialog bind:this={dialog} aria-labelledby="rp-rollback" {onclose} oncancel={(e) => busy === 'go' && e.preventDefault()}>
  <form method="dialog" onsubmit={go}>
    <h2 id="rp-rollback">{t('rp.rollbackTitle', { time: when })}</h2>
    {#if failed}
      <p class="error" role="alert">{failed}</p>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
      {#if lines.length > 0}<pre tabindex="0" dir="ltr">{lines.join('\n')}</pre>{/if}
    {/if}
    {#if done}
      <p role="status">{t('rp.rolledBack')}</p>
      <p class="muted">{t('rp.filesNext')}</p>
    {:else if view}
      {#if view.back.length + view.remove.length === 0}<p>{t('rp.nothingBack')}</p>{/if}
      {@render rows(t('rp.goesBack', { n: view.back.length }), view.back)}
      {@render rows(t('rp.goesAway', { n: view.remove.length }), view.remove)}
      {#if view.stay.length > 0}
        <h3>{t('rp.stays', { n: view.stay.length })}</h3>
        <ul>
          {#each view.stay as i (itemId(i))}
            <li><bdi dir="ltr"><strong>{i.name}</strong> {i.now ?? ''}</bdi> <span class="muted">{t(`rp.stay.${i.why ?? 'missing'}` as MessageKey)}</span></li>
          {/each}
        </ul>
      {/if}
      {@const data = [...view.stay.filter(mayChoose), ...view.back.filter((i) => include.includes(itemId(i)))]}
      {#if data.length > 0}
        <fieldset disabled={busy !== ''}>
          <legend>{t('rp.data')}</legend>
          <p class="muted">{t('rp.dataWarn')}</p>
          {#each data as i (itemId(i))}
            <label class="check"><input type="checkbox" checked={include.includes(itemId(i))} onchange={(e) => choose(i, e.currentTarget.checked)} /> <bdi dir="ltr">{i.name} {i.now ?? ''} → {i.then ?? ''}</bdi></label>
          {/each}
        </fieldset>
      {/if}
      {#if view.blocked.length > 0}
        <div class="refused" role="alert">
          <p>{t('rp.blocked')}</p>
          <ul>{#each view.blocked as l, i (i)}<li><bdi dir="ltr">{l}</bdi></li>{/each}</ul>
        </div>
      {:else if view.back.length + view.remove.length > 0}
        <p class="muted">{t('rp.before')} {t('rp.password')}</p>
        <label>{t('confirm.type', { name: WORD })} <input type="text" bind:value={typed} autocomplete="off" spellcheck="false" dir="ltr" /></label>
      {/if}
      {#if busy === 'go'}<p role="status">{t('rp.going')}</p>{/if}
    {:else if !failed}
      <Skeleton label={t('rp.planning')} rows={4} />
    {/if}
    <div class="buttons">
      <button type="button" class="btn" disabled={busy === 'go'} onclick={() => dialog.close()}>{t(done ? 'rp.close' : 'confirm.cancel')}</button>
      {#if !done}<button type="submit" class="btn danger" disabled={!ready}>{t('rp.rollBack')}</button>{/if}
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
    white-space: pre-wrap;
  }
  .refused {
    border-inline-start: 3px solid var(--crit);
    padding-inline-start: var(--space-3);
    margin-top: var(--space-3);
  }
  pre {
    font-family: var(--font-mono);
    font-size: 12px;
    max-height: 220px;
    overflow: auto;
    padding: var(--space-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
  }
  fieldset {
    margin: var(--space-3) 0 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    min-width: 0;
  }
  legend {
    font-size: 13px;
    font-weight: 600;
  }
  label {
    display: block;
    margin-top: var(--space-2);
  }
  input[type='text'] {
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
  .btn.danger {
    border-color: var(--crit);
    color: var(--crit);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
