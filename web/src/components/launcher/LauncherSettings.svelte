<script lang="ts">
  import './launcher.css';
  import HostForm from './HostForm.svelte';
  import SearchCard from './SearchCard.svelte';
  import TakeCard from './TakeCard.svelte';
  import ServiceForm, { type Editing } from './ServiceForm.svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import { safeLink, targetOf, withIcons, type Host, type Launcher } from '../../lib/launch';
  import { emptyDraft } from '../../lib/launcher';
  import { href } from '../../lib/router.svelte';

  // Settings > Launcher: add a service by its address, the hosts, the search.
  let data = $state.raw<Launcher | null>(null);
  let error = $state('');
  let editing = $state.raw<Editing | null>(null);
  let host = $state.raw<Omit<Host, 'self'> | null>(null);
  let saved = $state.raw<{ name: string; url: string; sameTab: boolean } | null>(null);

  async function load(): Promise<void> {
    try {
      data = withIcons(await api<Launcher>('/launcher'));
      error = '';
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }
  $effect(() => void load());

  const count = (id: number): number => (data?.services ?? []).filter((s) => s.host_id === id).length;
</script>

<div class="columns">
  <section class="card" aria-labelledby="launcher-add">
    <h3 id="launcher-add">{t('launch.c.title')}</h3>
    <p class="l-hint">{t('launch.c.intro')}</p>
    <div class="l-row">
      <button type="button" class="l-btn primary" onclick={() => (editing = { id: null, draft: emptyDraft() })}>{t('launch.add')}</button>
      <a class="l-btn" href={href('launcher')}>{t('launch.c.open')}</a>
    </div>
    {#if saved}
      {@const url = safeLink(saved.url)}
      <p role="status">{t('launch.saved', { name: saved.name })} {#if url}<a href={url} target={targetOf(url, saved.sameTab)} rel="noopener noreferrer">{t('launch.openNow', { name: saved.name })}</a>{/if}</p>
    {/if}
    {#if error}<p class="l-err" role="alert">{error}</p>{/if}

    <h3 id="launcher-hosts">{t('launch.c.hosts')}</h3>
    <p class="l-hint">{t('launch.c.hostsHint')}</p>
    <table aria-labelledby="launcher-hosts">
      <thead><tr><th scope="col">{t('launch.c.host')}</th><th scope="col">{t('launch.c.addresses')}</th><th scope="col" class="num">{t('launch.c.services')}</th><th scope="col"><span class="visually-hidden">{t('launch.c.actions')}</span></th></tr></thead>
      <tbody>
        {#each data?.hosts ?? [] as h (h.id)}
          <tr>
            <td><strong>{h.self ? t('launch.c.self') : h.name}</strong></td>
            <td class:mono={!h.self} class:l-muted={h.self}>{h.self ? t('launch.c.selfAddress') : h.addresses.join(', ')}</td>
            <td class="num">{count(h.id)}</td>
            <td class="act">{#if !h.self}<button type="button" class="l-btn" aria-label={t('launch.c.editHostOf', { name: h.name })} onclick={() => (host = h)}>{t('launch.c.editHost')}</button>{/if}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    <div><button type="button" class="l-btn" onclick={() => (host = { id: 0, name: '', addresses: [] })}>{t('launch.c.addHost')}</button></div>
  </section>
  {#if data && data.services.length > 0}<section class="card"><TakeCard {data} /></section>{/if}
  <section class="card"><SearchCard /><p class="l-hint">{t('launch.c.left')}</p></section>
</div>

<ServiceForm
  {editing}
  services={data?.services ?? []}
  hosts={data?.hosts ?? []}
  onsaved={(_, d) => {
    editing = null;
    saved = { name: d.name, url: d.url, sameTab: d.same_tab };
    void load();
  }}
  oncancel={() => (editing = null)}
/>
<HostForm
  {host}
  used={host !== null && count(host.id) > 0}
  ondone={() => {
    host = null;
    void load();
  }}
  oncancel={() => (host = null)}
/>

<style>
  .columns {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 380px), 1fr));
    gap: var(--space-4);
    align-items: start;
  }
  .card {
    display: grid;
    gap: var(--space-3);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-4);
    min-width: 0;
  }
  h3 {
    font-size: 14px;
  }
  p {
    margin: 0;
    font-size: 13px;
  }
  table {
    border-collapse: collapse;
    font-size: 13px;
    width: 100%;
  }
  th,
  td {
    text-align: start;
    padding: var(--space-1) var(--space-2);
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  th {
    color: var(--text-muted);
    font-weight: 400;
    font-size: 12px;
  }
  .num {
    text-align: end;
  }
  .num,
  .act {
    white-space: nowrap;
    overflow-wrap: normal;
  }
</style>
