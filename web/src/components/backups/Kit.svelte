<script lang="ts">
  import { onMount } from 'svelte';
  import type { Kit } from '../../lib/backups';
  import { t, type MessageKey } from '../../lib/i18n';
  import { download } from '../../lib/launcherExport';
  import Skeleton from '../Skeleton.svelte';
  import { why } from './words';

  // The recovery kit (docs/specs/plus.md C4): a file and a page to print,
  // enough to get everything back without Hearth. The end of the password is
  // typed back, from the copy, before the first run.
  let { load, saved, onclose, ondone }: { load: () => Promise<Kit>; saved: (tail: string, where: string) => Promise<unknown>; onclose: () => void; ondone: () => void } = $props();

  let k = $state.raw<Kit | null>(null);
  let failed = $state('');
  let tail = $state('');
  let where = $state('');
  let busy = $state(false);
  let hidden = $state(false);

  onMount(async () => {
    try {
      k = await load();
    } catch (err) {
      failed = why(err);
    }
  });

  async function confirm(): Promise<void> {
    busy = true;
    failed = '';
    try {
      await saved(tail, where);
      ondone();
    } catch (err) {
      failed = why(err);
    } finally {
      busy = false;
    }
  }
</script>

<p class="no-print"><button type="button" class="btn small" onclick={onclose}>{t('fb.back')}</button></p>
{#if failed}<p class="bad no-print" role="alert">{failed}</p>{/if}
{#if !k && !failed}<Skeleton label={t('fb.loading')} rows={4} />{/if}
{#if k}
  {@const c = k}
  <section class="card no-print" aria-labelledby="fb-save">
    <h1 id="fb-save">{t('fb.kitTitle')}</h1>
    <p>{t('fb.kitWhy')}</p>
    <div class="row">
      <button type="button" class="btn primary" onclick={() => download(c.name, 'text/plain;charset=utf-8', c.text)}>{t('fb.kitFile')}</button>
      <button type="button" class="btn" onclick={() => window.print()} disabled={hidden}>{t('fb.kitPrint')}</button>
      <button type="button" class="btn" aria-pressed={hidden} onclick={() => (hidden = !hidden)}>{t(hidden ? 'fb.kitShow' : 'fb.kitHide')}</button>
    </div>
    <form onsubmit={(e) => { e.preventDefault(); void confirm(); }}>
      <fieldset disabled={busy}>
        <legend>{t('fb.kitWhere')}</legend>
        {#each ['paper', 'elsewhere', 'here'] as w (w)}
          <label><input type="radio" name="fb-where" value={w} required bind:group={where} /> {t(`fb.kitWhere.${w}` as MessageKey)}</label>
        {/each}
        {#if where === 'here'}<p class="bad">{t('fb.kitHere')}</p>{/if}
      </fieldset>
      <label for="fb-tail">{t('fb.kitTail')}</label>
      <div class="row">
        <input id="fb-tail" dir="ltr" autocomplete="off" spellcheck="false" maxlength="20" required bind:value={tail} />
        <button type="submit" class="btn primary" disabled={busy || !where || !tail.trim()}>{t('fb.kitDone')}</button>
      </div>
      <p class="muted">{t('fb.kitTailWhy')}</p>
    </form>
  </section>
  {#if !hidden}
    <article aria-label={t('fb.kitTitle')}><pre dir="ltr">{c.text}</pre></article>
  {/if}
{/if}

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); }
  h1 { font-size: 22px; margin: 0 0 var(--space-1); }
  p, label, legend { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: var(--space-1) 0; }
  fieldset { border: 0; padding: 0; margin: var(--space-3) 0; }
  legend { font-weight: 600; padding: 0; }
  fieldset label { display: block; padding: 2px 0; }
  .row { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
  .bad { color: var(--crit); }
  .muted { color: var(--text-muted); font-size: 12px; }
  article { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); }
  pre { margin: 0; font-family: var(--font-mono); font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; }
  input:not([type='radio']) { font-family: var(--font-mono); font-size: 14px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); width: 14em; max-width: 100%; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
  @media print {
    article { border: 0; padding: 0; background: none; }
    pre { color: #000; font-size: 11pt; }
  }
</style>
