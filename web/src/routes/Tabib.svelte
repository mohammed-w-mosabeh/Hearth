<script lang="ts">
  import Skeleton from '../components/Skeleton.svelte';
  import StatusMark from '../components/StatusMark.svelte';
  import TabibEvidence from '../components/TabibEvidence.svelte';
  import TabibFixes from '../components/TabibFixes.svelte';
  import TabibKernel from '../components/TabibKernel.svelte';
  import TabibGuided from '../components/TabibGuided.svelte';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { unavailableKey } from '../lib/hissa';
  import { locale, t } from '../lib/i18n';
  import {
    mark,
    modelName,
    pending,
    probeKey,
    statusKey,
    type MachineReply,
    type TabibLive,
    type TabibRun,
  } from '../lib/tabib';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';

  // Tabib (docs/specs/hissa-tabib.md): the machine card, a read-only
  // diagnosis, the checks that need the user, and the fixes. Results arrive one by one on topic "tabib".
  let { live }: { live: Live } = $props();

  let machine = $state.raw<MachineReply | null>(null);
  let runs = $state.raw<TabibRun[]>([]);
  let run = $state.raw<TabibRun | null>(null);
  let failed = $state('');
  let starting = $state(false);

  async function load(): Promise<void> {
    try {
      const [m, l] = await Promise.all([api<MachineReply>('/tabib/machine'), api<{ runs: TabibRun[] }>('/tabib/runs')]);
      machine = m;
      runs = l.runs;
      const last = l.runs[0];
      if (last && run === null) await show(last.id);
      failed = '';
    } catch (err) {
      failed = failure(err, 'tabib.error');
    }
  }

  async function show(id: number): Promise<void> {
    try {
      run = await api<TabibRun>(`/tabib/runs/${id}`);
    } catch {
      toast(t('tabib.error'), { tone: 'error' });
    }
  }

  async function refresh(): Promise<void> {
    const going = runs.find((r) => r.state === 'running');
    if (!going) return;
    try {
      take(await api<TabibRun>(`/tabib/runs/${going.id}`));
    } catch {
      // the next try is seconds away
    }
  }

  function take(r: TabibRun): void {
    if (run === null || run.id === r.id || r.state === 'running') run = r;
    runs = runs.some((x) => x.id === r.id) ? runs.map((x) => (x.id === r.id ? r : x)) : [r, ...runs];
  }

  $effect(() => {
    void load();
    return live.subscribe('tabib', (data) => {
      const l = data as TabibLive;
      if (l && typeof l === 'object' && l.run) take(l.run);
    });
  });

  async function start(): Promise<void> {
    starting = true;
    try {
      const r = await api<TabibRun>('/tabib/runs', { method: 'POST' });
      // The first results can arrive before this answer.
      if (run?.id !== r.id) take(r);
    } catch (err) {
      toast(failure(err, 'tabib.start.failed'), { tone: 'error' });
    } finally {
      starting = false;
    }
  }

  const running = $derived(runs.some((r) => r.state === 'running'));
  // An update can be lost while the socket reconnects; without this the
  // page would say "Checking" for good.
  $effect(() => {
    if (!running) return;
    const timer = setInterval(() => void refresh(), 5000);
    return () => clearInterval(timer);
  });
  const when = (iso: string): string => new Date(iso).toLocaleString(locale());
  const name = (probe: string): string => {
    const k = probeKey(probe);
    return k ? t(k) : probe;
  };
  const summary = (r: TabibRun): string =>
    t('tabib.summary', { pass: r.counts.pass ?? 0, partial: r.counts.partial ?? 0, fail: r.counts.fail ?? 0, skipped: r.counts.skipped ?? 0 });
</script>

<header>
  <h1>{t('tabib.title')}</h1>
  <p class="muted">{t('tabib.intro')}</p>
</header>

{#if failed}
  <p class="muted" role="status">{failed}</p>
{:else if machine === null}
  <Skeleton label={t('tabib.title')} />
{:else}
  <section class="card" aria-labelledby="tabib-machine">
    <h2 id="tabib-machine">{t('tabib.machine')}</h2>
    {#if !machine.available}
      <p><b>{t('tabib.unavailable')}</b></p>
      <p class="muted">{t(unavailableKey(machine.unavailable))}</p>
    {/if}
    {#if machine.machine}
      {@const m = machine.machine.machine}
      <p class="model">{modelName(m) || t('tabib.machine.unknown')}</p>
      <dl>
        {#if m.product_name}<dt>{t('tabib.machine.product')}</dt><dd><bdi>{m.product_name}</bdi></dd>{/if}
        {#if m.board_name}<dt>{t('tabib.machine.board')}</dt><dd><bdi>{m.board_name}</bdi></dd>{/if}
        {#if m.bios_version}<dt>{t('tabib.machine.bios')}</dt><dd><bdi>{m.bios_version}</bdi> <span class="muted" dir="ltr">{m.bios_date}</span></dd>{/if}
        {#if m.cpu}<dt>{t('tabib.machine.cpu')}</dt><dd><bdi>{m.cpu}</bdi></dd>{/if}
        {#each m.gpus as g, i (i)}
          <dt>{t('tabib.machine.gpu')}</dt>
          <dd><bdi>{g.name || g.id}</bdi> <span class="muted" dir="ltr">{g.driver}</span></dd>
        {/each}
        <dt>{t('tabib.machine.kernel')}</dt><dd dir="ltr" class="start">{m.kernel}</dd>
        <dt>{t('tabib.machine.os')}</dt><dd><bdi>{m.os}</bdi></dd>
      </dl>
      <p class="muted small">{t('tabib.machine.private')}</p>
    {/if}
  </section>

  <TabibKernel {live} />

  <section class="card" aria-labelledby="tabib-results">
    <div class="head">
      <h2 id="tabib-results">{t('tabib.results')}</h2>
      <button type="button" class="btn primary" disabled={starting || running || !machine.available} onclick={() => void start()}>
        {t(running ? 'tabib.running' : 'tabib.start')}
      </button>
    </div>
    {#if run === null}
      <p class="muted">{t('tabib.none')}</p>
    {:else}
      {@const left = pending(run)}
      <p class="muted" role="status">
        {when(run.started_at)} · <span dir="ltr">{run.kernel}</span> ·
        {#if run.state === 'running'}
          {t('tabib.progress', { done: (run.results ?? []).length, total: (run.probes ?? []).length })}
        {:else}
          {summary(run)}
        {/if}
        {#if run.state === 'interrupted'}<br />{t('tabib.interrupted')}{/if}
      </p>
      <ul class="results">
        {#each run.results ?? [] as r (r.probe)}
          <li>
            <div class="row">
              <StatusMark kind={mark(r.status)} label={t(statusKey(r.status))} />
              <b>{name(r.probe)}</b>
              <span class="muted" aria-hidden="true">{t(statusKey(r.status))}</span>
            </div>
            <TabibEvidence evidence={r.evidence} />
          </li>
        {/each}
        {#if run.state === 'running'}
          {#each left as p (p)}
            <li class="muted">{name(p)}</li>
          {/each}
        {/if}
      </ul>
      <p class="muted small">{t('tabib.auto_only')}</p>
    {/if}
  </section>

  <TabibGuided {live} available={machine.available} busy={starting || running} />

  <TabibFixes {live} busy={starting || running} runKey={`${runs[0]?.id ?? 0}:${runs[0]?.state ?? ''}`} />

  {#if runs.length > 1}
    <section class="card" aria-labelledby="tabib-history">
      <h2 id="tabib-history">{t('tabib.history')}</h2>
      <ul class="history">
        {#each runs as r (r.id)}
          <li>
            <button type="button" class="btn" aria-pressed={run?.id === r.id} disabled={running} onclick={() => void show(r.id)}>{when(r.started_at)}</button>
            <span class="muted">{summary(r)} · <span dir="ltr">{r.kernel}</span></span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
{/if}

<style>
  header {
    margin-bottom: var(--space-3);
  }
  h1 {
    margin: 0;
  }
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
  .head {
    display: flex;
    justify-content: space-between;
    align-items: start;
    gap: var(--space-3);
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
  .model {
    font-size: 1.25rem;
    font-weight: 600;
  }
  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-1) var(--space-3);
    margin: var(--space-2) 0;
  }
  dt {
    color: var(--text-muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  dd.start {
    justify-self: start;
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0;
    padding: 0;
  }
  .results li {
    border-top: 1px solid var(--border);
    padding: var(--space-2) 0;
  }
  .row {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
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
  .btn[aria-pressed='true'] {
    border-color: var(--accent);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .history li {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--space-2);
    padding: var(--space-1) 0;
  }
</style>
