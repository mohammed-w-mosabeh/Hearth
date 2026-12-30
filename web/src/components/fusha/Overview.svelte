<script lang="ts">
  import Meter from '../Meter.svelte';
  import StatusMark from '../StatusMark.svelte';
  import { LABELS, labelKey, labelKind, type Mount, type Summary } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';

  // One card per mount: how full, what could go, and where df's figure went.
  let { sum, onsystem, onghost }: { sum: Summary; onsystem: (m: Mount) => void; onghost: () => void } = $props();

  const PARTS = ['scanned', 'ghost', 'reserved', 'other'] as const;
</script>

<div class="grid">
  {#each sum.mounts as m (m.path)}
    <section class="card" aria-label={m.path}>
      <h2 class="mono" dir="ltr">{m.path}</h2>
      <Meter value={(100 * m.used) / Math.max(1, m.size)} label={t('fusha.used.of', { used: data(m.used), size: data(m.size) })} />
      <p>
        {t('fusha.used.of', { used: data(m.used), size: data(m.size) })} · {t('fusha.free', { size: data(m.free) })}
        {#if m.full_days}<br /><span class="muted">{t('fusha.full', { n: m.full_days })}</span>{/if}
      </p>
      {#if LABELS.some((l) => m.reclaim[l])}
        <dl>
          {#each LABELS as l (l)}
            {#if m.reclaim[l]}
              <dt><StatusMark kind={labelKind[l]} label="" /> {t(labelKey[l])}</dt>
              <dd>{data(m.reclaim[l])}</dd>
            {/if}
          {/each}
        </dl>
      {/if}
      {#if m.gap}
        {@const g = m.gap}
        <h3>{t('fusha.gap')}</h3>
        <div class="bar" aria-hidden="true">
          {#each PARTS as p (p)}<i class={p} style:flex-grow={g[p]}></i>{/each}
        </div>
        <dl>
          {#each PARTS as p (p)}
            {#if g[p] > 0}
              <dt><i class="key {p}" aria-hidden="true"></i> {t(`fusha.gap.${p}` as MessageKey)}</dt>
              <dd>{data(g[p])}</dd>
            {/if}
          {/each}
        </dl>
        {#if g.ghost > 0}<button type="button" onclick={onghost}>{t('fusha.gap.see')}</button>{/if}
        {#if g.snapshots}<p class="muted">{t('fusha.snapshots')}</p>{/if}
      {/if}
      <button type="button" disabled={!!sum.running} onclick={() => onsystem(m)}>{t('fusha.scan.system')}</button>
      {#if m.scan?.finished}<p class="muted">{t('fusha.scanned', { when: new Date(m.scan.finished).toLocaleString(locale()) })}</p>{/if}
    </section>
  {/each}
</div>

<style>
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
    gap: var(--space-4);
    align-items: start;
  }
  .bar {
    display: flex;
    gap: 2px;
    height: 10px;
    margin: var(--space-2) 0;
  }
  i {
    display: inline-block;
    background: var(--series-8);
  }
  i.ghost {
    background: var(--series-5);
  }
  i.reserved {
    background: var(--series-3);
  }
  i.other {
    background: var(--series-4);
  }
  .key {
    width: 8px;
    height: 8px;
  }
</style>
