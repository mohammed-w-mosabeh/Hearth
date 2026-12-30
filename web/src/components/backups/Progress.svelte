<script lang="ts">
  import type { Job } from '../../lib/backups';
  import { bytes, duration } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';

  let { job }: { job: Pick<Job, 'progress'> } = $props();
  const p = $derived(job.progress);
  const bar = $derived(!!p && p.percent > 0 && ['save', 'restore', 'sample', 'rehearsal'].includes(p.phase));
</script>

<p role="status">
  {t(`fb.phase.${p?.phase ?? 'open'}` as MessageKey)}
  {#if p?.phase === 'look' && p.files > 0}{t('fb.files', { n: p.files })}{/if}
  {#if bar && p && p.total > 0}{t('fb.sofar', { done: bytes(p.bytes), total: bytes(p.total) })}{#if p.left > 0}
    {t('fb.left', { time: duration(p.left) })}{/if}{/if}
</p>
{#if bar && p}<progress max="100" value={p.percent} aria-label={t(`fb.phase.${p.phase}` as MessageKey)}></progress>{/if}

<style>
  p { font-size: 13px; margin: var(--space-1) 0; }
  progress { width: 100%; max-width: 30em; accent-color: var(--accent); }
</style>
