<script lang="ts">
  import { t, type MessageKey } from '../../lib/i18n';
  import type { Trouble } from '../../lib/restore';

  let { trouble }: { trouble: Trouble[] } = $props();
</script>

<ul>
  {#each trouble as x, i (i)}
    <li>
      {t(`rp.trouble.${x.kind}` as MessageKey, { unit: x.unit ?? '', port: x.port ?? 0 })}
      {#if x.lines?.length}
        <details>
          <summary>{t('rp.lines')}</summary>
          <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
          <pre tabindex="0" dir="ltr">{x.lines.join('\n')}</pre>
        </details>
      {/if}
    </li>
  {/each}
</ul>

<style>
  ul {
    margin: var(--space-1) 0;
    padding-inline-start: var(--space-4);
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  summary {
    cursor: pointer;
    font-size: 12px;
    color: var(--text-muted);
  }
  pre {
    font-family: var(--font-mono);
    font-size: 12px;
    max-height: 220px;
    overflow: auto;
    margin: var(--space-1) 0;
    padding: var(--space-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
  }
</style>
