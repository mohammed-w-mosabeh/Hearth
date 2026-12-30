<script lang="ts">
  import { api } from '../../lib/api';
  import { t, type MessageKey } from '../../lib/i18n';
  import type { Launcher } from '../../lib/launch';
  import { emptyDraft } from '../../lib/launcher';
  import { qr, qrPath } from '../../lib/qr';
  import { smbLink, tile, windowsPath, type Share, type Tried, type View } from '../../lib/shares';
  import { toast } from '../../lib/toast.svelte';
  import { why } from './words';

  // One shared folder: who gets in, how to reach it, and a test of it.
  let { share, view, launcher, onstop, onlauncher }: { share: Share; view: View; launcher: Launcher | null; onstop: (s: Share) => void; onlauncher: () => void } = $props();

  let host = $state('');
  let password = $state('');
  let busy = $state(false);
  let tried = $state.raw<Tried | null>(null);
  let problem = $state('');

  const id = $props.id();
  // An address works on every device; the name only where names are passed on.
  const at = $derived(host || (view.hosts[1] ?? view.hosts[0] ?? ''));
  const link = $derived(at ? smbLink(at, share.name) : '');
  const code = $derived(link ? qr(link) : null);
  const inLauncher = $derived(launcher !== null && tile(launcher.services, link));

  async function copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('sh.copied'));
    } catch {
      toast(t('sh.noCopy'), { tone: 'error' });
    }
  }
  async function test(): Promise<void> {
    if (busy || !password) return;
    busy = true;
    tried = null;
    problem = '';
    try {
      tried = await api<Tried>('/samba/test', { method: 'POST', body: JSON.stringify({ share: share.name, password }) });
    } catch (err) {
      problem = why(err);
    } finally {
      password = '';
      busy = false;
    }
  }
  async function add(): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await api('/launcher/services', { method: 'POST', body: JSON.stringify({ ...emptyDraft(), name: share.name, url: link, check_port: 445, icon: 'builtin:server' }) });
      toast(t('sh.added', { name: share.name }));
      onlauncher();
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
  const access = (mode: string): string => t(`sh.m.${mode === 'full' || mode === 'read' ? mode : 'none'}` as MessageKey);
</script>

{#snippet address(label: string, text: string)}
  <div class="address"><dt>{label}</dt><dd><code dir="ltr">{text}</code> <button type="button" class="btn small" onclick={() => copy(text)} aria-label={`${t('sh.copy')}: ${label}`}>{t('sh.copy')}</button></dd></div>
{/snippet}

<article class="card" aria-labelledby={`${id}-t`}>
  <div class="head">
    <h3 id={`${id}-t`}><bdi>{share.name}</bdi></h3>
    <span class="muted">{share.from === 'conf' ? t('sh.fromConf') : share.mine ? t('sh.fromMe') : t('sh.fromOther')}</span>
  </div>
  {#if share.path}<p><code dir="ltr">{share.path}</code></p>{/if}
  {#if share.problem}<p class="crit"><span aria-hidden="true">▲</span> {t(`sh.p.${share.problem}` as MessageKey)}</p>{/if}
  {#if share.guest}<p class="warn"><span aria-hidden="true">▲</span> {t('sh.guest')}</p>{/if}
  {#if share.from === 'user'}
    <ul>{#each share.who as w (w.name)}<li><bdi>{w.name}</bdi>: {access(w.mode)}</li>{/each}</ul>
  {:else}
    <p>
      {share.readers.length ? t('sh.only', { who: share.readers.join(', ') }) : t('sh.every')}
      {share.write ? t('sh.canWrite') : share.writers.length ? t('sh.onlyWrite', { who: share.writers.join(', ') }) : t('sh.readOnly')}
    </p>
    <p class="muted">{t('sh.confNote')} <a href="#/config">{t('sh.confLink')}</a></p>
  {/if}

  {#if share.kind === 'folder' && at}
    <details>
      <summary>{t('sh.reach')}</summary>
      {#if view.hosts.length > 1}
        <label>{t('sh.host')} <select value={at} onchange={(e) => (host = e.currentTarget.value)}>{#each view.hosts as h (h)}<option value={h}>{h}</option>{/each}</select></label>
      {/if}
      <div class="ways">
        <dl>
          {@render address('Windows', windowsPath(at, share.name))}
          {@render address('macOS', link)}
          {@render address('Linux', link)}
          {@render address('Android', link)}
        </dl>
        {#if code}
          <figure><svg viewBox={`0 0 ${code.length + 8} ${code.length + 8}`} role="img" aria-label={t('sh.qr', { name: share.name })} shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#fff" /><path d={qrPath(code)} fill="#000" /></svg></figure>
        {/if}
      </div>
      <p class="muted">{t('sh.how')}</p>
    </details>
    <details>
      <summary>{t('sh.test')}</summary>
      <p class="muted">{view.client ? t('sh.testBody') : t('sh.e.no_client')}</p>
      {#if view.client}
        <form onsubmit={(e) => { e.preventDefault(); void test(); }}>
          <label>{t('sh.password')} <input type="password" autocomplete="off" maxlength="127" bind:value={password} /></label>
          <button type="submit" class="btn" disabled={busy || !password}>{busy ? t('sh.testing') : t('sh.testGo')}</button>
        </form>
      {/if}
      <div role="status">
        {#if problem}<p class="crit">▲ {problem}</p>{/if}
        {#if tried}
          <p class={tried.ok ? 'ok' : 'crit'}>{tried.ok ? '●' : '▲'} {tried.ok ? t('sh.t.ok', { host: tried.host }) : t(`sh.t.${tried.code}` as MessageKey)}</p>
          <p class={tried.closed ? 'ok' : 'crit'}>{tried.closed ? '●' : '▲'} {t(tried.closed ? 'sh.t.closed' : 'sh.t.open')}</p>
        {/if}
      </div>
    </details>
  {/if}
  <div class="row">
    {#if share.kind === 'folder' && link && launcher}
      {#if inLauncher}<span class="muted">{t('sh.inLauncher')}</span>{:else}<button type="button" class="btn small" disabled={busy} onclick={add} aria-label={`${t('sh.toLauncher')}: ${share.name}`}>{t('sh.toLauncher')}</button>{/if}
    {/if}
    {#if share.mine}<button type="button" class="btn small" onclick={() => onstop(share)} aria-label={`${t('sh.stop')}: ${share.name}`}>{t('sh.stop')}</button>{/if}
  </div>
</article>

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); min-width: 0; }
  .head, .row, .ways, form { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  .ways { align-items: flex-start; justify-content: space-between; }
  h3 { font-size: 15px; margin: 0; overflow-wrap: anywhere; }
  p, li, summary, label, dd, dt { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; }
  ul { margin: 2px 0; padding-inline-start: var(--space-4); }
  dl { margin: var(--space-2) 0; min-width: 0; flex: 1 1 18em; }
  .address { padding: 2px 0; }
  dt { color: var(--text-muted); }
  dd { margin: 0; }
  details { margin: var(--space-2) 0; }
  figure { margin: 0; }
  svg { inline-size: 148px; block-size: 148px; display: block; border-radius: var(--radius-s); }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .crit { color: var(--crit); }
  input, select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border-strong, var(--border)); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); max-width: 100%; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
