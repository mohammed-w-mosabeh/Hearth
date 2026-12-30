<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import { exact, LABELS, labelKey, labelKind, titled, type Plan } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';

  // What is about to happen, in the order it will. The server made the plan;
  // the button sends back only its number, its token and what was typed.
  let { plan, busy, onmode, onrun, onclose }: {
    plan: Plan | null;
    busy: boolean;
    onmode: (skip: boolean) => void;
    onrun: (typed: string) => void;
    onclose: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let typed = $state('');
  $effect(() => {
    if (plan && !dialog.open) {
      typed = '';
      dialog.showModal();
    } else if (!plan && dialog.open) dialog.close();
  });
  const ready = $derived(plan !== null && plan.steps.length > 0 && !busy && (!plan.confirm || typed === plan.confirm));
</script>

<dialog bind:this={dialog} aria-labelledby="fusha-review" onclose={() => plan && onclose()}>
  {#if plan}
    <form
      onsubmit={(e) => {
        e.preventDefault();
        if (ready) onrun(typed);
      }}
    >
      <h2 id="fusha-review">{t('fusha.review.title')}</h2>
      <p><b>{t('fusha.review.now', { size: data(plan.now) })}</b>{#if plan.later > 0}&nbsp;· {t('fusha.review.later', { size: data(plan.later) })}{/if}</p>
      {#each LABELS as l (l)}
        {@const steps = plan.steps.filter((s) => s.label === l)}
        {#if steps.length > 0}
          <h3><StatusMark kind={labelKind[l]} label="" /> {t(labelKey[l])}</h3>
          <ul class="rows">
            {#each steps as s (s.finding)}
              <li>
                <span class="who">{titled(s)} <span class="muted">{t(`fusha.method.${s.method}` as MessageKey)}</span>{#if s.command}<code class="path" dir="ltr">{s.command}</code>{/if}{#if s.path}<span class="muted mono path" dir="ltr">{s.path}</span>{/if}</span>
                <span class="size" title={exact(s.bytes)}>{data(s.bytes)}</span>
              </li>
            {/each}
          </ul>
        {/if}
      {/each}
      {#if plan.refused.length > 0}
        <h3>{t('fusha.review.refused')}</h3>
        <ul class="rows">
          {#each plan.refused as r, i (i)}<li><span class="who">{r.title} <span class="muted">{t(`fusha.refuse.${r.reason}` as MessageKey)}{#if r.by}&nbsp;· <bdi>{r.by}</bdi>{/if}</span></span></li>{/each}
        </ul>
      {/if}
      <label class="line"><input type="checkbox" checked={plan.mode === 'emergency'} disabled={busy} onchange={(e) => onmode(e.currentTarget.checked)} /> {t('fusha.review.skip')}</label>
      {#if plan.snapshots}<p class="lock">{t('fusha.snapshots')}</p>{/if}
      {#if plan.confirm}
        <label>{t('confirm.type', { name: plan.confirm })} <input type="text" bind:value={typed} autocomplete="off" spellcheck="false" /></label>
      {/if}
      <div class="buttons">
        <button type="button" onclick={onclose}>{t('confirm.cancel')}</button>
        <button type="submit" class="go" disabled={!ready}>{t('fusha.review.go')}</button>
      </div>
    </form>
  {/if}
</dialog>

<style>
  dialog {
    inset-block: 0;
    inset-inline: auto 0;
    width: min(560px, 100vw);
    max-width: none;
    height: 100dvh;
    max-height: none;
    margin: 0;
    padding: var(--space-5);
    color: var(--text);
    background: var(--surface);
    border: 0;
    border-inline-start: 1px solid var(--border);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 35%);
  }
  .line {
    display: block;
    margin: var(--space-3) 0;
  }
  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-2);
    margin-top: var(--space-4);
  }
</style>
