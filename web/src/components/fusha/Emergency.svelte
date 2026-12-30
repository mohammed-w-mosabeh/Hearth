<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import { exact, labelKey, labelKind, quickWins, titled, type Finding, type Mount } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { t } from '../../lib/i18n';

  // A disk with under 5% free: what frees the most at once and comes back,
  // without the wait of the hold. The review still comes first.
  let { mounts, findings, busy, onfree }: { mounts: Mount[]; findings: Finding[]; busy: boolean; onfree: (ids: number[]) => void } = $props();

  const SHOW = 8;
  const wins = $derived(quickWins(findings));
  const total = $derived(wins.reduce((n, f) => n + f.bytes - f.shared, 0));
</script>

<section class="card low" aria-labelledby="fusha-low">
  <h2 id="fusha-low" role="alert">{mounts.map((m) => t('fusha.low', { path: m.path, size: data(m.free) })).join(' · ')}</h2>
  {#if wins.length === 0}
    <p>{t('fusha.low.none')}</p>
  {:else}
    <p>{t('fusha.low.body')}</p>
    <ul class="rows">
      {#each wins.slice(0, SHOW) as f (f.id)}
        <li><span class="who">{titled(f)} <span class="muted"><StatusMark kind={labelKind[f.label]} label="" /> {t(labelKey[f.label])}</span></span><span class="size" title={exact(f.bytes)}>{data(f.bytes - f.shared)}</span></li>
      {/each}
    </ul>
    {#if wins.length > SHOW}<p class="muted">{t('fusha.low.more', { n: wins.length - SHOW })}</p>{/if}
    <button type="button" class="go" disabled={busy} onclick={() => onfree(wins.map((f) => f.id))}>{t('fusha.low.do', { size: data(total) })}</button>
  {/if}
</section>

<style>
  .low {
    border-inline-start: 3px solid var(--crit);
  }
</style>
