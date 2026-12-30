<script lang="ts">
  import ServiceIcon from './ServiceIcon.svelte';
  import StateMark from './StateMark.svelte';
  import type { Snippet } from 'svelte';
  import { locale, t } from '../../lib/i18n';
  import { addressOf, safeLink, targetOf, type Service, type Status } from '../../lib/launch';
  import type { Size } from '../../lib/arrange';
  import { hostOf, isBad, shownState } from '../../lib/launcher';

  // A tile is a plain link: click, middle-click and the keyboard do what they
  // do on any link. Why and the menu stand beside it, not inside.
  let {
    service,
    status,
    helpers = [],
    newer = false,
    states = {},
    size = 'card',
    links = true,
    onopen,
    onwhy,
    onmenu,
    numbers,
  }: {
    service: Service;
    status: Status | undefined;
    helpers?: Service[];
    newer?: boolean | undefined; // its app has an image update waiting
    states?: Record<string, Status>;
    size?: Size;
    links?: boolean; // the demo view opens nothing
    onopen?: (s: Service) => void;
    onwhy?: ((s: Service) => void) | undefined;
    onmenu?: ((e: MouseEvent, s: Service) => void) | undefined;
    numbers?: Snippet | undefined; // the live numbers, of a full card
  } = $props();

  const state = $derived(shownState(service, status));
  const url = $derived(links ? safeLink(addressOf(service, status)) : null);
  const target = $derived(url ? targetOf(url, service.same_tab) : undefined);
  const other = $derived(url !== null && url !== service.url);

  function when(ms: number): string {
    const d = new Date(ms);
    const today = d.toDateString() === new Date().toDateString();
    return d.toLocaleString(locale(), today ? { timeStyle: 'short' } : { dateStyle: 'medium' });
  }
</script>

<div class="tile {size || 'card'}" class:bad={isBad(state)} data-service={service.id}>
  <a href={url} {target} rel="noopener noreferrer" title={size === 'icon' ? `${service.name}\n${url ?? ''}` : url} data-pin={service.pin || undefined} onclick={() => url && onopen?.(service)} onauxclick={(e) => e.button === 1 && url && onopen?.(service)}>
    <ServiceIcon {service} />
    <span class="text" class:visually-hidden={size === 'icon'}>
      <strong><bdi>{service.name}</bdi></strong>
      {#if size !== 'compact' && size !== 'icon'}<span class="sub"><bdi>{service.description || hostOf(service.url)}</bdi></span>{/if}
    </span>
    {#if service.pin && size !== 'icon'}<kbd title={t('launch.digit', { n: service.pin })}>{service.pin}</kbd>{/if}
  </a>
  <div class="foot">
    <span class="state">
      <StateMark {state} wordless={size === 'icon' || size === 'compact'} />
      {#if size === 'icon' || size === 'compact'}<!-- the mark says it -->{:else if status && state !== 'paused' && !isBad(state)}<span class="l-muted" aria-hidden="true">·</span> <span class="l-muted">{t('launch.ms', { n: status.latency_ms })}</span>{/if}
      {#if status?.since && state !== 'paused' && size !== 'icon' && size !== 'compact'}<span class="l-muted" aria-hidden="true">·</span> <span class="l-muted">{t('launch.since', { when: when(status.since) })}</span>{/if}
    </span>
    {#if isBad(state) && onwhy && size !== 'icon'}
      <button type="button" class="l-btn small" aria-label={t('launch.whyOf', { name: service.name })} onclick={() => onwhy(service)}>{t('launch.why')}</button>
    {/if}
    {#if onmenu}
      <button type="button" class="more" aria-haspopup="true" aria-label={t('launch.actions', { name: service.name })} onclick={(e) => onmenu(e, service)}>⋯</button>
    {/if}
  </div>
  {#if size !== 'icon' && size !== 'compact'}{@render numbers?.()}{/if}
  {#if state !== 'paused' && size !== 'icon' && size !== 'compact'}
    {#if other && url}<p>{t('launch.opensAt', { host: hostOf(url) })}</p>{/if}
    {#if status?.redirect}<p>{t('launch.sendsTo', { url: status.redirect })}</p>{/if}
    {#if newer && links}<p>{t('launch.newer')} <a class="plain" href="#/applications">{t('launch.newerWhere')}</a></p>{/if}
    {#if status?.helper}<p class="l-warn">{t('launch.helperDown', { name: status.helper })}</p>{/if}
    {#if status?.cert_expires}<p class="l-warn">{t('launch.certUntil', { date: new Date(status.cert_expires).toLocaleDateString(locale()) })}</p>{/if}
  {/if}
  {#if helpers.length > 0 && size !== 'icon' && size !== 'compact'}
    <p class="helpers">
      {t('launch.helpers')}
      {#each helpers as h (h.id)}
        <span><StateMark state={shownState(h, states[String(h.id)])} wordless />{#if onmenu}<button type="button" class="link" aria-label={t('launch.actions', { name: h.name })} onclick={(e) => onmenu(e, h)}><bdi>{h.name}</bdi></button>{:else}<bdi>{h.name}</bdi>{/if}</span>
      {/each}
    </p>
  {/if}
</div>

<style>
  .tile {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    height: 100%;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3);
    min-width: 0;
  }
  .compact {
    flex-direction: row;
    align-items: center;
    padding: var(--space-1) var(--space-2);
  }
  .compact a {
    flex: 1;
  }
  .compact .state {
    flex: none;
  }
  .icon {
    align-items: center;
    gap: 0;
    padding: var(--space-2) var(--space-1) 0;
  }
  .icon .foot {
    gap: 0;
  }
  .tile:hover {
    border-color: var(--accent);
  }
  .tile.bad {
    border-color: var(--crit);
  }
  a {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    color: var(--text);
    text-decoration: none;
    min-width: 0;
  }
  a:hover strong {
    text-decoration: underline;
  }
  .text {
    flex: 1;
    display: grid;
    min-width: 0;
  }
  strong,
  .sub {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub,
  p,
  .foot {
    font-size: 12px;
  }
  .sub {
    color: var(--text-muted);
  }
  p {
    margin: 0;
    overflow-wrap: anywhere;
    color: var(--text-muted);
  }
  p.l-warn {
    color: var(--warn);
  }
  .foot {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 26px;
  }
  .state {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 var(--space-1);
    flex: 1;
    min-width: 0;
  }
  .small {
    font-size: 12px;
    padding: 0 var(--space-2);
    line-height: 24px;
  }
  .more {
    font: inherit;
    color: var(--text-muted);
    background: none;
    border: 0;
    border-radius: var(--radius-s);
    min-width: 28px;
    min-height: 26px;
    cursor: pointer;
  }
  .more:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .link {
    font: inherit;
    color: var(--text);
    background: none;
    border: 0;
    padding: 0 2px;
    min-height: 24px;
    cursor: pointer;
  }
  .link:hover {
    text-decoration: underline;
  }
  .helpers {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0 var(--space-3);
  }
  kbd {
    font-family: var(--font-mono);
    font-size: 12px;
    color: var(--text-muted);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: 0 var(--space-1);
  }
</style>
