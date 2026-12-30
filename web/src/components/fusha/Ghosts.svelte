<script lang="ts">
  import { exact, type Ghost } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { t } from '../../lib/i18n';
  import { formatInspect } from '../../lib/inspect';
  import { inspectHref } from '../../lib/router.svelte';

  // Files deleted while a program still has them open. The link opens the
  // service or container in the drawer, where the restart is.
  let { items, busy, onall }: { items: Ghost[]; busy: boolean; onall: () => void } = $props();
  const link = (g: Ghost): string =>
    inspectHref(formatInspect(g.container ? { kind: 'container', id: g.container } : { kind: 'unit', scope: g.user_unit ? 'user' : 'system', name: g.unit ?? '' }));
</script>

<p class="muted">{t('fusha.ghost.about')}</p>
<button type="button" disabled={busy} onclick={onall}>{t('fusha.ghost.all')}</button>
<ul class="rows">
  {#each items as g (`${g.pid}${g.path}`)}
    <li>
      <span class="who">
        <b>{g.name}</b> <span class="muted">{t('fusha.ghost.pid', { n: g.pid })}</span>
        <span class="muted mono path" dir="ltr">{g.path}</span>
        {#if g.container || g.unit}<a href={link(g)}>{t('fusha.ghost.restart', { size: data(g.bytes) })}</a>{:else}<span class="muted">{t('fusha.ghost.close')}</span>{/if}
      </span>
      <span class="size" title={exact(g.bytes)}>{data(g.bytes)}</span>
    </li>
  {:else}
    <li>{t('fusha.ghost.none')}</li>
  {/each}
</ul>
