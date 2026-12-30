<script lang="ts">
  import { exact, daysSince, type Project } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';

  let { projects, onkeep, onrebuild }: { projects: Project[]; onkeep: (p: Project) => void; onrebuild: (p: Project) => void } = $props();
  const now = Date.now();

  function when(p: Project): string {
    if (p.running) return t('fusha.running');
    const d = daysSince(p.last_activity, now);
    return d === null ? '–' : d === 0 ? t('fusha.today') : t('fusha.ago', { n: d });
  }
</script>

{#if projects.length === 0}
  <p class="muted">{t('fusha.projects.none')}</p>
{:else}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="table-scroll" tabindex="0" role="region" aria-label={t('fusha.tab.projects')}>
    <table>
      <thead>
        <tr>
          <th>{t('fusha.col.project')}</th>
          <th class="num">{t('fusha.col.source')}</th>
          <th class="num">{t('fusha.col.artifacts')}</th>
          <th>{t('fusha.col.activity')}</th>
          <th>{t('fusha.col.git')}</th>
          <th><span class="visually-hidden">{t('fusha.col.do')}</span></th>
        </tr>
      </thead>
      <tbody>
        {#each projects as p (p.id)}
          {@const name = p.path.slice(p.path.lastIndexOf('/') + 1)}
          <tr>
            <td>{name} <span class="muted">{p.types.join(', ')}</span><div class="muted mono path" dir="ltr">{p.path}</div></td>
            <td class="num" title={exact(p.source)}>{data(p.source)}</td>
            <td class="num" title={exact(p.artifacts)}>{data(p.artifacts)}</td>
            <td>{when(p)}</td>
            <td>{t(`fusha.git.${p.git}` as MessageKey)}</td>
            <td>
              <button type="button" aria-pressed={p.keep} disabled={p.keep_file} title={p.keep_file ? t('fusha.keep.file') : undefined} aria-label={t('fusha.keep.for', { name })} onclick={() => onkeep(p)}>{t('fusha.keep')}</button>
              {#if p.rebuild}<button type="button" disabled={p.build === 'running'} aria-label={t('fusha.rebuild.for', { name })} onclick={() => onrebuild(p)}>{t('fusha.rebuild')}</button>{/if}
              {#if p.build}<div class="muted">{t(`fusha.rebuild.${p.build}`)}</div>{/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}
