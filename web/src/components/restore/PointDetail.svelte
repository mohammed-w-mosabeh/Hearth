<script lang="ts">
  import { read, type Ask, type List as Files, type Row } from '../../lib/confhist';
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';
  import { itemId, point, type Point } from '../../lib/restore';
  import Lazy from '../Lazy.svelte';
  import Skeleton from '../Skeleton.svelte';

  // Everything one point holds: each package with where its old version came
  // from, and the settings files the update changed, to put back one by one.
  let { id }: { id: string } = $props();

  const SHOW = 40;
  let p = $state.raw<Point | null>(null);
  let files = $state.raw<Row[]>([]);
  let failed = $state('');
  let all = $state(false);
  let ask = $state.raw<Ask | null>(null);

  $effect(() => {
    void load(id);
  });

  async function load(which: string): Promise<void> {
    try {
      p = await point(which);
      const after = p.after?.snapshot;
      if (after && after !== p.snapshot) files = (await read<Files>('snapshot', { snapshot: after }).catch(() => null))?.changes ?? [];
    } catch (err) {
      failed = failure(err, 'rp.error');
    }
  }
</script>

{#if failed}<p class="error" role="alert">{failed}</p>
{:else if !p}<Skeleton label={t('rp.loading')} rows={3} />
{:else}
  {@const v = p}
  <p class="muted">{t('rp.holds', { n: v.count })} <bdi dir="ltr">{v.state.kernel}</bdi></p>
  {#if v.changes.length > 0}
    <div class="scroll">
      <table>
        <thead><tr><th>{t('rp.package')}</th><th>{t('rp.versions')}</th><th>{t('rp.saved')}</th></tr></thead>
        <tbody>
          {#each all ? v.changes : v.changes.slice(0, SHOW) as c (itemId(c))}
            <tr>
              <td><bdi dir="ltr">{c.name}</bdi></td>
              <td><bdi dir="ltr">{c.old ?? '–'} → {c.new ?? (v.after ? '–' : '?')}</bdi></td>
              <td>{#if c.file}{t(`rp.from.${c.file.from}` as MessageKey)} <span class="muted">{bytes(c.file.size)}</span>{:else if c.old}<span class="bad">{t(`rp.not.${c.not ?? 'failed'}` as MessageKey)}</span>{:else}{t('rp.new')}{/if}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if !all && v.changes.length > SHOW}<button type="button" class="btn" onclick={() => (all = true)}>{t('rp.showAll', { n: v.changes.length })}</button>{/if}
  {/if}
  {#if files.length > 0}
    <h3>{t('rp.files', { n: files.length })}</h3>
    <p class="muted">{t('rp.filesBody')}</p>
    <ul>
      {#each files.slice(0, SHOW) as f (f.id)}
        <li><bdi dir="ltr"><code>/etc/{f.path}</code></bdi> <button type="button" class="btn" onclick={() => (ask = { snapshot: v.after?.snapshot ?? '', entries: [f.id], side: 'old' })}>{t('rp.fileBack')}</button></li>
      {/each}
    </ul>
    <a href="#/config">{t('rp.toConfig')}</a>
  {/if}
  {#if ask}<Lazy part="configUndo" props={{ ask, onclose: () => (ask = null), ondone: () => undefined }} />{/if}
{/if}

<style>
  .scroll {
    overflow-x: auto;
  }
  table {
    border-collapse: collapse;
    font-size: 13px;
    width: 100%;
  }
  th,
  td {
    text-align: start;
    padding: 2px var(--space-3) 2px 0;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  h3 {
    font-size: 13px;
    margin: var(--space-3) 0 0;
  }
  ul {
    margin: 0;
    padding-inline-start: var(--space-4);
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  code {
    font-family: var(--font-mono);
    font-size: 12px;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
  }
  .bad,
  .error {
    color: var(--crit);
  }
  a {
    font-size: 13px;
    color: var(--accent);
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
  }
</style>
