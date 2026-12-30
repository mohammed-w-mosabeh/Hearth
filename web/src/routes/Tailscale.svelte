<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import DeviceRow from '../components/tailnet/DeviceRow.svelte';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import type { Launcher } from '../lib/launch';
  import { COMMANDS, keyState, netcheck, servedAt, sorted, stateOf, view as fetchView, type Net, type View } from '../lib/tailnet';

  // Tailscale, only to look at (docs/specs/plus.md C6).
  let v = $state.raw<View | null>(null);
  let failed = $state('');
  let names = $state(false);
  let launcher = $state.raw<Launcher | null>(null);
  let net = $state.raw<Net | null>(null);
  let checking = $state(false);
  let netFailed = $state('');

  const now = $derived(v ? stateOf(v) : '');
  const devices = $derived(v ? sorted(v.devices, locale()) : []);
  const key = $derived(v?.me ? keyState(v.me, Date.now()) : 'never');
  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });

  async function load(): Promise<void> {
    try {
      v = await fetchView(names);
      failed = '';
    } catch (err) {
      failed = failure(err, 'action.failed');
    }
  }
  const loadLauncher = (): Promise<void> => api<Launcher>('/launcher').then((l) => void (launcher = l)).catch(() => void (launcher = null));
  $effect(() => void load());
  $effect(() => void loadLauncher());

  async function check(): Promise<void> {
    if (checking) return;
    checking = true;
    net = null;
    netFailed = '';
    try {
      net = await netcheck();
    } catch {
      netFailed = t('tn.net.failed');
    } finally {
      checking = false;
    }
  }
  const word = (on: boolean): string => t(on ? 'tn.yes' : 'tn.no');
</script>

{#snippet command(c: string)}<p>{t('tn.command')} <code dir="ltr">{c}</code></p>{/snippet}

<header>
  <h1>{t('nav.tailscale')}</h1>
  <p>{t('tn.lead')}</p>
</header>
{#if failed}<p class="trouble" role="alert"><span aria-hidden="true">▲</span> {failed} <button type="button" class="btn" onclick={load}>{t('tn.reload')}</button></p>{/if}
{#if !v}
  {#if !failed}<Skeleton label={t('tn.reading')} rows={6} />{/if}
{:else if now === 'none'}
  <EmptyState title={t('tn.s.none')} body={t('tn.noneBody')} icon="network" />
{:else}
  <section class="card" aria-labelledby="tn-state">
    <h2 id="tn-state"><span class={now === 'running' ? 'ok' : 'warn'} aria-hidden="true">{now === 'running' ? '●' : '▲'}</span> {t(`tn.s.${now}` as MessageKey, { word: v.word })}</h2>
    {#if now !== 'running'}<p>{t(`tn.b.${now}` as MessageKey)}</p>{/if}
    {#if COMMANDS[now]}{@render command(COMMANDS[now])}{/if}
    {#if v.me}
      <dl>
        <div><dt>{t('tn.name')}</dt><dd><bdi dir="ltr">{v.me.dns || v.me.name}</bdi></dd></div>
        <div><dt>{t('tn.addresses')}</dt><dd>{#each v.me.ips as x, i (i)}{#if i}, {/if}<code dir="ltr">{x}</code>{/each}</dd></div>
        {#if v.network}<div><dt>{t('tn.network')}</dt><dd><bdi>{v.network}</bdi></dd></div>{/if}
        <div><dt>{t('tn.exitNode')}</dt><dd><bdi>{v.exit || t('tn.exitNone')}</bdi></dd></div>
        {#if v.me.routes.length}<div><dt>{t('tn.myRoutes')}</dt><dd><bdi dir="ltr">{v.me.routes.join(', ')}</bdi></dd></div>{/if}
        <div><dt>{t('tn.key')}</dt><dd class={key === 'soon' || key === 'expired' ? 'warn' : ''}>{key === 'never' ? t('tn.keyNever') : key === 'expired' ? t('tn.keyEnded') : stamp(v.me.expires)}</dd></div>
      </dl>
      {#if key === 'soon' || key === 'expired'}{@render command('sudo tailscale up --force-reauth')}{/if}
    {/if}
    {#if v.version}
      <p class="muted">{t('tn.version', { v: v.version })}{#if !v.tested} <span class="warn">{t('tn.untested')}</span>{/if}</p>
      {#if v.update}<p class={v.security ? 'crit' : 'warn'}>▲ {t(v.security ? 'tn.updateSecurity' : 'tn.update', { v: v.update })}</p>{@render command('sudo tailscale update')}{/if}
    {/if}
  </section>

  {#if v.health.length}
    <section class="card" aria-labelledby="tn-health"><h2 id="tn-health"><span class="warn" aria-hidden="true">▲</span> {t('tn.health')}</h2><ul>{#each v.health as h, i (i)}<li>{h}</li>{/each}</ul></section>
  {/if}

  {#if now !== 'no_daemon'}
    <section class="card" aria-labelledby="tn-served">
      <h2 id="tn-served">{t('tn.served')}</h2>
      {#if v.serve_unknown}<p class="warn">▲ {t('tn.servedUnknown')}</p>
      {:else if v.served.length === 0}<p class="muted">{t('tn.servedNone')}</p>{/if}
      <ul>
        {#each v.served as s, i (i)}
          <li>
            <code dir="ltr">{servedAt(s)}</code>{#if s.to} → <code dir="ltr">{s.to}</code>{/if}
            <span class="muted">{t(`tn.w.${s.what}` as MessageKey)}{#if s.service}, <bdi>{s.service}</bdi>{/if}{#if s.brief}, {t('tn.brief')}{/if}</span>
            <strong class={s.public ? 'crit' : 'muted'}>{s.public ? `▲ ${t('tn.public')}` : t('tn.private')}</strong>
          </li>
        {/each}
      </ul>
      {#if v.served.some((s) => s.public)}<p>{t('tn.publicBody')}</p>{@render command('tailscale funnel reset')}{/if}
    </section>

    <section class="card" aria-labelledby="tn-devices">
      <h2 id="tn-devices">{t('tn.devices', { n: devices.length })}</h2>
      {#if v.others > 0 || names}
        <label class="row"><input type="checkbox" checked={names} onchange={(e) => (names = e.currentTarget.checked)} /> {t('tn.names', { n: v.others })}</label>
      {/if}
      {#if devices.length === 0}<p class="muted">{t('tn.alone')}</p>{/if}
      <ul class="list">{#each devices as d, i (i)}<DeviceRow device={d} hosts={launcher?.hosts ?? null} onlauncher={loadLauncher} />{/each}</ul>
    </section>
  {/if}

  <section class="card" aria-labelledby="tn-net">
    <h2 id="tn-net">{t('tn.net')}</h2>
    <p class="muted">{t('tn.netBody')}</p>
    <button type="button" class="btn" disabled={checking} onclick={check}>{checking ? t('tn.net.running') : t('tn.net.go')}</button>
    <div role="status">
      {#if netFailed}<p class="crit">▲ {netFailed}</p>{/if}
      {#if net}
        <dl>
          <div><dt>{t('tn.net.udp')}</dt><dd class={net.udp ? '' : 'warn'}>{word(net.udp)}{#if !net.udp}. {t('tn.net.noUdp')}{/if}</dd></div>
          <div><dt>IPv4</dt><dd>{word(net.ipv4)}</dd></div>
          <div><dt>IPv6</dt><dd>{word(net.ipv6)}</dd></div>
          {#if net.varies}<div><dt>{t('tn.net.varies')}</dt><dd>{word(net.varies === 'yes')}{#if net.varies === 'yes'}. {t('tn.net.hard')}{/if}</dd></div>{/if}
          <div><dt>{t('tn.net.mapping')}</dt><dd><bdi dir="ltr">{net.mapping.join(', ') || t('tn.no')}</bdi></dd></div>
          <div><dt>{t('tn.net.relay')}</dt><dd>{net.relays_up ? t('tn.net.near', { ms: net.relay_ms, n: net.relays_up }) : t('tn.no')}</dd></div>
          {#if net.captive}<div><dt>{t('tn.net.captive')}</dt><dd class="warn">{t('tn.yes')}</dd></div>{/if}
        </dl>
      {/if}
    </div>
  </section>
{/if}

<style>
  header { margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); overflow-wrap: anywhere; }
  p, li, dt, dd, label { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; max-width: 75ch; }
  header p { color: var(--text-muted); }
  ul { margin: 2px 0; padding-inline-start: var(--space-4); }
  .list { list-style: none; padding: 0; }
  .row { display: flex; gap: var(--space-2); align-items: center; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); min-width: 0; }
  dl { display: grid; gap: 2px; margin: var(--space-2) 0; }
  dl > div { display: flex; flex-wrap: wrap; gap: 0 var(--space-3); }
  dt { color: var(--text-muted); min-inline-size: 12em; }
  dd { margin: 0; min-inline-size: 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .crit { color: var(--crit); }
  .trouble { border-inline-start: 3px solid var(--crit); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
