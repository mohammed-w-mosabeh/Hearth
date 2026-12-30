<script lang="ts">
  import { exact, type Growth } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';

  let { growth, mounts, onmount }: { growth: Growth; mounts: string[]; onmount: (m: string) => void } = $props();
  const W = 600;
  const H = 120;
  const line = $derived.by(() => {
    const v = growth.days.map((d) => d.bytes);
    const lo = Math.min(...v);
    const span = Math.max(1, Math.max(...v) - lo);
    return v.map((b, i) => `${i ? 'L' : 'M'}${((W * i) / Math.max(1, v.length - 1)).toFixed(1)} ${(H - 4 - ((H - 8) * (b - lo)) / span).toFixed(1)}`).join('');
  });
  const first = $derived(growth.days[0]);
  const last = $derived(growth.days[growth.days.length - 1]);
</script>

{#if mounts.length > 1}
  <p>
    {#each mounts as m (m)}<button type="button" class="mono" aria-pressed={m === growth.mount} onclick={() => onmount(m)}>{m}</button>&nbsp;{/each}
  </p>
{/if}
{#if first && last && growth.days.length > 1}
  <section class="card">
    <h2>{t('fusha.growth.total')}</h2>
    <svg class="spark" preserveAspectRatio="none" viewBox="0 0 {W} {H}" role="img" aria-label={t('fusha.growth.line', { from: data(first.bytes), to: data(last.bytes), n: growth.days.length })}><path d={line} /></svg>
    <p class="muted">{t('fusha.growth.line', { from: data(first.bytes), to: data(last.bytes), n: growth.days.length })}</p>
  </section>
{/if}
<section class="card">
  <h2>{t('fusha.growth.week')}</h2>
  <ul class="rows">
    {#each growth.grew as g (g.category)}
      <li>
        <span class="who">{t(`fusha.kind.${g.category}` as MessageKey)}</span>
        <span class="size" title={exact(g.now)}><bdi>{g.bytes < 0 ? '−' : '+'}{data(Math.abs(g.bytes))}</bdi> <span class="muted">{data(g.now)}</span></span>
      </li>
    {:else}
      <li class="muted">{t('fusha.growth.wait')}</li>
    {/each}
  </ul>
</section>
{#if growth.events.length > 0}
  <section class="card">
    <h2>{t('fusha.growth.events')}</h2>
    <ul class="rows">
      {#each growth.events as e, i (i)}<li><span class="who">{t(e.source === 'packages' ? 'fusha.growth.packages' : 'fusha.growth.containers', { n: e.n, name: e.title })}</span><span class="muted">{new Date(e.at).toLocaleDateString(locale())}</span></li>{/each}
    </ul>
  </section>
{/if}

<style>
  svg {
    width: 100%;
    height: 120px;
  }
  path {
    fill: none;
    stroke: var(--series-2);
    stroke-width: 2;
    vector-effect: non-scaling-stroke;
  }
</style>
