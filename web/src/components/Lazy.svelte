<script lang="ts">
  import EmptyState from './EmptyState.svelte';
  import Skeleton from './Skeleton.svelte';
  import { t } from '../lib/i18n';
  import { parts } from '../lib/lazy';

  // A part of the page that loads when it is first shown. After an update of
  // Hearth an open tab can ask for a file that is gone: then it says so.
  let { part, props = {} }: { part: keyof typeof parts; props?: Record<string, unknown> } = $props();
</script>

{#await parts[part]()}
  <Skeleton label={t('lazy.loading')} />
{:then Part}
  <Part {...props} />
{:catch}
  <EmptyState inline title={t('lazy.failed')} body={t('lazy.failedBody')}>
    <button type="button" onclick={() => location.reload()}>{t('lazy.reload')}</button>
  </EmptyState>
{/await}

<style>
  button {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
</style>
