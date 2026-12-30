<script lang="ts">
  import { onMount } from 'svelte';
  import { failure } from '../../lib/errors';
  import { cardPrinted, full, type List } from '../../lib/full';
  import { t } from '../../lib/i18n';
  import Skeleton from '../Skeleton.svelte';

  // To print and put beside the machine: what to press and type on this very
  // one when it does not start (docs/specs/plus.md C3).
  let { stamp }: { stamp: (ms: number) => string } = $props();

  let view = $state.raw<List | null>(null);
  let failed = $state('');
  function print(): void {
    window.print();
    if (view) cardPrinted(view);
  }
  onMount(async () => {
    try {
      view = await full();
    } catch (err) {
      failed = failure(err, 'rp.error');
    }
  });
</script>

{#snippet command(what: string, text: string)}
  <tr><td><code dir="ltr">{what}</code></td><td>{text}</td></tr>
{/snippet}

<p class="no-print"><a href="#/restore">{t('rf.back')}</a> <button type="button" onclick={print} disabled={!view?.card}>{t('rf.print')}</button></p>
<article aria-labelledby="rf-card">
  <h1 id="rf-card">{t('rf.card')}</h1>
  {#if failed}<p role="alert">{failed}</p>
  {:else if !view}<Skeleton label={t('rp.loading')} rows={4} />
  {:else if !view.card}<p>{t('rf.noCard')}</p>
  {:else}
    {@const c = view.card}
    {@const l = view.points ?? []}
    <p>{t('rf.cardFor', { system: c.system, model: c.model || '?' })} {t('rf.cardDate', { time: stamp(Date.now()) })}</p>
    <h2>{t('rf.cardStart')}</h2>
    <ol>
      <li>{t('rf.step.on')}</li>
      <li>{c.hidden ? t(c.uefi ? 'rf.step.esc' : 'rf.step.shift') : t('rf.step.menu', { n: c.seconds })}</li>
      {#if view.menu}<li>{t('rf.step.entry')} <strong dir="ltr">Hearth rescue: go back to a restore point</strong></li>{/if}
      <li>{t('rf.step.follow')}</li>
    </ol>
    <h2>{t('rf.cardRecovery')}</h2>
    <p>{t(c.root_locked ? 'rf.recoveryLocked' : 'rf.recovery')} <code dir="ltr">hearth-rescue</code></p>
    <h2>{t('rf.cardTerminal')}</h2>
    <p>{t('rf.terminal')}</p>
    <table>
      <tbody>
        {@render command('sudo hearth-rescue', t('rf.cmd.menu'))}
        {@render command('sudo hearth-rescue list', t('rf.cmd.list'))}
        {@render command('sudo hearth-rescue show 1', t('rf.cmd.show'))}
        {@render command('sudo hearth-rescue restore 1', t('rf.cmd.restore'))}
        {@render command('sudo hearth-rescue finish', t('rf.cmd.finish'))}
        {@render command('sudo hearth-rescue config', t('rf.cmd.config'))}
        {@render command('sudo hearth-rescue kernel', t('rf.cmd.kernel'))}
      </tbody>
    </table>
    {#if c.beside}<p>{t('rf.beside')} <code dir="ltr">{c.beside}</code></p>{/if}
    <h2>{t('rf.cardPoints')}</h2>
    {#if l.length > 0}<ul>{#each l.slice(0, 5) as p (p.id)}<li>{stamp(p.time)} <code dir="ltr">{p.id}</code></li>{/each}</ul>{:else}<p>{t('rf.none')}</p>{/if}
    <p>{t('rf.cardKeep')}</p>
  {/if}
</article>

<style>
  article {
    max-width: 75ch;
  }
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 15px;
    margin: var(--space-3) 0 var(--space-1);
  }
  p,
  li,
  td {
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  td {
    padding: 2px var(--space-3) 2px 0;
    vertical-align: top;
  }
  code {
    font-family: var(--font-mono);
    font-size: 13px;
  }
  a {
    color: var(--accent);
  }
  button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
  @media print {
    article {
      max-width: none;
      color: #000;
    }
    h2 {
      break-after: avoid;
    }
    tr,
    li {
      break-inside: avoid;
    }
  }
</style>
