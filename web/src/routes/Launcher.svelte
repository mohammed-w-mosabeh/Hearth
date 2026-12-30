<script lang="ts">
  import '../components/launcher/launcher.css';
  import Backdrop from '../components/launcher/Backdrop.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ServiceForm, { type Editing } from '../components/launcher/ServiceForm.svelte';
  import ServiceTile from '../components/launcher/ServiceTile.svelte';
  import Lazy from '../components/Lazy.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import WhyDrawer from '../components/launcher/WhyDrawer.svelte';
  import { api } from '../lib/api';
  import { layoutBody, layoutOf, sections, setGroup, stepService, type Layout, type Section } from '../lib/arrange';
  import { demoView } from '../lib/demo';
  import { failure } from '../lib/errors';
  import { menuLeft, t } from '../lib/i18n';
  import type { CardState } from '../lib/cards';
  import { addressOf, countOpen, isWeb, openLink, safeLink, targetOf, withIcons, type CardsMsg, type Launcher, type LauncherMsg, type Service, type Status } from '../lib/launch';
  import {
    draftOf, emptyDraft, find, GROUP_COLOUR, hostOf, isBad, noSearch, otherAddresses, readSearch, shownState, typedAddress, webSearch,
    type Draft, type SearchSettings, type Suggestion,
  } from '../lib/launcher';
  import { hasCards, launcherSetting, plainLook, readLook, type Look } from '../lib/look';
  import { openInspect, routeParam, router } from '../lib/router.svelte';
  import { ignored } from '../lib/shortcuts';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';

  // The Launcher (docs/specs/plus.md C8). Following "launcher" is what makes
  // hearthd check the services, so it happens only while they are shown.
  let { live }: { live: Live } = $props();

  let data = $state.raw<Launcher | null>(null);
  let status = $state.raw<Record<string, Status>>({});
  let search = $state.raw<SearchSettings>(noSearch);
  let look = $state.raw<Look>(plainLook);
  let looking = $state(false);
  let arranging = $state(false);
  let demo = $state(false);
  let error = $state('');
  let query = $state(router.q);
  let box = $state<HTMLInputElement | null>(null);
  let editing = $state.raw<Editing | null>(null);
  let why = $state.raw<Service | null>(null);
  let cards = $state.raw<Record<string, CardState>>({});
  let numbering = $state.raw<Service | null>(null);
  let finding = $state(false);
  let fresh = $state.raw<Suggestion[]>([]);

  async function load(): Promise<void> {
    try {
      const r = await api<Launcher>('/launcher');
      data = withIcons(r);
      status = { ...status, ...r.status };
      cards = r.cards;
      error = '';
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }

  $effect(() => {
    void load();
    void settings();
    void news();
    return live.subscribe('launcher', (m) => {
      const msg = m as LauncherMsg;
      if (msg?.kind === 'status' && msg.status) status = msg.status;
    });
  });

  // Only a page with numbers on it has them read.
  $effect(() => {
    if (!numbered) return;
    return live.subscribe('launcher.cards', (m) => {
      const msg = m as CardsMsg;
      if (msg?.kind === 'cards' && msg.cards) cards = { ...cards, ...msg.cards };
    });
  });

  /** Containers that came since the last visit: one quiet line, until answered. */
  async function news(): Promise<void> {
    try {
      fresh = (await api<{ suggestions: Suggestion[] }>('/launcher/new')).suggestions;
    } catch {
      // nothing new to say
    }
  }
  async function seen(x: Suggestion): Promise<void> {
    fresh = fresh.filter((y) => y !== x);
    try {
      await api('/launcher/seen', { method: 'POST', body: JSON.stringify({ containers: [x.container] }) });
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }
  const newDraft = (x: Suggestion): Draft => ({ ...emptyDraft(), name: x.name.slice(0, 80), url: x.url, container: x.container ?? '', description: x.description ?? '', group: x.group ?? '', icon: x.icon ?? '' });

  async function settings(): Promise<void> {
    try {
      const v = await launcherSetting();
      search = readSearch(v);
      look = readLook(v);
    } catch {
      // the page works as it is by default
    }
  }

  // The cursor starts in the box, unless something else is asked for.
  $effect(() => {
    if (box && !routeParam(location.hash, 'add') && !routeParam(location.hash, 'inspect')) box.focus();
  });

  // "?go=<short name>" is /go/<short name> and opens a saved service here, in
  // this tab; "?add=1" comes from Ctrl+K and Home. Both leave the address bar.
  let notFound = $state('');
  let opening = $state('');
  $effect(() => {
    const go = routeParam(router.hash, 'go');
    const add = routeParam(router.hash, 'add');
    if (add) {
      clean();
      startAdd();
    } else if (go && data) {
      const s = data.services.find((x) => x.alias === go);
      const url = s ? safeLink(addressOf(s, status[String(s.id)])) : null;
      clean();
      if (s && url) {
        countOpen(s.id);
        opening = s.name;
        location.replace(url);
        if (!isWeb(url)) opening = '';
      } else notFound = go;
    }
  });
  function clean(): void {
    history.replaceState(history.state, '', '#/launcher');
    router.hash = '#/launcher';
  }

  const services = $derived(data?.services ?? []);
  const numbered = $derived(services.some((s) => s.card && s.card.app !== 'container'));
  const layout = $derived(layoutOf(services, data?.layout ?? {}));
  const page = $derived(Math.max(0, layout.pages.indexOf(routeParam(router.hash, 'page'))));
  // What is shown: the real thing, or the demo view of it.
  const view = $derived(demo ? demoView(services, layout, status) : { services, layout, status });
  const groups = $derived(sections(view.services, view.layout, view.layout.pages[page] ?? '', demo ? '' : look.view.sort, false));
  const typed = $derived(query.trim());
  const matches = $derived(typed ? find(view.services, demo ? [] : (data?.hosts ?? []), typed) : []);
  const link = $derived(typedAddress(typed));
  const web = $derived(webSearch(typed, search));
  const bad = $derived(services.filter((s) => isBad(shownState(s, status[String(s.id)]))).length);
  const helpers = $derived.by(() => {
    const m: Record<number, Service[]> = {};
    for (const s of view.services) if (s.parent_id) (m[s.parent_id] ??= []).push(s);
    return m;
  });
  const helpersOf = (s: Service): Service[] => helpers[s.id] ?? [];

  function open(s: Service): void {
    if (demo) return;
    countOpen(s.id);
    openLink(addressOf(s, status[String(s.id)]), s.same_tab);
  }

  // Enter opens what stands first: one's own prefix, a service, what was
  // typed as an address, then a web search.
  function enter(): void {
    const first = matches[0];
    if (web.byPrefix) openLink(web.byPrefix.url);
    else if (first) open(first);
    else if (link) openLink(link);
    else if (web.plain) openLink(web.plain.url);
  }

  function boxKey(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (e.key === 'Enter') {
      e.preventDefault();
      enter();
    } else if (e.key === 'Escape') {
      e.preventDefault(); // a search field would empty itself
      box?.blur();
    }
  }

  function digit(e: KeyboardEvent): void {
    if (arranging || ignored(e) || e.shiftKey || e.repeat) return;
    const n = Number(/^(?:Digit|Numpad)([1-9])$/.exec(e.code)?.[1] ?? 0);
    const s = n ? services.find((x) => x.pin === n) : undefined;
    if (!s) return;
    e.preventDefault();
    open(s);
  }

  function startAdd(address = ''): void {
    editing = { id: null, draft: { ...emptyDraft(), url: address }, look: address !== '' };
  }
  function startEdit(s: Service, url?: string): void {
    editing = { id: s.id, draft: { ...draftOf(s), ...(url ? { url } : {}) }, iconData: s.icon_data, look: url !== undefined };
  }

  function saved(id: number, d: Draft): void {
    editing = null;
    fresh = fresh.filter((x) => x.container !== d.container);
    toast(t('launch.saved', { name: d.name }));
    if (query === d.url || typedAddress(query) === d.url) query = '';
    void load().then(() => document.querySelector<HTMLElement>(`[data-service="${id}"] a`)?.focus());
  }

  // The menu of one tile -------------------------------------------------
  let menu: HTMLDivElement;
  let subject = $state.raw<Service | null>(null);

  function openMenu(e: MouseEvent, s: Service): void {
    subject = s;
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    menu.showPopover();
    // The buttons follow subject, so the size is known after an update.
    requestAnimationFrame(() => {
      const h = menu.offsetHeight;
      menu.style.top = `${r.bottom + 4 + h > innerHeight ? Math.max(4, r.top - 4 - h) : r.bottom + 4}px`;
      menu.style.left = `${menuLeft(r, menu.offsetWidth)}px`;
    });
  }

  async function change(what: () => Promise<unknown>): Promise<boolean> {
    try {
      await what();
      await load();
      return true;
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
      return false;
    }
  }

  async function copy(s: Service): Promise<void> {
    const url = addressOf(s, status[String(s.id)]);
    try {
      await navigator.clipboard.writeText(url);
      toast(t('launch.m.copied', { url }));
    } catch {
      toast(t('launch.m.noCopy', { url }), { tone: 'error' });
    }
  }

  const put = (s: Service, part: Partial<Draft>): Promise<unknown> =>
    api(`/launcher/services/${s.id}`, { method: 'PUT', body: JSON.stringify({ ...draftOf(s), ...part }) });

  const saveLayout = (l: Layout): Promise<unknown> => api('/launcher/layout', { method: 'PUT', body: layoutBody(l) });
  const own = $derived.by(() => {
    const ids = new Set(services.map((s) => s.id));
    return new Set(services.filter((s) => !ids.has(s.parent_id) && !s.hidden).map((s) => s.id));
  });
  /** The layout after one step in its group, or null at the group's edge. */
  function stepped(s: Service, to: 'prev' | 'next'): Layout | null {
    const l = stepService(layout, s.id, to, own);
    return l === layout || !own.has(s.id) || look.view.sort !== '' ? null : l;
  }
  function fold(name: string, collapsed: boolean): void {
    if (!demo) void change(() => saveLayout(setGroup(layout, name, { collapsed })));
  }

  async function arranged(l: Layout): Promise<void> {
    const before = layout;
    await saveLayout(l);
    await load();
    arranging = false;
    toast(t('launch.a.saved'), { undo: () => void change(() => saveLayout(before)) });
  }

  /** Puts a deleted service back where it was, with its helpers. An uploaded
   *  icon went with it. */
  async function restore(s: Service, before: Layout, helpers: Service[]): Promise<void> {
    const icon = s.icon.startsWith('upload:') ? '' : s.icon;
    const { id } = await api<{ id: number }>('/launcher/services', { method: 'POST', body: JSON.stringify({ ...draftOf(s), icon }) });
    if (s.cert_sha) await api(`/launcher/services/${id}/certificate`, { method: 'PUT', body: JSON.stringify({ sha256: s.cert_sha }) });
    for (const h of helpers) await put(h, { parent_id: id });
    await saveLayout({ ...before, services: before.services.map((p) => (p.id === s.id ? { ...p, id } : p)) });
  }

  async function remove(s: Service): Promise<void> {
    const before = layout;
    const its = services.filter((x) => x.parent_id === s.id);
    if (await change(() => api(`/launcher/services/${s.id}`, { method: 'DELETE' }))) {
      toast(t('launch.deleted', { name: s.name }), { undo: () => void change(() => restore(s, before, its)) });
    }
  }
</script>

<svelte:window onkeydown={digit} />

{#snippet tile(s: Service)}
  <li class={s.size || look.view.size || 'card'}><ServiceTile service={s} status={view.status[String(s.id)]} helpers={helpersOf(s)} newer={data?.newer?.includes(s.id)} states={view.status} size={s.size || look.view.size || 'card'} links={!demo} onopen={(x) => countOpen(x.id)} onwhy={demo ? undefined : (x) => (why = x)} onmenu={demo ? undefined : openMenu} numbers={s.card && !demo ? numbers : undefined} /></li>
  {#snippet numbers()}<Lazy part="launcherNumbers" props={{ service: s, card: s.card, state: cards[String(s.id)], live, onset: () => (numbering = s) }} />{/snippet}
{/snippet}

{#snippet tiles(list: Service[])}
  {@const kinds = new Set(list.map((s) => s.size || look.view.size || 'card'))}
  <ul class="tiles {kinds.size > 1 ? 'mixed' : [...kinds][0]}" style:--n={look.view.columns || null}>{#each list as s (s.id)}{@render tile(s)}{/each}</ul>
{/snippet}

{#snippet block(s: Section, level: 2 | 3)}
  {@const g = s.group}
  {@const shut = g?.collapsed ?? false}
  <section class="group" aria-label={g?.name ?? t('launch.noGroup')} style:--group={g?.colour ? GROUP_COLOUR[g.colour] : null}>
    {#if g}
      <svelte:element this={`h${level}`} class="h"><button type="button" class="fold" aria-expanded={!shut} onclick={() => fold(g.name, !shut)}><span class="mark" aria-hidden="true"></span><bdi>{g.name}</bdi> <span class="l-muted">{s.services.length + s.inside.reduce((n, x) => n + x.services.length, 0)}</span></button></svelte:element>
    {:else if groups.length > 1}<h2>{t('launch.noGroup')}</h2>{/if}
    {#if !shut}
      {#if s.services.length > 0}{@render tiles(s.services)}{/if}
      {#each s.inside as x (x.group?.name)}{@render block(x, 3)}{/each}
    {/if}
  </section>
{/snippet}

<div class="page" class:backed={data?.background}>
{#if data?.background && !demo}<Backdrop sha={data.background} />{/if}
{#if arranging && data}
  <Lazy part="launcherArrange" props={{ services, layout, start: layout.pages[page] ?? '', onsave: arranged, oncancel: () => (arranging = false) }} />
{:else}
  <header>
    <div>
      <h1 tabindex="-1">{t('launch.title')}</h1>
      <p class="l-muted">{t('launch.intro')}</p>
    </div>
    <div class="l-row">
      <button type="button" class="l-btn" title={t('launch.suggestHint')} onclick={() => (finding = true)}>{t('launch.suggest')}</button>
      <button type="button" class="l-btn" onclick={() => (looking = true)}>{t('launch.look')}</button>
      {#if services.length > 0}<button type="button" class="l-btn" onclick={() => { demo = false; arranging = true; }}>{t('launch.arrange')}</button>{/if}
      <button type="button" class="l-btn primary" onclick={() => startAdd()}>{t('launch.add')}</button>
    </div>
  </header>

  {#if demo}<p class="demo" role="status"><span>{t('launch.demoOn')}</span> <button type="button" class="l-btn" onclick={() => (demo = false)}>{t('launch.demoOff')}</button></p>{/if}

  <input bind:this={box} bind:value={query} onkeydown={boxKey} class="l-input box" type="search" aria-label={t('launch.find')} placeholder={t('launch.find')} aria-describedby="launch-hint" autocomplete="off" spellcheck="false" />
  <p id="launch-hint" class="l-hint">{t('launch.findHint')}</p>

  {#if opening}<p role="status">{t('launch.opening', { name: opening })}</p>{/if}
  {#if notFound}<p class="l-warn" role="status">{t('launch.noName', { name: notFound })}</p>{/if}
  {#if error}<p class="l-err" role="alert">{error}</p>{/if}

  {#if fresh.length > 0 && data && !demo}
    <ul class="found" aria-label={t('launch.new')}>
      {#each fresh.slice(0, 3) as x (x.container)}
        <li>
          <span class="what">{t('launch.newOne', { name: x.name })} <span class="l-muted"><bdi>{hostOf(x.url)}</bdi></span></span>
          <button type="button" class="l-btn" aria-label={t('launch.addOne', { name: x.name })} onclick={() => (editing = { id: null, draft: newDraft(x), look: true })}>{t('launch.add')}</button>
          <button type="button" class="l-btn" aria-label={t('launch.newNoOf', { name: x.name })} onclick={() => seen(x)}>{t('launch.newNo')}</button>
        </li>
      {/each}
    </ul>
  {/if}

  {#if data === null}
    {#if !error}<Skeleton label={t('lazy.loading')} />{/if}
  {:else if typed}
    <section aria-labelledby="launch-results">
      <h2 id="launch-results">{t('launch.results')}</h2>
      {#if web.byPrefix}{@render searchRow(web.byPrefix)}{/if}
      {#if matches.length > 0}
        {@render tiles(matches)}
      {:else if !web.byPrefix}
        <p class="l-hint" role="status">{t('launch.noMatch')}{#if !link && !web.plain}&nbsp;{t('launch.noEngine')}{/if}</p>
        {#if link}
          <div class="l-row">
            <a class="l-btn" href={link} target={targetOf(link, false)} rel="noopener noreferrer">{t('launch.openTyped', { url: link })}</a>
            <button type="button" class="l-btn" onclick={() => startAdd(typed)}>{t('launch.addTyped', { url: link })}</button>
          </div>
        {/if}
        {#if web.plain}{@render searchRow(web.plain)}{/if}
      {/if}
    </section>
  {:else if services.length === 0}
    <EmptyState inline icon="globe" body={t('launch.empty')}><button type="button" class="l-btn primary" onclick={() => startAdd()}>{t('launch.add')}</button></EmptyState>
  {:else}
    {#if hasCards(look) && !demo}<Lazy part="launcherCards" props={{ cards: look.cards }} />{/if}
    {#if view.layout.pages.length > 1}
      <nav class="l-row" aria-label={t('launch.pages')}>
        {#each view.layout.pages as p, i (p)}<a class="l-btn" href={`#/launcher?page=${encodeURIComponent(layout.pages[i] ?? '')}`} aria-current={i === page ? 'page' : undefined}><bdi>{p}</bdi></a>{/each}
      </nav>
    {/if}
    <p class="l-muted" role="status">{t('launch.count', { n: services.length })}{#if bad > 0}&nbsp;· {t('launch.bad', { n: bad })}{/if}</p>
    {#each groups as g (g.group?.name ?? '')}{@render block(g, 2)}{:else}<p class="l-hint">{t('launch.pageEmpty')}</p>{/each}
  {/if}
{/if}
</div>

{#snippet searchRow(x: { url: string; engine: string; text: string })}
  <div><a class="l-btn" href={x.url} target="_blank" rel="noopener noreferrer">{t('launch.search', { engine: x.engine, text: x.text })}</a></div>
{/snippet}

<!-- Not a role="menu": a group of links and buttons in a popover. A click on one closes it. -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_click_events_have_key_events -->
<div bind:this={menu} popover="auto" class="menu" role="group" aria-label={subject ? t('launch.actions', { name: subject.name }) : undefined} onclick={() => menu.hidePopover()}>
  {#if subject}
    {@const s = subject}
    {@const st = status[String(s.id)]}
    {@const others = otherAddresses(s, st)}
    {#if s.parent_id}{@const u = safeLink(addressOf(s, st))}<a href={u} target={u ? targetOf(u, s.same_tab) : undefined} rel="noopener noreferrer">{t('launch.openNow', { name: s.name })}</a>{/if}
    <button type="button" onclick={() => copy(s)}>{t('launch.m.copy')}</button>
    {#if others.length > 0}
      <span class="label">{t('launch.m.openAt')}</span>
      {#each others as u (u)}<a class="mono" href={u} target={targetOf(u, s.same_tab)} rel="noopener noreferrer"><bdi>{hostOf(u)}</bdi></a>{/each}
      <hr />
    {/if}
    <button type="button" onclick={() => startEdit(s)}>{t('launch.m.edit')}</button>
    <button type="button" onclick={() => (numbering = s)}>{t('launch.m.numbers')}</button>
    {#if s.health_check}
      <button type="button" onclick={() => change(() => put(s, { paused: !s.paused }))}>{t(s.paused ? 'launch.m.resume' : 'launch.m.pause')}</button>
      <button type="button" onclick={() => (why = s)}>{t('launch.whyOf', { name: s.name })}</button>
    {/if}
    {#if s.container}<button type="button" onclick={() => openInspect(`container:${s.container}`)}>{t('launch.m.container')}</button>{/if}
    <hr />
    {@const back = stepped(s, 'prev')}
    {@const forth = stepped(s, 'next')}
    <button type="button" onclick={() => change(() => put(s, { favourite: !s.favourite }))}>{t(s.favourite ? 'launch.m.unfavourite' : 'launch.m.favourite')}</button>
    <button type="button" onclick={() => change(() => put(s, { hidden: !s.hidden }))}>{t(s.hidden ? 'launch.m.show' : 'launch.m.hide')}</button>
    {#if back}<button type="button" onclick={() => change(() => saveLayout(back))}>{t('launch.m.earlier')}</button>{/if}
    {#if forth}<button type="button" onclick={() => change(() => saveLayout(forth))}>{t('launch.m.later')}</button>{/if}
    <button type="button" class="danger" onclick={() => remove(s)}>{t('launch.m.delete')}</button>
  {/if}
</div>

<ServiceForm {editing} {services} hosts={data?.hosts ?? []} onsaved={saved} oncancel={() => (editing = null)} />
{#if finding}<Lazy part="launcherFind" props={{ services, onclose: () => (finding = false), onadded: () => { void load(); void news(); void settings(); } }} />{/if}
{#if numbering}
  <Lazy part="launcherCard" props={{ service: numbering, saved: data?.keys[String(numbering.id)], onclose: () => (numbering = null), onsaved: () => { numbering = null; void load(); } }} />
{/if}
{#if looking}
  <Lazy part="launcherLook" props={{ look, background: !!data?.background, onclose: () => (looking = false), onsaved: () => { looking = false; void settings(); void load(); }, ondemo: () => { looking = false; demo = true; } }} />
{/if}
<WhyDrawer service={why} onclose={() => (why = null)} onedit={startEdit} onchanged={() => void load()} />

<style>
  .page {
    display: grid;
    gap: var(--space-4);
    align-content: start;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: start;
    gap: var(--space-3);
  }
  header > div:first-child {
    flex: 1 1 260px;
  }
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 14px;
    margin-bottom: var(--space-2);
  }
  p {
    margin: 0;
  }
  header p {
    max-width: 75ch;
  }
  .box {
    max-width: 560px;
    min-height: 40px;
    font-size: 14px;
  }
  .box + .l-hint {
    margin-top: calc(-1 * var(--space-3));
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  /* As many columns as fit, or --n of them while each is wide enough. */
  .tiles {
    --least: 240px;
    --gap: var(--space-3);
    display: grid;
    gap: var(--gap);
    grid-template-columns: repeat(auto-fill, minmax(min(100%, max(var(--least), (100% - (var(--n, 100) - 1) * var(--gap)) / var(--n, 100))), 1fr));
  }
  .tiles.compact {
    --least: 190px;
  }
  .tiles.icon {
    --least: 72px;
  }
  .tiles[style*='--n'] {
    --least: 160px;
  }
  .tiles.icon[style*='--n'] {
    --least: 60px;
  }
  /* Sizes side by side: narrow columns, and a card takes three. */
  .tiles.mixed {
    grid-template-columns: repeat(auto-fill, minmax(72px, 1fr));
  }
  .mixed .card,
  .mixed .compact {
    grid-column: span 3;
  }
  .mixed .compact,
  .mixed .icon {
    align-self: start;
  }
  .group {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
  }
  .group .group {
    margin-inline-start: var(--space-4);
  }
  .h {
    margin: 0;
    font-size: 14px;
  }
  .fold {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font: inherit;
    font-weight: 600;
    color: var(--text);
    background: none;
    border: 0;
    border-inline-start: 4px solid var(--group, transparent);
    border-radius: 2px;
    padding: 2px var(--space-2);
    min-height: 26px;
    cursor: pointer;
  }
  .fold .l-muted {
    font-weight: 400;
  }
  .mark {
    width: 0;
    height: 0;
    border: 4px solid transparent;
    border-top: 6px solid var(--text-muted);
    border-bottom: 0;
  }
  .fold[aria-expanded='false'] .mark {
    rotate: -90deg;
  }
  :global([dir='rtl']) .fold[aria-expanded='false'] .mark {
    rotate: 90deg;
  }
  .page.backed {
    position: relative;
    isolation: isolate;
    min-height: 100%;
  }
  .demo {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
    font-size: 13px;
  }
  nav a[aria-current] {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
  .tiles li {
    min-width: 0;
  }
  .found li {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-2) 0;
    border-bottom: 1px solid var(--border);
    font-size: 13px;
  }
  .what {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  section > div {
    margin-block: var(--space-2);
  }
  .menu {
    position: fixed;
    inset: auto;
    margin: 0;
    min-width: 200px;
    max-width: 320px;
    padding: var(--space-1);
    background: var(--surface);
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    box-shadow: var(--shadow);
    font-size: 13px;
  }
  .menu:popover-open {
    display: grid;
  }
  .menu button,
  .menu a {
    font: inherit;
    text-align: start;
    text-decoration: none;
    color: var(--text);
    background: none;
    border: 0;
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .menu :is(button, a):hover,
  .menu :is(button, a):focus-visible {
    background: var(--surface-2);
  }
  .menu .danger {
    color: var(--crit);
  }
  .menu hr {
    border: 0;
    border-top: 1px solid var(--border);
    margin: var(--space-1) 0;
    width: 100%;
  }
  .label {
    padding: var(--space-1) var(--space-3) 0;
    color: var(--text-muted);
    font-size: 12px;
  }
</style>
