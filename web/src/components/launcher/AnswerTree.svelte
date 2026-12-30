<script lang="ts">
  import { isNumber, reachable, step } from '../../lib/cards';
  import { t } from '../../lib/i18n';

  // An app's answer, to pick numbers from. Everything in it is plain text.
  let { answer, full, onpick }: { answer: unknown; full: boolean; onpick: (path: string, key: string, value: unknown, count: boolean) => void } = $props();

  const isMap = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
  const text = (v: unknown): string => (v === null ? 'null' : typeof v === 'string' ? v : String(v));
</script>

{#snippet node(v: unknown, path: string, key: string, ok: boolean, depth: number)}
  {#if Array.isArray(v) || isMap(v)}
    <details open={depth < 2}>
      <summary><bdi>{key || '•'}</bdi> {#if Array.isArray(v)}<span class="l-muted">{t('lc.c.count', { n: v.length })}</span>{/if}</summary>
      {#if Array.isArray(v) && ok}<button type="button" class="l-btn" disabled={full} onclick={() => onpick(path, key, v.length, true)}>{t('lc.c.takeCount', { path: path || '•' })}</button>{/if}
      <ul>
        {#if Array.isArray(v)}
          {#each v as x, i (i)}<li>{@render node(x, step(path, i), String(i), ok, depth + 1)}</li>{/each}
        {:else}
          {#each Object.entries(v) as [k, x] (k)}<li>{@render node(x, step(path, k), k, ok && reachable(k), depth + 1)}</li>{/each}
        {/if}
      </ul>
    </details>
  {:else}
    <span class="row"><bdi class="k">{key}</bdi>
      {#if ok && isNumber(v)}<button type="button" class="l-btn" disabled={full} aria-label={t('lc.c.take', { path: path || '•', value: text(v) })} onclick={() => onpick(path, key, v, false)}><bdi>{text(v)}</bdi></button>{:else}<bdi class="l-muted">{text(v)}</bdi>{/if}
    </span>
  {/if}
{/snippet}

<div class="tree l-ltr">{@render node(answer, '', '', true, 0)}</div>

<style>
  .tree {
    max-height: 260px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-2);
    font-family: var(--font-mono);
    font-size: 12px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding-inline-start: var(--space-4);
  }
  summary {
    cursor: pointer;
    min-height: 24px;
  }
  .row {
    display: flex;
    gap: var(--space-2);
    align-items: center;
    min-height: 26px;
    overflow-wrap: anywhere;
  }
  .k {
    flex: none;
  }
  .l-btn {
    font: inherit;
    padding: 0 var(--space-2);
    min-height: 24px;
    text-align: start;
  }
</style>
