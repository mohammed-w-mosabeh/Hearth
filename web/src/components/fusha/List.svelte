<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import { byGroup, byLabel, exact, labelKey, labelKind, reasons, selectable, titled, toggled, type Finding } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';
  import { openInspect } from '../../lib/router.svelte';

  // The ledger: findings by how they come back, one tick box each.
  let { items, chosen, by, onchoose, onkeep, onalone }: {
    items: Finding[];
    chosen: ReadonlySet<number>;
    by: 'label' | 'group';
    /** Without it nothing can be ticked. */
    onchoose?: ((v: Set<number>) => void) | undefined;
    onkeep?: ((f: Finding) => void) | undefined;
    /** Reviews one thing by itself. */
    onalone?: ((f: Finding) => void) | undefined;
  } = $props();

  const now = Date.now();
  let hidden = $state(true);
  const metered = $derived(items.filter((f) => f.metered).length);
  const shown = $derived(hidden ? items.filter((f) => !f.metered) : items);
  const groups = $derived(by === 'label' ? byLabel(shown) : byGroup(shown));

  /** The arrows move from box to box, over the headings; Space ticks. */
  function onkeydown(e: KeyboardEvent): void {
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    const at = e.target as HTMLElement;
    if (!step || at.tagName !== 'INPUT') return;
    const all = [...document.querySelectorAll<HTMLElement>('.rows input:enabled')];
    all[all.indexOf(at) + step]?.focus();
    e.preventDefault();
  }
</script>

{#if metered > 0}
  <p class="muted">
    {t('fusha.metered', { n: metered })}
    <button type="button" onclick={() => (hidden = !hidden)}>{t(hidden ? 'fusha.metered.show' : 'fusha.metered.hide')}</button>
  </p>
{/if}
{#each groups as g (g.key)}
  <section class="card">
    {#if g.label}
      <h2><StatusMark kind={labelKind[g.label]} label="" /> {t(labelKey[g.label])} <bdi class="muted">{data(g.bytes)}</bdi></h2>
      <p class="muted">{t(`fusha.about.${g.label}` as MessageKey)}</p>
    {:else}
      <h2>{t(`fusha.group.${g.key}` as MessageKey)} <bdi class="muted">{data(g.bytes)}</bdi></h2>
    {/if}
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <ul class="rows" {onkeydown}>
      {#each g.items as f (f.id)}
        <li>
          {#if onchoose && !f.alone}
            <input
              type="checkbox"
              id="f{f.id}"
              checked={chosen.has(f.id)}
              disabled={!selectable(f)}
              onchange={() => onchoose(toggled(chosen, f.id))}
            />
          {/if}
          <label for="f{f.id}">
            <b>{titled(f)}</b>
            <span class="muted">{#if !g.label}<StatusMark kind={labelKind[f.label]} label="" /> {t(labelKey[f.label])}&nbsp;· {/if}{reasons(f, now)}</span>
            {#if f.path}<span class="muted mono path" dir="ltr">{f.path}</span>{/if}
            {#if f.command}<span class="muted"><code dir="ltr">{f.command}</code></span>{/if}
            {#if f.in_use_by}<span class="lock">{t('fusha.inuse', { name: f.in_use_by })}</span>{/if}
            {#if f.app}<span class="lock">{t('fusha.app', { name: f.app })}</span>{/if}
            {#if f.note || f.hint}<span class="muted">{f.note ?? f.hint}</span>{/if}
          </label>
          <span class="size" title={exact(f.bytes)}>
            <bdi>{f.upto ? t('fusha.upto', { size: data(f.bytes) }) : data(f.bytes - f.shared)}</bdi>
            <button type="button" aria-label={t('fusha.node.about', { name: f.title })} onclick={() => openInspect(`find:${f.id}`)}>{t('fusha.node.details')}</button>
            {#if f.container}
              {@const id = f.container}
              <button type="button" onclick={() => openInspect(`container:${id}`)}>{t('fusha.log.open')}</button>
            {:else if f.alone && !f.readonly && onalone}
              <button type="button" aria-label={t('fusha.alone.for', { name: f.title })} onclick={() => onalone(f)}>{t('fusha.alone')}</button>
            {/if}
            {#if onkeep && f.path && !f.readonly && f.group !== 'system' && f.group !== 'docker'}
              <button type="button" aria-label={t('fusha.keep.for', { name: f.title })} onclick={() => onkeep(f)}>{t('fusha.keep')}</button>
            {/if}
          </span>
        </li>
      {/each}
    </ul>
  </section>
{:else}
  <p class="muted">{t('fusha.none')}</p>
{/each}
