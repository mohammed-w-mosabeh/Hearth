<script lang="ts">
  import { t } from '../lib/i18n';
  import { factKey, findingKey, worstFirst, type Evidence, type Finding } from '../lib/tabib';

  // What a probe found and what it read. Everything named by the system is
  // shown as text.
  let { evidence }: { evidence: Evidence } = $props();

  const words = (f: Finding): string => {
    const k = findingKey(f.code);
    return k ? t(k, { subject: f.subject }) : `${f.code} ${f.subject}`;
  };
  const fact = (key: string): string => {
    const k = factKey(key);
    return k ? t(k) : key;
  };
  const value = (v: string): string => (v === 'yes' ? t('reports.yes') : v === 'no' ? t('reports.no') : v);
</script>

{#each worstFirst(evidence.findings) as f, i (i)}
  <p class="finding" data-level={f.level}>
    {words(f)}
    {#if f.package}<span class="muted">{t('tabib.package', { name: f.package })}</span>{/if}
  </p>
{/each}
{#if evidence.items.length > 0 || evidence.log.length > 0}
  <details>
    <summary>{t('tabib.evidence')}</summary>
    {#each evidence.items as it, i (i)}
      <div class="item">
        <b><bdi>{it.name}</bdi></b>
        {#each it.facts as f, j (j)}<div class="fact"><span class="muted">{fact(f.key)}</span> <bdi>{value(f.value)}</bdi></div>{/each}
      </div>
    {/each}
    {#if evidence.log.length > 0}
      <p class="muted small">{t('tabib.log')}</p>
      <pre dir="ltr">{evidence.log.join('\n')}</pre>
    {/if}
  </details>
{/if}

<style>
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
  .finding[data-level='fail'] {
    color: var(--crit);
  }
  .finding[data-level='warn'] {
    color: var(--warn);
  }
  .item {
    margin: var(--space-1) 0;
    overflow-wrap: anywhere;
  }
  .fact {
    display: inline-block;
    margin-inline-start: var(--space-3);
  }
  summary {
    cursor: pointer;
    color: var(--text-muted);
  }
  pre {
    margin: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: 12px;
  }
</style>
