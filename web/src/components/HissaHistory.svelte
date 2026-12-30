<script lang="ts">
  import { api } from '../lib/api';
  import { data } from '../lib/format';
  import { MB, networkLabel, total, type SavedNetwork, type Usage } from '../lib/hissa';
  import { fillDays, type DayUsage, type HissaHistory } from '../lib/hissahistory';
  import { isRTL, locale, t } from '../lib/i18n';

  // A network's usage per day and its top apps, one billing cycle at a time
  // (docs/specs/hissa-tabib.md, Phase 10).
  let { networks, current, appName }: { networks: SavedNetwork[]; current?: number; appName: (key: string, name: string) => string } = $props();

  let chosen = $state(0);
  let back = $state(0);
  let h = $state.raw<HissaHistory | null>(null);
  let failed = $state(false);
  let at = $state(-1); // the day under the pointer

  // The network in use, else the one seen last.
  const id = $derived(networks.some((n) => n.id === chosen) ? chosen : (current ?? networks[0]?.id ?? 0));
  // The plan's start day moves the cycle.
  const start = $derived(networks.find((n) => n.id === id)?.cycle_start_day);

  $effect(() => {
    void start;
    if (!id) return;
    let stale = false;
    api<HissaHistory>(`/hissa/networks/${id}/history?back=${back}`).then(
      (r) => {
        if (!stale) [h, failed, at] = [r, false, -1];
      },
      () => {
        if (!stale) failed = true;
      },
    );
    return () => (stale = true);
  });

  const days = $derived(h ? fillDays(h) : []);
  const most = $derived(days.reduce<DayUsage>((a, d) => (total(d) > total(a) ? d : a), { day: '', in: 0, out: 0 }));
  const topApp = $derived(Math.max(1, total(h?.apps[0])));
  const parts = (u: Usage) => ({ total: data(total(u)), down: data(u.in), up: data(u.out) });
  // A date without a time is local: midday keeps it on its day.
  const date = (d: string): string => new Date(`${d}T12:00:00`).toLocaleDateString(locale(), { day: 'numeric', month: 'short', year: 'numeric' });
  const words = (d: DayUsage): string => t('hissahist.day', { day: date(d.day), ...parts(d) });
  const under = $derived(days[at]);

  // The day under the pointer: the whole column answers, not only its bar.
  function point(px: number, box: { left: number; width: number }): void {
    const x = (px - box.left) / box.width;
    at = Math.min(days.length - 1, Math.floor((isRTL() ? 1 - x : x) * days.length));
  }
</script>

<section class="card" aria-labelledby="hissa-history">
  <h2 id="hissa-history">{t('hissahist.title')}</h2>
  <div class="bar">
    <label>
      {t('hissahist.network')}
      <select
        value={String(id)}
        onchange={(e) => {
          chosen = Number(e.currentTarget.value);
          back = 0;
        }}
      >
        {#each networks as n (n.id)}<option value={String(n.id)}>{networkLabel(n)}</option>{/each}
      </select>
    </label>
    <button type="button" disabled={!h?.earlier} onclick={() => back++}>{t('hissahist.older')}</button>
    <button type="button" disabled={back === 0} onclick={() => back--}>{t('hissahist.newer')}</button>
  </div>
  {#if failed}
    <p class="muted" role="status">{t('hissahist.failed')}</p>
  {:else if h}
    <p role="status">
      <b>{t('hissahist.range', { from: date(h.from), to: date(h.to) })}</b>
      <span class="muted">
        · {#if h.days.length === 0}{t('hissahist.none')}{:else}{t(h.cap_mb ? 'hissahist.plan' : 'hissahist.total', { ...parts(h.total), cap: data(h.cap_mb * MB) })}{/if}
      </span>
    </p>
    {#if h.days.length > 0}
      <p class="muted top">{data(total(most))}</p>
      <div
        class="chart"
        role="img"
        aria-label={t('hissahist.chart', { from: date(h.from), to: date(h.to), most: data(total(most)), day: date(most.day) })}
        onpointermove={(e) => point(e.clientX, e.currentTarget.getBoundingClientRect())}
        onpointerleave={() => (at = -1)}
      >
        {#each days as d, i (d.day)}
          <div class="slot" class:on={at === i}>
            <span style:height="{(100 * total(d)) / Math.max(1, total(most))}%" class:some={total(d) > 0}></span>
          </div>
        {/each}
      </div>
      <p class="axis muted"><span>{date(h.from)}</span><span>{date(h.to)}</span></p>
      <p class="tip muted" aria-hidden="true">{under ? words(under) : ''}</p>
      <h3>{t('hissahist.apps')}</h3>
      <ul>
        {#each h.apps as a (a.key)}
          <li>
            <span class="who">{appName(a.key, a.name)}</span>
            <span class="track" aria-hidden="true"><span style:width="{(100 * total(a)) / topApp}%"></span></span>
            <span class="num">{data(total(a))}</span>
          </li>
        {/each}
      </ul>
      <details>
        <summary>{t('hissahist.table')}</summary>
        <div class="table-scroll">
          <table>
            <thead>
              <tr>
                <th>{t('hissahist.col.day')}</th>
                <th class="num">{t('hissahist.col.down')}</th>
                <th class="num">{t('hissahist.col.up')}</th>
                <th class="num">{t('hissahist.col.total')}</th>
              </tr>
            </thead>
            <tbody>
              {#each h.days as d (d.day)}
                <tr><td>{date(d.day)}</td><td class="num">{data(d.in)}</td><td class="num">{data(d.out)}</td><td class="num">{data(total(d))}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      </details>
    {/if}
  {/if}
</section>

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
  .muted {
    color: var(--text-muted);
  }
  h3 {
    font-size: 13px;
    margin: var(--space-3) 0 var(--space-2);
  }
  p {
    margin: 0 0 var(--space-2);
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
    margin-bottom: var(--space-3);
    font-size: 13px;
  }
  button,
  select {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  button {
    cursor: pointer;
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .top,
  .axis,
  .tip {
    font-size: 12px;
    margin: 0;
  }
  .chart {
    display: flex;
    height: 120px;
    border-top: 1px dashed var(--border);
    border-bottom: 1px solid var(--border);
  }
  .slot {
    flex: 1;
    display: flex;
    align-items: flex-end;
    justify-content: center;
    min-width: 0;
    padding: 0 1px;
  }
  .slot.on {
    background: var(--surface-2);
  }
  .slot span {
    width: 100%;
    max-width: 24px;
    background: var(--series-2);
    border-radius: 4px 4px 0 0;
  }
  .slot .some {
    min-height: 2px;
  }
  .axis {
    display: flex;
    justify-content: space-between;
  }
  .tip {
    min-height: 1.5em;
    text-align: center;
  }
  ul {
    list-style: none;
    margin: 0 0 var(--space-3);
    padding: 0;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 3fr) 72px;
    gap: var(--space-2);
    align-items: center;
    padding: 2px 0;
    font-size: 13px;
  }
  .who {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .track span {
    display: block;
    height: 8px;
    background: var(--series-2);
    border-start-end-radius: 4px;
    border-end-end-radius: 4px;
  }
  .num {
    text-align: end;
    font-variant-numeric: tabular-nums;
  }
  summary {
    cursor: pointer;
    font-size: 13px;
  }
</style>
