<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import Skeleton from '../Skeleton.svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { LABELS, labelKey, labelKind, sunburst, treemap, type Scan, type Tree, type TreeNode } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { openInspect } from '../../lib/router.svelte';
  import { t, type MessageKey } from '../../lib/i18n';

  // The map and its list. Colour says what could go; the list says the same
  // in words, takes the keyboard, and is what a screen reader gets.
  let { scan }: { scan: Scan } = $props();

  const W = 520;
  const H = 440;
  const RINGS = 3;
  let tree = $state.raw<Tree | null>(null);
  let failed = $state('');
  let shape = $state<'rings' | 'boxes'>('rings');
  let hover = $state('');
  let asked = 0;

  async function open(node: number, focus = false): Promise<void> {
    const mine = ++asked;
    try {
      const r = await api<Tree>(`/fusha/tree?scan=${scan.id}&node=${node}&depth=${RINGS}`);
      if (mine !== asked) return;
      tree = r;
      hover = '';
      if (focus) setTimeout(() => document.querySelector<HTMLElement>('.nodes .link')?.focus());
    } catch (err) {
      if (mine === asked) failed = failure(err, 'fusha.failed');
    }
  }
  $effect(() => {
    void open(0);
  });

  const kids = $derived([...(tree?.node.children ?? [])].sort((a, b) => b.bytes - a.bytes));
  const kind = (n: TreeNode): string => t(`fusha.kind.${n.kind}` as MessageKey);
  const share = (n: TreeNode): string => `${((100 * n.bytes) / Math.max(1, tree?.node.bytes ?? 1)).toFixed(1)}%`;

  function onclick(e: MouseEvent): void {
    const id = (e.target as HTMLElement).getAttribute('data-id');
    const file = (e.target as HTMLElement).getAttribute('data-file');
    if (id) void open(Number(id));
    else if (file) openInspect(`node:${scan.id}/${file}`);
  }
  function onpointermove(e: MouseEvent): void {
    hover = (e.target as HTMLElement).getAttribute('data-name') ?? '';
  }

  function onkeydown(e: KeyboardEvent): void {
    const at = e.target as HTMLElement;
    const all = [...(at.closest('.nodes')?.querySelectorAll<HTMLElement>('.link') ?? [])];
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    const path = tree?.path ?? [];
    const up = path[path.length - 2];
    if (step) all[all.indexOf(at) + step]?.focus();
    else if (e.key === 'Backspace' && up) void open(up.id, true);
    else return;
    e.preventDefault();
  }
</script>

{#if failed}
  <p role="status">{failed}</p>
{:else if !tree}
  <Skeleton label={t('fusha.tab.map')} />
{:else}
  {@const root = tree.node}
  <nav aria-label={t('fusha.map.path')} dir="ltr">
    {#each tree.path as p, i (p.id)}
      {#if i > 0}<span class="muted" aria-hidden="true">/</span>{/if}
      <button type="button" disabled={i === tree.path.length - 1} onclick={() => open(p.id)}>{p.name}</button>
    {/each}
    <button type="button" class="alt" onclick={() => (shape = shape === 'rings' ? 'boxes' : 'rings')}>
      {t(shape === 'rings' ? 'fusha.map.boxes' : 'fusha.map.rings')}
    </button>
  </nav>
  <div class="split">
    <figure aria-hidden="true">
      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
      <svg viewBox={shape === 'rings' ? '-220 -220 440 440' : `0 0 ${W} ${H}`} {onclick} {onpointermove}>
        {#if shape === 'rings'}
          {#each sunburst(root, RINGS, 64, 50) as a (a.node.id)}
            <path d={a.d} class="r{a.ring} {a.node.label ?? ''}" data-id={a.node.children ? a.node.id : undefined} data-file={a.node.id} data-name="{a.node.name} · {data(a.node.bytes)}" />
          {/each}
          <text y="-4">{root.name}</text>
          <text y="16" class="sub">{data(root.bytes)}</text>
        {:else}
          {#each treemap(root, W, H, 3) as b (b.node.id)}
            <rect x={b.x} y={b.y} width={Math.max(0, b.w - 1)} height={Math.max(0, b.h - 1)} class="r1 {b.node.label ?? ''}" data-id={b.node.children ? b.node.id : undefined} data-file={b.node.id} data-name="{b.node.name} · {data(b.node.bytes)}" />
            {#if b.w > 60 && b.h > 18}<text class="in" x={b.x + 5} y={b.y + 14}>{b.node.name.slice(0, Math.floor(b.w / 8))}</text>{/if}
          {/each}
        {/if}
      </svg>
      <p class="muted legend">
        {#each LABELS.slice(0, 3) as l (l)}<span><i class={l}></i> {t(labelKey[l])}</span>{/each}
        <span><i></i> {t('fusha.map.stays')}</span>
      </p>
      <figcaption class="muted" dir="auto">{hover || t('fusha.map.hint')}</figcaption>
    </figure>
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <ul class="nodes rows" {onkeydown}>
      {#each kids as n (n.id)}
        <li>
          <span class="who">
            {#if n.children}<button type="button" class="link" dir="ltr" onclick={() => open(n.id, true)}>{n.name}</button>{:else}<span dir="ltr">{n.name}</span>{/if}
            <span class="muted">
              {kind(n)}{#if n.label}&nbsp;· <StatusMark kind={labelKind[n.label]} label="" /> {t(labelKey[n.label])}{/if}
            </span>
          </span>
          <span class="size" title={t('fusha.exact', { n: n.bytes.toLocaleString('en') })}><bdi>{data(n.bytes)}</bdi> <span class="muted">{share(n)}</span>
            <button type="button" aria-label={t('fusha.node.about', { name: n.name })} onclick={() => openInspect(`node:${scan.id}/${n.id}`)}>{t('fusha.node.details')}</button></span>
        </li>
      {/each}
      {#if root.more}
        <li><span class="who muted">{t('fusha.map.more', { n: root.more.n })}</span><span class="size">{data(root.more.bytes)}</span></li>
      {/if}
    </ul>
  </div>
{/if}

<style>
  nav {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    margin-bottom: var(--space-3);
  }
  .alt {
    margin-inline-start: auto;
  }
  .split {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
    gap: var(--space-5);
  }
  figure {
    margin: 0;
  }
  svg {
    width: 100%;
    max-height: 62dvh;
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: var(--space-1) var(--space-3);
  }
  i {
    display: inline-block;
    width: 8px;
    height: 8px;
    background: var(--series-8);
  }
  path,
  rect {
    fill: var(--series-8);
    stroke: var(--bg);
  }
  .r2 {
    fill-opacity: 0.75;
  }
  .r3 {
    fill-opacity: 0.5;
  }
  .rebuild {
    background: var(--ok);
    fill: var(--ok);
  }
  .redownload {
    background: var(--warn);
    fill: var(--warn);
  }
  .restorable {
    background: var(--series-7);
    fill: var(--series-7);
  }
  [data-file] {
    cursor: pointer;
  }
  [data-file]:hover {
    stroke: var(--text);
  }
  text {
    fill: var(--text);
    text-anchor: middle;
    font-size: 15px;
    pointer-events: none;
  }
  .sub {
    fill: var(--text-muted);
    font-size: 13px;
  }
  .in {
    fill: var(--accent-contrast);
    text-anchor: start;
    font-size: 11px;
  }
  figcaption {
    text-align: center;
  }
</style>
