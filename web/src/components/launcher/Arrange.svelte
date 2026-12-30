<script lang="ts">
  import { tick, untrack } from 'svelte';
  import ServiceIcon from './ServiceIcon.svelte';
  import {
    addGroup, addPage, COLOURS, did, dropGroup, freeName, MAX_GROUPS, MAX_PAGES, pageOfGroup, placeGroup, placeService, redo, sections, setGroup, setPages, setPlace,
    startHistory, stepGroup, stepService, undo, type History, type Layout, type Section, type Size,
  } from '../../lib/arrange';
  import { failure } from '../../lib/errors';
  import { isRTL, t } from '../../lib/i18n';
  import type { Service } from '../../lib/launch';
  import { GROUP_COLOUR } from '../../lib/launcher';

  // Edit mode. Nothing is saved before Done, so Cancel has nothing to undo.
  // Everything a drag does, the Move button does from the keyboard.
  let {
    services, layout, start, onsave, oncancel,
  }: { services: Service[]; layout: Layout; start: string; onsave: (l: Layout) => Promise<void>; oncancel: () => void } = $props();

  let h = $state.raw<History>(untrack(() => startHistory(layout)));
  let page = $state(untrack(() => start));
  let held = $state.raw<{ id: number; before: History } | null>(null);
  let said = $state('');
  let busy = $state(false);
  let error = $state('');
  let title: HTMLHeadingElement;

  const l = $derived(h.now);
  const here = $derived(l.pages.includes(page) ? page : (l.pages[0] ?? ''));
  const board = $derived(sections(services, l, here, '', true));
  const shown = $derived.by(() => {
    const ids = new Set(services.map((s) => s.id));
    return new Set(services.filter((s) => !ids.has(s.parent_id)).map((s) => s.id));
  });
  const placeOf = $derived(new Map(l.services.map((p) => [p.id, p])));
  const nameOf = (id: number): string => services.find((s) => s.id === id)?.name ?? '';

  $effect(() => title.focus());

  // The page a layout was last seen on, so that undo shows what it undoes.
  const seenOn = new WeakMap<Layout, string>();
  const act = (next: Layout): void => {
    held = null;
    seenOn.set(l, here);
    h = did(h, next);
  };
  function go(step: (h: History) => History): void {
    held = null;
    seenOn.set(l, here);
    h = step(h);
    page = seenOn.get(h.now) ?? page;
  }

  // By keyboard ------------------------------------------------------------
  const handle = (id: number): HTMLElement | null => document.querySelector(`[data-move="${id}"]`);

  function tell(id: number): void {
    const p = placeOf.get(id);
    if (!p) return;
    const mates = l.services.filter((x) => x.group === p.group && shown.has(x.id));
    said = t('launch.a.at', { name: nameOf(id), group: p.group || t('launch.noGroup'), n: mates.findIndex((x) => x.id === id) + 1, of: mates.length });
  }

  function toggle(id: number): void {
    if (held) {
      said = t('launch.a.dropped', { name: nameOf(held.id) });
      held = null;
    } else {
      held = { id, before: h };
      said = t('launch.a.held', { name: nameOf(id) });
    }
  }

  async function key(e: KeyboardEvent, id: number): Promise<void> {
    if (held?.id !== id) return;
    const right = isRTL() ? 'prev' : 'next';
    const left = isRTL() ? 'next' : 'prev';
    const to = ({ ArrowRight: right, ArrowLeft: left, ArrowUp: 'up', ArrowDown: 'down' } as const)[e.key];
    if (to) {
      e.preventDefault();
      const next = stepService(l, id, to, shown);
      if (next === l) return;
      if (l === held.before.now) seenOn.set(l, here);
      h = did(held.before, next);
      page = pageOfGroup(next, next.services.find((p) => p.id === id)?.group ?? '');
      await tick();
      handle(id)?.focus(); // it may stand in another list now
      tell(id);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      h = held.before;
      held = null;
      page = pageOfGroup(l, placeOf.get(id)?.group ?? '');
      said = t('launch.a.back', { name: nameOf(id) });
      await tick();
      handle(id)?.focus();
    } else if (e.key === 'Tab') held = null;
  }

  // By mouse ---------------------------------------------------------------
  let drag = $state.raw<{ service: number } | { group: string } | null>(null);
  let over = $state(''); // where it would go: "s<id>", "g<group>" or "p<page>"

  function lift(e: DragEvent, what: { service: number } | { group: string }): void {
    e.stopPropagation();
    held = null;
    drag = what;
    if (!e.dataTransfer) return;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', ''); // Firefox starts no drag without data
  }
  function allow(e: DragEvent, at: string): void {
    if (!drag) return;
    e.preventDefault();
    e.stopPropagation();
    over = at;
  }
  function dropped(e: DragEvent, what: (d: { service: number } | { group: string }) => Layout): void {
    if (!drag) return;
    e.preventDefault();
    e.stopPropagation();
    const next = what(drag);
    drag = null;
    over = '';
    act(next);
  }
  /** In the second half of a tile: after it. */
  function onTile(e: DragEvent, s: Service, group: string): void {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const after = e.clientX > r.left + r.width / 2 !== isRTL();
    dropped(e, (d) => {
      if (!('service' in d)) return group ? placeGroup(l, d.group, group) : l;
      const mates = l.services.filter((p) => p.group === group && shown.has(p.id) && p.id !== d.service);
      const before = after ? (mates[mates.findIndex((p) => p.id === s.id) + 1]?.id ?? null) : s.id;
      return s.id === d.service ? l : placeService(l, d.service, group, before);
    });
  }
  const onGroup = (e: DragEvent, group: string): void =>
    dropped(e, (d) => ('service' in d ? placeService(l, d.service, group, null) : group ? placeGroup(l, d.group, group) : l));
  function onPage(e: DragEvent, name: string): void {
    const first = name === l.pages[0];
    dropped(e, (d) => {
      if ('group' in d) return setGroup(l, d.group, { page: first ? '' : name });
      if (first) return placeService(l, d.service, '', null);
      const group = l.groups.find((g) => g.page === name && g.parent === '')?.name;
      if (group) return placeService(l, d.service, group, null);
      const made = freeName(name.slice(0, 36), l.groups.map((g) => g.name));
      const more = addGroup(l, made, name);
      return more === l ? l : placeService(more, d.service, made, null);
    });
    page = name;
  }

  // Groups and pages ---------------------------------------------------------
  async function newOne(what: 'group' | 'page'): Promise<void> {
    if (what === 'group') {
      const name = freeName(t('launch.a.group'), l.groups.map((g) => g.name));
      act(addGroup(l, name, here));
      await tick();
      document.querySelector<HTMLInputElement>(`[data-group="${CSS.escape(name)}"]`)?.select();
    } else {
      const first = l.pages[0] ?? t('launch.a.firstPage');
      const name = freeName(t('launch.a.page'), [...l.pages, first]);
      act(addPage(l, name, first));
      page = name;
      await tick();
      document.querySelector<HTMLInputElement>('#arrange-page')?.select();
    }
  }
  function rename(e: Event, old: string, what: 'group' | 'page'): void {
    const box = e.currentTarget as HTMLInputElement;
    const name = box.value.trim();
    const next = what === 'group' ? setGroup(l, old, { name }) : setPages(l, old, { name });
    const taken = name !== old && (name === '' || (what === 'group' ? l.groups.some((g) => g.name === name) : l.pages.includes(name)));
    if (taken) {
      box.value = old;
      said = t('launch.a.taken', { name: name || '–' });
      return;
    }
    if (name === old) return;
    act(next);
    if (what === 'page') page = name;
  }
  function removePage(): void {
    act(setPages(l, here, null));
    page = '';
  }

  async function save(): Promise<void> {
    busy = true;
    error = '';
    try {
      await onsave(l);
    } catch (err) {
      error = failure(err, 'action.failed');
      busy = false;
    }
  }

  function keys(e: KeyboardEvent): void {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.key.toLowerCase() !== 'z' || (e.target as HTMLElement).matches('input, textarea')) return;
    e.preventDefault();
    go(e.shiftKey ? redo : undo);
  }
</script>

<svelte:window onkeydown={keys} />

{#snippet block(s: Section)}
  {@const g = s.group}
  {@const name = g?.name ?? ''}
  <!-- Dragging has its keyboard way: the Move button of each tile and the group's own buttons. -->
  <section class:over={over === `g${name}`} aria-label={name || t('launch.noGroup')} style:--group={g?.colour ? GROUP_COLOUR[g.colour] : null}
    ondragover={(e) => allow(e, `g${name}`)} ondrop={(e) => onGroup(e, name)}>
    <div class="head">
      {#if g}
        <span class="grip" draggable="true" role="presentation" title={t('launch.a.dragGroup')} ondragstart={(e) => lift(e, { group: name })} ondragend={() => (drag = null)}>⠿</span>
        <input class="l-input name" data-group={name} aria-label={t('launch.a.groupName')} value={name} maxlength="40" onchange={(e) => rename(e, name, 'group')} />
        <select class="l-input" aria-label={t('launch.a.colourOf', { name })} value={g.colour} onchange={(e) => act(setGroup(l, name, { colour: e.currentTarget.value }))}>
          {#each COLOURS as c (c)}<option value={c}>{t(`launch.a.c.${c || 'none'}`)}</option>{/each}
        </select>
        {#if !s.inside.length && l.groups.some((x) => x.parent === '' && x.name !== name)}
          <select class="l-input" aria-label={t('launch.a.insideOf', { name })} value={g.parent} onchange={(e) => act(setGroup(l, name, { parent: e.currentTarget.value }))}>
            <option value="">{t('launch.a.inside')}</option>
            {#each l.groups.filter((x) => x.parent === '' && x.name !== name) as x (x.name)}<option value={x.name}>{t('launch.a.in', { name: x.name })}</option>{/each}
          </select>
        {/if}
        {#if l.pages.length > 1}
          <select class="l-input" aria-label={t('launch.a.pageOf', { name })} value={g.page || l.pages[0]} onchange={(e) => act(setGroup(l, name, { page: e.currentTarget.value === l.pages[0] ? '' : e.currentTarget.value }))}>
            {#each l.pages as p (p)}<option value={p}>{p}</option>{/each}
          </select>
        {/if}
        <button type="button" class="l-btn" aria-label={t('launch.a.up', { name })} title={t('launch.a.up', { name })} onclick={() => act(stepGroup(l, name, -1))}>↑</button>
        <button type="button" class="l-btn" aria-label={t('launch.a.down', { name })} title={t('launch.a.down', { name })} onclick={() => act(stepGroup(l, name, 1))}>↓</button>
        <button type="button" class="l-btn" aria-label={t('launch.a.drop', { name })} title={t('launch.a.drop', { name })} onclick={() => act(dropGroup(l, name))}>✕</button>
      {:else}<h2>{t('launch.noGroup')}</h2>{/if}
    </div>
    <ul>
      {#each s.services as x (x.id)}
        {@const p = placeOf.get(x.id)}
        <li class:over={over === `s${x.id}`} class:held={held?.id === x.id} class:hidden={p?.hidden} data-service={x.id} draggable="true"
          ondragstart={(e) => lift(e, { service: x.id })} ondragend={() => (drag = null)} ondragover={(e) => allow(e, `s${x.id}`)} ondrop={(e) => onTile(e, x, name)}>
          <button type="button" class="grip" data-move={x.id} aria-pressed={held?.id === x.id} aria-label={t('launch.a.move', { name: x.name })} aria-describedby="arrange-hint" onclick={() => toggle(x.id)} onkeydown={(e) => key(e, x.id)}>⠿</button>
          <ServiceIcon service={x} size={28} />
          <strong><bdi>{x.name}</bdi></strong>
          <select class="l-input" aria-label={t('launch.a.sizeOf', { name: x.name })} value={p?.size} onchange={(e) => act(setPlace(l, x.id, { size: e.currentTarget.value as Size }))}>
            <option value="">{t('launch.a.size')}</option><option value="card">{t('launch.l.card')}</option><option value="compact">{t('launch.l.compact')}</option><option value="icon">{t('launch.l.icon')}</option>
          </select>
          <button type="button" class="flag" aria-pressed={p?.favourite} aria-label={t('launch.a.favourite', { name: x.name })} title={t('launch.a.favourite', { name: x.name })} onclick={() => act(setPlace(l, x.id, { favourite: !p?.favourite }))}>{p?.favourite ? '★' : '☆'}</button>
          <button type="button" class="flag wide" aria-label={t(p?.hidden ? 'launch.a.hiddenOf' : 'launch.a.shownOf', { name: x.name })} title={t('launch.a.hide')} onclick={() => act(setPlace(l, x.id, { hidden: !p?.hidden }))}>{t(p?.hidden ? 'launch.a.hidden' : 'launch.a.shown')}</button>
        </li>
      {/each}
    </ul>
    {#if s.services.length === 0 && !s.inside.length}<p class="l-hint">{t('launch.a.empty')}</p>{/if}
    {#each s.inside as x (x.group?.name)}{@render block(x)}{/each}
  </section>
{/snippet}

<header class="bar">
  <h1 bind:this={title} tabindex="-1">{t('launch.a.title')}</h1>
  <div class="l-row">
    <button type="button" class="l-btn" disabled={h.past.length === 0} onclick={() => go(undo)}>{t('launch.a.undo')}</button>
    <button type="button" class="l-btn" disabled={h.next.length === 0} onclick={() => go(redo)}>{t('launch.a.redo')}</button>
    <button type="button" class="l-btn" onclick={oncancel}>{t('launch.f.cancel')}</button>
    <button type="button" class="l-btn primary" disabled={busy} onclick={save}>{t('launch.a.done')}</button>
  </div>
</header>
<p id="arrange-hint" class="l-hint">{t('launch.a.hint')}</p>
<p class="visually-hidden" role="status" aria-live="assertive">{said}</p>
{#if error}<p class="l-err" role="alert">{error}</p>{/if}

<div class="l-row">
  {#if l.pages.length > 1}
    <div class="l-row" role="group" aria-label={t('launch.pages')}>
      {#each l.pages as p (p)}
        <button type="button" class="l-btn" class:over={over === `p${p}`} aria-pressed={p === here} onclick={() => (page = p)} ondragover={(e) => allow(e, `p${p}`)} ondrop={(e) => onPage(e, p)}><bdi>{p}</bdi></button>
      {/each}
    </div>
  {/if}
  <button type="button" class="l-btn" disabled={l.pages.length >= MAX_PAGES} onclick={() => newOne('page')}>{t('launch.a.addPage')}</button>
  <button type="button" class="l-btn" disabled={l.groups.length >= MAX_GROUPS} onclick={() => newOne('group')}>{t('launch.a.addGroup')}</button>
</div>
{#if l.pages.length > 1}
  <div class="l-row">
    <input id="arrange-page" class="l-input name" aria-label={t('launch.a.pageName')} value={here} maxlength="40" onchange={(e) => rename(e, here, 'page')} />
    <button type="button" class="l-btn" disabled={here === l.pages[0]} onclick={() => act(setPages(l, here, { by: -1 }))}>{t('launch.a.pageEarlier')}</button>
    <button type="button" class="l-btn" disabled={here === l.pages.at(-1)} onclick={() => act(setPages(l, here, { by: 1 }))}>{t('launch.a.pageLater')}</button>
    <button type="button" class="l-btn" onclick={removePage}>{t('launch.a.dropPage')}</button>
  </div>
{/if}
{#each board as s (s.group?.name ?? '')}{@render block(s)}{/each}

<style>
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 14px;
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: var(--space-3);
  }
  section {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    padding: var(--space-3);
    border: 1px solid var(--border);
    border-inline-start: 4px solid var(--group, var(--border));
    border-radius: var(--radius-m);
    background: var(--bg);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  .head select,
  li select {
    width: auto;
    max-width: 160px;
  }
  .name {
    width: 200px;
    font-weight: 600;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    min-height: 12px;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
    gap: var(--space-2);
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
    padding: var(--space-2);
    font-size: 13px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    cursor: grab;
    /* 200 rows: those out of view cost nothing. */
    content-visibility: auto;
    contain-intrinsic-size: auto 50px;
  }
  li strong {
    flex: 1 1 110px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hidden strong {
    color: var(--text-muted);
    text-decoration: line-through;
  }
  .over,
  .held {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }
  .grip,
  .flag {
    font: inherit;
    color: var(--text-muted);
    background: none;
    border: 0;
    border-radius: var(--radius-s);
    min-width: 28px;
    min-height: 28px;
    text-align: center;
    cursor: grab;
  }
  .flag {
    cursor: pointer;
  }
  .flag[aria-pressed='true'],
  .grip[aria-pressed='true'] {
    color: var(--accent);
  }
  .l-btn[aria-pressed='true'] {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
</style>
