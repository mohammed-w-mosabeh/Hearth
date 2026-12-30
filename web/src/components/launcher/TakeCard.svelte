<script lang="ts">
  import { flushSync, mount, unmount } from 'svelte';
  import Icon from '../Icon.svelte';
  import { api } from '../../lib/api';
  import { layoutOf } from '../../lib/arrange';
  import { exportName } from '../../lib/backup';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import type { Launcher } from '../../lib/launch';
  import { bookmarks, download, exported, page } from '../../lib/launcherExport';

  // The Launcher to take along, made here in the browser.
  let { data }: { data: Launcher } = $props();
  let error = $state('');

  const all = $derived(exported(data.services, layoutOf(data.services, data.layout)));

  /** A built-in icon as the text of its SVG. */
  function picture(name: string): string {
    const box = document.createElement('div');
    const it = mount(Icon, { target: box, props: { name, size: 24 } });
    flushSync();
    const svg = box.querySelector('svg');
    const text = svg ? new XMLSerializer().serializeToString(svg) : '';
    void unmount(it);
    return text;
  }

  async function file(): Promise<void> {
    try {
      download(exportName(new Date()), 'application/json', JSON.stringify(await api<unknown>('/backup/export'), null, 2));
      error = '';
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }
</script>

<h3 id="launcher-take">{t('launch.t.title')}</h3>
<p class="l-hint">{t('launch.t.intro')}</p>
<ul aria-labelledby="launcher-take">
  <li><button type="button" class="l-btn" onclick={() => download('hearth-launcher.html', 'text/html', page(all, t('launch.title'), picture))}>{t('launch.t.page')}</button><span class="l-hint">{t('launch.t.pageHint')}</span></li>
  <li><button type="button" class="l-btn" onclick={() => download('hearth-bookmarks.html', 'text/html', bookmarks(all))}>{t('launch.t.bookmarks')}</button><span class="l-hint">{t('launch.t.bookmarksHint')}</span></li>
  <li><button type="button" class="l-btn" onclick={file}>{t('launch.t.file')}</button><span class="l-hint">{t('launch.t.fileHint')}</span></li>
</ul>
{#if error}<p class="l-err" role="alert">{error}</p>{/if}

<style>
  h3 {
    font-size: 14px;
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-3);
  }
  .l-hint {
    flex: 1 1 200px;
  }
</style>
