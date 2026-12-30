<script lang="ts">
  import { t } from '../../lib/i18n';
  import { place, type Reason } from '../../lib/updates';
  import NewsPanel from './NewsPanel.svelte';
  import { stamp } from './text';

  // One package that stays as it is: why, by what evidence, and the way out.
  let { r, busy, onunhold, onupdate }: { r: Reason; busy: boolean; onunhold: () => void; onupdate: () => void } = $props();
  let open = $state(false);

  const names = (l: Reason['add']): string => (l ?? []).map((s) => [s.name, s.new ?? s.old].filter(Boolean).join(' ')).join(', ');
</script>

<li>
  <div class="row">
    <strong><bdi dir="ltr">{r.name}</bdi></strong>
    <bdi class="muted" dir="ltr">{r.installed}{r.newest ? ` → ${r.newest}` : ''}</bdi>
    {#if r.security}<span class="chip sec">{t('upd.security')}</span>{/if}
    {#if r.kind === 'held'}<button type="button" class="btn" disabled={busy} onclick={onunhold}>{t('upd.unhold')}</button>{/if}
    {#if r.kind === 'changes'}<button type="button" class="btn" disabled={busy} onclick={onupdate}>{t('upd.fullUpgrade')}</button>{/if}
    {#if r.kind === 'restart'}<a class="btn" href="#/services?q={encodeURIComponent(r.services?.[0] ?? '')}">{t('upd.toServices')}</a>{/if}
    {#if r.newest}<button type="button" class="btn" aria-expanded={open} onclick={() => (open = !open)}>{t('upd.whatsNew')}</button>{/if}
  </div>
  {#if r.kind === 'held' && r.since}<p>{t('upd.heldSince', { time: stamp(r.since) })}</p>{/if}
  {#if r.kind === 'pinned'}<p>{t('upd.pinnedAt', { place: place(r) || '–', n: r.priority ?? 0 })}</p>{/if}
  {#if r.kind === 'phased'}<p>{t('upd.phasedAt', { n: r.percent ?? 0 })}</p>{/if}
  {#if r.kind === 'other_source' || r.kind === 'disabled_source'}<p>{t('upd.newerIn', { source: r.source ?? '', place: place(r) || '–' })}</p>{/if}
  {#if r.add?.length}<p>{t('upd.adds')} <bdi dir="ltr">{names(r.add)}</bdi></p>{/if}
  {#if r.remove?.length}<p class="warn">{t('upd.removes')} <bdi dir="ltr">{names(r.remove)}</bdi></p>{/if}
  {#if r.chain?.length}
    <ol dir="ltr">{#each r.chain as c, i (i)}<li><code>{c}</code></li>{/each}</ol>
  {/if}
  {#if r.detail?.length}
    <details><summary>{t('upd.aptSays')}</summary><pre dir="ltr">{r.detail.join('\n')}</pre></details>
  {/if}
  {#if r.kind === 'restart' && r.services?.length}<p>{t('upd.stillOld')} <bdi dir="ltr">{r.services.join(', ')}</bdi></p>{/if}
  {#if open}<NewsPanel name={r.name} arch={r.arch} />{/if}
</li>

<style>
  li {
    padding: var(--space-1) 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
    align-items: center;
  }
  p {
    margin: 2px 0;
  }
  ol {
    margin: 2px 0;
    padding-inline-start: var(--space-4);
  }
  code,
  pre {
    font-family: var(--font-mono);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
  }
  .warn {
    color: var(--crit);
  }
  .chip {
    font-size: 11px;
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 var(--space-2);
  }
  .chip.sec {
    border-color: var(--crit);
  }
  .btn {
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: 2px var(--space-2);
    cursor: pointer;
    text-decoration: none;
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
