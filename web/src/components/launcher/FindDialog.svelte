<script lang="ts">
  import ImportPanel from './ImportPanel.svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { reasons, suggestionDraft, type OpenPort } from '../../lib/find';
  import { t } from '../../lib/i18n';
  import type { Service } from '../../lib/launch';
  import { emptyDraft, hostOf, type Draft, type Suggestion } from '../../lib/launcher';
  import { toast } from '../../lib/toast.svelte';

  // Finding services to add. Nothing is looked for before a click, and
  // nothing is added without a tick.
  let { services, onadded, onclose }: { services: Service[]; onadded: () => void; onclose: () => void } = $props();

  let dialog: HTMLDialogElement;
  let tab = $state<'here' | 'host' | 'import'>('here');
  const tabs = [['here', 'lc.d.here'], ['host', 'lc.d.host'], ['import', 'lc.d.import']] as const;

  let busy = $state(false);
  let error = $state('');
  let icons = $state(false);
  let failures = $state.raw<string[]>([]);

  let found = $state.raw<Suggestion[] | null>(null);
  let ticked = $state<Record<string, boolean>>({});

  let host = $state('');
  let ports = $state.raw<OpenPort[] | null>(null);
  let stop = $state.raw<AbortController | null>(null);
  let stopped = $state(false);

  $effect(() => {
    dialog.showModal();
    void look();
    return () => stop?.abort();
  });

  async function look(): Promise<void> {
    try {
      found = (await api<{ suggestions: Suggestion[] }>('/launcher/suggestions')).suggestions;
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }

  async function ask(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (stop || host.trim() === '') return;
    const c = new AbortController();
    stop = c;
    stopped = false;
    ports = null;
    error = '';
    try {
      ports = (await api<{ ports: OpenPort[] }>('/launcher/ports', { method: 'POST', body: JSON.stringify({ host: host.trim() }), signal: c.signal })).ports;
    } catch (err) {
      if (c.signal.aborted) stopped = true;
      else error = failure(err, 'action.failed');
    } finally {
      stop = null;
    }
  }

  const choices = $derived.by((): { url: string; draft: Draft; iconName: string; parent: string }[] => {
    if (tab === 'here') return (found ?? []).map((x) => ({ url: x.url, draft: suggestionDraft(x), iconName: x.icon_name ?? '', parent: x.parent ?? '' }));
    if (tab === 'host') return (ports ?? []).filter((p) => !p.have).map((p) => ({ url: p.url, draft: { ...emptyDraft(), name: p.name.slice(0, 80), url: p.url, icon: p.icon ?? '' }, iconName: '', parent: '' }));
    return [];
  });
  const chosen = $derived(choices.filter((c) => ticked[c.url]));

  /** The icon the label names, when the user lets Hearth fetch it. */
  async function iconOf(name: string): Promise<string> {
    const r = await api<{ icons: { name: string; icon: string }[] }>('/launcher/collection/search', { method: 'POST', body: JSON.stringify({ query: name }) });
    return r.icons.find((i) => i.name === name)?.icon ?? '';
  }

  async function add(): Promise<void> {
    if (busy) return;
    busy = true;
    error = '';
    const bad: string[] = [];
    let n = 0;
    // eslint-disable-next-line svelte/prefer-svelte-reactivity -- a plain list of this one call
    const ids = new Map(services.filter((s) => s.container && !s.parent_id).map((s) => [s.container, s.id]));
    // An app comes before what helps it.
    for (const c of [...chosen].sort((a, b) => Number(a.parent !== '') - Number(b.parent !== ''))) {
      const d = { ...c.draft, parent_id: ids.get(c.parent) ?? 0 };
      try {
        if (icons && c.iconName) d.icon = (await iconOf(c.iconName).catch(() => '')) || d.icon;
        const { id } = await api<{ id: number }>('/launcher/services', { method: 'POST', body: JSON.stringify(d) });
        if (d.container && !d.parent_id) ids.set(d.container, id);
        ticked[c.url] = false;
        n++;
      } catch (err) {
        bad.push(t('lc.d.failed', { name: d.name, why: failure(err, 'action.failed') }));
      }
    }
    failures = bad;
    busy = false;
    if (n > 0) {
      toast(t('lc.d.added', { n }));
      onadded();
      if (bad.length === 0) dialog.close();
      else void look();
    }
  }
</script>

<dialog bind:this={dialog} class="l-dialog" aria-labelledby="find-title" onclose={onclose}>
  <div class="all">
    <h2 id="find-title">{t('lc.d.title')}</h2>
    <div class="l-row" role="group" aria-labelledby="find-title">
      {#each tabs as [id, label] (id)}<button type="button" class="l-btn tab" aria-pressed={tab === id} onclick={() => { tab = id; error = ''; failures = []; }}>{t(label)}</button>{/each}
    </div>

    {#if tab === 'here'}
      <p class="l-hint">{t('lc.d.hereHint')}</p>
      {#if found === null && !error}<p role="status">{t('lc.d.looking')}</p>
      {:else if found?.length === 0}<p role="status">{t('lc.d.nothing')}</p>
      {:else if found}
        <ul>
          {#each found as x (x.url)}
            <li><label><input type="checkbox" bind:checked={ticked[x.url]} /> <span><strong><bdi>{x.name || x.title}</bdi></strong> <bdi class="mono">{hostOf(x.url)}</bdi><span class="why">{#each reasons(x) as r (r)}<span>{r}</span>{/each}</span></span></label></li>
          {/each}
        </ul>
        {#if chosen.some((c) => c.iconName)}<label class="l-check"><input type="checkbox" bind:checked={icons} /> {t('lc.d.icons')}</label>{/if}
      {/if}
    {:else if tab === 'host'}
      <form onsubmit={ask}>
        <label class="l-field">{t('lc.d.which')}<input class="l-input mono l-ltr" bind:value={host} maxlength="253" spellcheck="false" autocomplete="off" autocapitalize="off" aria-describedby="find-host" /></label>
        <p id="find-host" class="l-hint">{t('lc.d.hostHint')}</p>
        <div class="l-row">
          {#if stop}<button type="button" class="l-btn" onclick={() => stop?.abort()}>{t('lc.d.stop')}</button><span role="status">{t('lc.d.looking')}</span>
          {:else}<button type="submit" class="l-btn primary" disabled={host.trim() === ''}>{t('lc.d.ask')}</button>{/if}
          {#if stopped}<span role="status">{t('lc.d.stopped')}</span>{/if}
        </div>
      </form>
      {#if ports?.length === 0}<p role="status">{t('lc.d.noPorts')}</p>
      {:else if ports}
        <ul>
          {#each ports as p (p.port)}
            <li><label><input type="checkbox" disabled={p.have} bind:checked={ticked[p.url]} /> <span><strong><bdi>{p.name}</bdi></strong> <bdi class="mono">{hostOf(p.url)}</bdi><span class="why">{#if p.have}<span>{t('lc.d.have')}</span>{/if}{#if p.login}<span>{t('lc.d.login')}</span>{/if}{#if p.title && p.title !== p.name}<bdi>{p.title}</bdi>{/if}</span></span></label></li>
          {/each}
        </ul>
      {/if}
    {:else}
      <ImportPanel {onadded} />
    {/if}

    {#each failures as f (f)}<p class="l-err" role="alert">{f}</p>{/each}
    {#if error}<p class="l-err" role="alert">{error}</p>{/if}
    <div class="l-row l-end">
      {#if choices.length > 1}
        <button type="button" class="l-btn" onclick={() => choices.forEach((c) => (ticked[c.url] = true))}>{t('lc.d.all')}</button>
        <button type="button" class="l-btn" onclick={() => (ticked = {})}>{t('lc.d.noneSel')}</button>
      {/if}
      <button type="button" class="l-btn" onclick={() => dialog.close()}>{t('lc.d.close')}</button>
      {#if tab !== 'import'}<button type="button" class="l-btn primary" disabled={busy || chosen.length === 0} onclick={add}>{busy ? t('lc.d.adding') : t('lc.d.add', { n: chosen.length })}</button>{/if}
    </div>
  </div>
</dialog>

<style>
  .all {
    display: grid;
    gap: var(--space-3);
  }
  p {
    margin: 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .l-hint {
    font-size: 12px;
  }
  .tab[aria-pressed='true'] {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }
  .all :global(ul) {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 1px;
    max-height: 45vh;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
  }
  .all :global(li label) {
    display: flex;
    gap: var(--space-2);
    align-items: baseline;
    padding: var(--space-2);
    font-size: 13px;
    cursor: pointer;
  }
  .all :global(li label:hover) {
    background: var(--surface-2);
  }
  .all :global(li label > span) {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .all :global(.why) {
    display: flex;
    flex-wrap: wrap;
    gap: 0 var(--space-3);
    font-size: 12px;
    color: var(--text-muted);
  }
</style>
