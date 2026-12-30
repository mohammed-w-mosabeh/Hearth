<script lang="ts">
  import { pairs, whyKey, type Detail, type Diff, type Side } from '../../lib/confhist';
  import { t } from '../../lib/i18n';

  // One file in two states: its content line by line, then what else changed.
  let { detail, diff = detail?.diff, side = false, was, is }: { detail?: Detail; diff?: Diff; side?: boolean; was?: string; is?: string } = $props();

  const meta = $derived.by(() => {
    const a = detail?.old;
    const b = detail?.new;
    const out: { label: string; a: string; b: string }[] = [];
    if (!a && !b) return out;
    const row = (label: string, f: (s: Side) => string): void => {
      const [x, y] = [a ? f(a) : '', b ? f(b) : ''];
      if (x !== y) out.push({ label, a: x, b: y });
    };
    row(t('ch.mode'), (s) => s.mode);
    row(t('ch.owner'), (s) => `${s.user}:${s.group}`);
    row(t('ch.acl'), (s) => (s.acl ?? []).join(' '));
    row(t('ch.attrs'), (s) => (s.attrs ?? []).join(' '));
    row(t('ch.link'), (s) => s.link ?? '');
    return out;
  });
  const why = $derived(detail?.new?.why || detail?.old?.why || '');
</script>

{#if diff?.binary}
  <p class="muted">{t('ch.binary')}</p>
{:else if diff?.same}
  <p class="muted">{t('ch.same')}</p>
{:else if diff && side}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
  <div class="box" dir="ltr" tabindex="0" role="region" aria-label={t('ch.diff')}>
    <table>
      <thead><tr><th scope="col" dir="auto">{was ?? t('ch.before')}</th><th scope="col" dir="auto">{is ?? t('ch.after')}</th></tr></thead>
      <tbody>
        {#each pairs(diff.lines) as p, i (i)}
          {#if p.gap}<tr><td class="gap" colspan="2">…</td></tr>
          {:else}
            <tr>
              <td class:del={p.a?.op === '-'} class:masked={p.a?.masked}>{p.a?.text ?? ''}{#if p.a?.masked} <small dir="auto">{t('ch.masked')}</small>{/if}</td>
              <td class:add={p.b?.op === '+'} class:masked={p.b?.masked}>{p.b?.text ?? ''}{#if p.b?.masked} <small dir="auto">{t('ch.masked')}</small>{/if}</td>
            </tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
{:else if diff}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
  <pre class="box" dir="ltr" tabindex="0">{#each diff.lines as l, i (i)}{#if l.gap}<span class="gap">…
</span>{:else}<span class:add={l.op === '+'} class:del={l.op === '-'} class:masked={l.masked}>{l.op} {l.text}{#if l.masked} <small dir="auto">{t('ch.masked')}</small>{/if}
</span>{/if}{/each}</pre>
{:else if why}
  <p class="muted">{t(whyKey(why))}</p>
{/if}
{#if diff?.truncated}<p class="muted">{t('ch.cut')}</p>{/if}
{#if meta.length > 0}
  <dl>
    {#each meta as m (m.label)}
      <dt>{m.label}</dt>
      <dd dir="ltr"><code>{m.a || '–'}</code> → <code>{m.b || '–'}</code></dd>
    {/each}
  </dl>
{/if}

<style>
  .box {
    font-family: var(--font-mono);
    font-size: 12px;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-2);
    margin: var(--space-2) 0;
    max-height: 420px;
    overflow: auto;
  }
  table {
    border-collapse: collapse;
    width: 100%;
    table-layout: fixed;
  }
  th {
    font: inherit;
    color: var(--text-muted);
    text-align: start;
    padding: 0 var(--space-2) var(--space-1);
  }
  td {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    vertical-align: top;
    padding: 0 var(--space-2);
  }
  td + td {
    border-inline-start: 1px solid var(--border);
  }
  .add {
    color: var(--ok);
  }
  .del {
    color: var(--crit);
  }
  .gap,
  .muted,
  .masked small {
    color: var(--text-muted);
  }
  .masked small {
    font-family: var(--font-ui, inherit);
  }
  .muted {
    font-size: 13px;
    margin: var(--space-2) 0;
  }
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 2px var(--space-3);
    font-size: 13px;
    margin: var(--space-2) 0 0;
  }
  dt {
    color: var(--text-muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
    text-align: start;
  }
</style>
