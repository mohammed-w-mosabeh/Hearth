<script lang="ts">
  import { api } from '../../lib/api';
  import { read, type Ask, type Detail, type Shipped, type Version } from '../../lib/confhist';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import Skeleton from '../Skeleton.svelte';
  import { causeText, kindText, stamp } from './text';
  import DiffView from './DiffView.svelte';

  // One file: what one snapshot changed in it, any two dates, or the file as
  // its package shipped it.
  let { snapshot, entry, path, conffile = false, onundo, onclose }: { snapshot: string; entry: string; path: string; conffile?: boolean; onundo: (a: Ask) => void; onclose: () => void } = $props();

  let detail = $state.raw<Detail | null>(null);
  let shipped = $state.raw<Shipped | null>(null);
  let versions = $state.raw<Version[]>([]);
  let from = $state('');
  let to = $state('');
  let mode = $state<'change' | 'dates' | 'shipped'>('change');
  let side = $state(false);
  let busy = $state(false);
  let failed = $state('');
  let seq = 0;

  async function show<T>(ask: Promise<T>, got: (v: T) => void): Promise<void> {
    const n = ++seq;
    busy = true;
    failed = '';
    try {
      const v = await ask;
      if (n === seq) got(v);
    } catch (err) {
      if (n === seq) failed = failure(err, 'ch.error');
    } finally {
      if (n === seq) busy = false;
    }
  }

  function change(): void {
    mode = 'change';
    void show(read<Detail>('change', { snapshot, entry }), (d) => (detail = d));
  }

  function dates(): void {
    mode = 'dates';
    if (from && to) void show(read<Detail>('compare', { snapshot: from, to, entry }), (d) => (detail = d));
  }

  function fromPackage(): void {
    mode = 'shipped';
    shipped = null;
    void show(api<Shipped>(`/config/shipped/${entry}`, { method: 'POST' }), (s) => (shipped = s));
  }

  $effect(() => {
    const id = entry;
    detail = null;
    versions = [];
    if (conffile) fromPackage();
    else change();
    read<Version[]>('versions', { entry: id }).then(
      (v) => {
        if (id !== entry) return;
        versions = v;
        to = v[0]?.snapshot ?? '';
        from = v[1]?.snapshot ?? to;
      },
      () => {}, // the comparison above says what is wrong
    );
  });

  const label = (v: Version): string => `${stamp(v.time)} · ${kindText(v.kind)}`;
</script>

<section class="panel" aria-labelledby="ch-file">
  <div class="head">
    <h2 id="ch-file"><bdi dir="ltr">/etc/{path}</bdi></h2>
    <button type="button" class="btn" onclick={onclose}>{t('ch.close')}</button>
  </div>
  <div class="row" role="group" aria-label={t('ch.compare')}>
    {#if !conffile}<button type="button" class="btn" aria-pressed={mode === 'change'} onclick={change}>{t('ch.thisChange')}</button>{/if}
    <button type="button" class="btn" aria-pressed={mode === 'dates'} disabled={versions.length < 2} onclick={dates}>{t('ch.dates')}</button>
    <button type="button" class="btn" aria-pressed={mode === 'shipped'} onclick={fromPackage}>{t('ch.shipped')}</button>
    <label class="check"><input type="checkbox" bind:checked={side} /> {t('ch.side')}</label>
  </div>
  {#if mode === 'dates'}
    <div class="row">
      <label>{t('ch.from')} <select bind:value={from} onchange={dates}>{#each versions as v (v.snapshot)}<option value={v.snapshot}>{label(v)}</option>{/each}</select></label>
      <label>{t('ch.to')} <select bind:value={to} onchange={dates}>{#each versions as v (v.snapshot)}<option value={v.snapshot}>{label(v)}</option>{/each}</select></label>
    </div>
  {/if}

  {#if failed}
    <p class="error" role="alert">{failed}</p>
  {:else if busy}
    <Skeleton label={mode === 'shipped' ? t('ch.fetching') : t('ch.loading')} rows={3} />
  {:else if mode === 'shipped' && shipped}
    <p class="muted">{t(shipped.downloaded ? 'ch.shippedFetched' : 'ch.shippedCached', { p: `${shipped.package} ${shipped.version}` })}</p>
    <DiffView diff={shipped.diff} {side} was={t('ch.packages')} is={t('ch.now')} />
  {:else if detail}
    {#if mode === 'change'}
      <p class="muted">{detail.when ? stamp(detail.when) : ''} · {detail.cause ? causeText(detail.cause) : ''}</p>
    {/if}
    <DiffView {detail} {side} />
    {#if detail.refused}
      <p class="muted">{t('ch.noUndo')}</p>
    {/if}
    {#if mode === 'change'}
      <div class="row">
        <button type="button" class="btn" onclick={() => onundo({ snapshot, entries: [entry], side: 'old' })}>{t('ch.undoFile')}</button>
      </div>
    {:else if from}
      <div class="row">
        <button type="button" class="btn" onclick={() => onundo({ snapshot: from, entries: [entry], side: 'new' })}>{t('ch.backTo', { time: stamp(versions.find((v) => v.snapshot === from)?.time ?? 0) })}</button>
      </div>
    {/if}
  {/if}
</section>

<style>
  .panel {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    min-width: 0;
    position: sticky;
    top: 0;
  }
  .head,
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .head {
    justify-content: space-between;
    margin-bottom: var(--space-2);
  }
  .row {
    margin-bottom: var(--space-2);
  }
  h2 {
    font-size: 15px;
    font-family: var(--font-mono);
    margin: 0;
    overflow-wrap: anywhere;
    min-width: 0;
  }
  .btn,
  select {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    max-width: 100%;
  }
  .btn {
    cursor: pointer;
  }
  .btn[aria-pressed='true'] {
    background: var(--surface-2);
    border-color: var(--text-muted);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
  label {
    font-size: 13px;
  }
  .muted {
    color: var(--text-muted);
    font-size: 13px;
    margin: var(--space-1) 0;
  }
  .error {
    color: var(--crit);
    font-size: 13px;
  }
</style>
