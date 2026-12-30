<script lang="ts">
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import type { Host } from '../../lib/launch';
  import { keyState, withAddress, type Device } from '../../lib/tailnet';
  import { toast } from '../../lib/toast.svelte';

  // One device of the network, and its address for a Launcher host.
  let { device, hosts, onlauncher }: { device: Device; hosts: Host[] | null; onlauncher: () => void } = $props();

  let picked = $state('');
  let busy = $state(false);
  const d = $derived(device);
  const ip = $derived(d.ips[0] ?? '');
  const name = $derived(d.nameless ? t('tn.somebody') : d.name || d.dns || ip);
  const own = $derived(hosts?.filter((h) => !h.self) ?? []);
  const has = $derived(own.find((h) => h.addresses.some((a) => d.ips.includes(a) || a === d.dns)));
  const key = $derived(keyState(d, Date.now()));
  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });

  async function add(): Promise<void> {
    if (busy || !ip) return;
    busy = true;
    try {
      const h = own.find((x) => String(x.id) === picked);
      const body = h ? { name: h.name, addresses: withAddress(h, ip) ?? h.addresses } : { name, addresses: [ip] };
      await api(h ? `/launcher/hosts/${h.id}` : '/launcher/hosts', { method: h ? 'PUT' : 'POST', body: JSON.stringify(body) });
      toast(t('tn.added', { name: h?.name ?? name }));
      onlauncher();
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
</script>

<li>
  <div class="head">
    <strong><bdi>{name}</bdi></strong>
    <span class={d.online ? 'ok' : 'muted'}>{d.online ? `● ${t('tn.online')}` : `○ ${d.seen ? t('tn.seen', { at: stamp(d.seen) }) : t('tn.offline')}`}</span>
    {#if d.path === 'direct' || d.path === 'relay' || d.path === 'peer_relay'}<span class="muted">{t(`tn.path.${d.path}` as MessageKey, { relay: d.relay })}</span>{/if}
    {#if d.exit}<span class="ok">{t('tn.exit')}</span>{:else if d.exit_can}<span class="muted">{t('tn.exitCan')}</span>{/if}
    {#if d.shared}<span class="muted">{t('tn.shared')}</span>{/if}
  </div>
  <div class="muted">
    {#each d.ips as x, i (i)}{#if i}, {/if}<code dir="ltr">{x}</code>{/each}{#if d.os}, <bdi>{d.os}</bdi>{/if}{#if d.user}, <bdi>{d.user}</bdi>{/if}{#if d.tags.length}, <bdi>{d.tags.join(', ')}</bdi>{/if}
  </div>
  {#if d.routes.length}<div class="muted">{t('tn.routes', { list: d.routes.join(', ') })}</div>{/if}
  {#if key === 'expired'}<div class="warn">▲ {t('tn.keyEnded')}</div>{:else if key === 'soon'}<div class="warn">▲ {t('tn.keySoon', { at: stamp(d.expires) })}</div>{/if}
  {#if hosts && ip}
    {#if has}<div class="muted">{t('tn.inLauncher', { name: has.name })}</div>
    {:else}
      <details><summary>{t('tn.launcher')}</summary>
        <form onsubmit={(e) => { e.preventDefault(); void add(); }}>
          <label>{t('tn.host')} <select bind:value={picked}><option value="">{t('tn.newHost')}</option>{#each own as h (h.id)}<option value={String(h.id)}>{h.name}</option>{/each}</select></label>
          <button type="submit" class="btn" disabled={busy} aria-label={`${t('tn.add')}: ${name}`}>{t('tn.add')}</button>
        </form>
      </details>
    {/if}
  {/if}
</li>

<style>
  li { display: grid; gap: 2px; padding: var(--space-2) 0; border-bottom: 1px solid var(--border); font-size: 13px; overflow-wrap: anywhere; }
  li:last-child { border-bottom: 0; }
  .head, form { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  .muted, summary { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  select, .btn { font: inherit; font-size: 12px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: 2px var(--space-2); max-width: 100%; }
  .btn { cursor: pointer; }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
