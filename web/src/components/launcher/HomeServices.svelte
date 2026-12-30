<script lang="ts">
  import './launcher.css';
  import EmptyState from '../EmptyState.svelte';
  import ServiceIcon from './ServiceIcon.svelte';
  import StateMark from './StateMark.svelte';
  import { api } from '../../lib/api';
  import { layoutOf } from '../../lib/arrange';
  import { t } from '../../lib/i18n';
  import { addressOf, safeLink, countOpen, targetOf, withIcons, type Launcher, type LauncherMsg, type Status } from '../../lib/launch';
  import { shownState } from '../../lib/launcher';
  import { href } from '../../lib/router.svelte';
  import type { Live } from '../../lib/ws';

  // The favourites on Home, or without any the first services. While they are on screen hearthd checks them.
  let { live }: { live: Live } = $props();
  const MOST = 12;

  let data = $state.raw<Launcher | null>(null);
  let status = $state.raw<Record<string, Status>>({});

  $effect(() => {
    api<Launcher>('/launcher')
      .then((r) => {
        data = withIcons(r);
        status = { ...r.status, ...status };
      })
      .catch(() => {}); // Home's own banner says when Hearth does not answer
    return live.subscribe('launcher', (m) => {
      const msg = m as LauncherMsg;
      if (msg?.kind === 'status' && msg.status) status = msg.status;
    });
  });

  const seen = $derived.by(() => {
    if (!data) return [];
    const by = new Map(data.services.map((s) => [s.id, s]));
    return layoutOf(data.services, data.layout).services.flatMap((p) => by.get(p.id) ?? []).filter((s) => !s.hidden && !by.has(s.parent_id));
  });
  const favourites = $derived(seen.filter((s) => s.favourite));
  const row = $derived(favourites.length > 0 ? favourites : seen.slice(0, MOST));
</script>

{#if data}
  <section aria-labelledby="home-services">
    <header class="l-row">
      <h2 id="home-services">{t(favourites.length > 0 ? 'launch.h.favourites' : 'launch.h.title')}</h2>
      <a href={href('launcher')}>{favourites.length === 0 && seen.length > MOST ? t('launch.h.more', { n: seen.length - MOST }) : t('launch.h.all')}</a>
    </header>
    {#if data.services.length === 0}
      <EmptyState inline icon="globe" body={t('launch.empty')}><a class="l-btn" href="#/launcher?add=1">{t('launch.add')}</a></EmptyState>
    {:else}
      <ul>
        {#each row as s (s.id)}
          {@const url = safeLink(addressOf(s, status[String(s.id)]))}
          <li>
            <a href={url} target={url ? targetOf(url, s.same_tab) : undefined} rel="noopener noreferrer" title={url} onclick={() => countOpen(s.id)}>
              <ServiceIcon service={s} size={28} /><span class="name"><bdi>{s.name}</bdi></span><StateMark state={shownState(s, status[String(s.id)])} wordless />
            </a>
          </li>
        {/each}
      </ul>
    {/if}
  </section>
{/if}

<style>
  section {
    margin-bottom: var(--space-6);
  }
  header {
    justify-content: space-between;
    margin-bottom: var(--space-3);
    font-size: 13px;
  }
  h2 {
    font-size: 16px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
    gap: var(--space-2);
  }
  li a {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2);
    font-size: 13px;
    color: var(--text);
    text-decoration: none;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
  }
  li a:hover {
    border-color: var(--accent);
  }
  .name {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
