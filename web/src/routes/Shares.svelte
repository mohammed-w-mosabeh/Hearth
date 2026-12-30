<script lang="ts">
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import ShareCard from '../components/shares/ShareCard.svelte';
  import ShareForm from '../components/shares/ShareForm.svelte';
  import { why } from '../components/shares/words';
  import Skeleton from '../components/Skeleton.svelte';
  import { preview, reasonKey, run, type Params, type Plan } from '../lib/actions';
  import { api } from '../lib/api';
  import { t, type MessageKey } from '../lib/i18n';
  import type { Launcher } from '../lib/launch';
  import { nextStep, STEPS, view as fetchView, type View } from '../lib/shares';
  import { toast } from '../lib/toast.svelte';

  // Shared folders (docs/specs/plus.md C6, SECURITY S35).
  interface Pending { kind: string; action: string; target: string; params: Params; plan: Plan; title: string; verb: string; body: string; done: MessageKey }

  let v = $state.raw<View | null>(null);
  let launcher = $state.raw<Launcher | null>(null);
  let failed = $state('');
  let pending = $state.raw<Pending | null>(null);
  let password = $state('');
  let again = $state('');
  let busy = $state(false);
  let made = $state(0);

  const step = $derived(v ? nextStep(v) : null);
  const users = $derived(v?.shares.filter((s) => s.from === 'user') ?? []);
  const confs = $derived(v?.shares.filter((s) => s.from === 'conf') ?? []);

  async function load(): Promise<void> {
    try {
      v = await fetchView();
      failed = '';
    } catch (err) {
      failed = why(err);
    }
  }
  const loadLauncher = (): Promise<void> => api<Launcher>('/launcher').then((l) => void (launcher = l)).catch(() => void (launcher = null));
  $effect(() => {
    void load();
    void loadLauncher();
  });

  async function ask(p: Omit<Pending, 'plan'>): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      const plan = await preview(p.kind, p.action, p.target, p.params);
      const first = plan.blocked[0];
      if (plan.items.length === 0 && first) toast(t(reasonKey(first.reason), { detail: first.detail ?? '', user: '' }), { tone: 'error' });
      else pending = { ...p, plan };
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
  async function confirmed(typed: string): Promise<void> {
    const p = pending;
    pending = null;
    if (!p) return;
    try {
      const r = await run(p.kind, p.action, p.target, p.params, p.plan.token, typed);
      const first = r.failed[0];
      if (first) toast(t(reasonKey(first.reason), { detail: first.detail ?? '', user: '' }), { tone: 'error' });
      else {
        toast(t(p.done));
        if (p.action === 'share') made++; // an empty form
      }
    } catch (err) {
      toast(why(err), { tone: 'error' });
    }
    await load();
  }
  const join = (): Promise<void> => ask({ kind: 'samba', action: 'join', target: 'sambashare', params: {}, title: t('sh.s.join'), verb: t('sh.s.joinGo'), body: t('sh.s.joinBody'), done: 'sh.s.joined' });
  const open = (net: string): Promise<void> =>
    ask({ kind: 'firewall', action: 'rule-add', target: 'ufw', params: { action: 'allow', proto: 'tcp', port: '445', source: net }, title: t('sh.fw.title'), verb: t('sh.fw.go'), body: t('sh.fw.body', { net }), done: 'sh.fw.done' });

  async function setPassword(): Promise<void> {
    if (busy || !password || password !== again) return;
    busy = true;
    try {
      await api('/samba/password', { method: 'POST', body: JSON.stringify({ password }) });
      toast(t('sh.s.passwordSet'));
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      password = again = '';
      busy = false;
    }
    await load();
  }
</script>

{#snippet passwordForm()}
  <form onsubmit={(e) => { e.preventDefault(); void setPassword(); }}>
    <label>{t('sh.s.new')} <input type="password" autocomplete="new-password" maxlength="127" bind:value={password} /></label>
    <label>{t('sh.s.again')} <input type="password" autocomplete="new-password" maxlength="127" bind:value={again} /></label>
    {#if again && password !== again}<p class="crit" role="status">{t('sh.s.differ')}</p>{/if}
    <button type="submit" class="btn" disabled={busy || !password || password !== again}>{t('sh.s.set')}</button>
  </form>
{/snippet}

<header>
  <h1>{t('nav.shares')}</h1>
  <p>{t('sh.lead')}</p>
</header>
{#if failed}<p class="trouble" role="alert"><span aria-hidden="true">▲</span> {failed} <button type="button" class="btn small" onclick={load}>{t('sh.reload')}</button></p>{/if}
{#if !v}
  {#if !failed}<Skeleton label={t('sh.reading')} rows={6} />{/if}
{:else}
  {#if v.broker}<p class="trouble">{t(`sh.b.${v.broker}` as MessageKey)}</p>{/if}
  {#if step}
    <section class="card" aria-labelledby="sh-setup">
      <h2 id="sh-setup">{t('sh.setup')}</h2>
      <ol>
        {#each STEPS as s (s)}
          {@const past = STEPS.indexOf(s) < STEPS.indexOf(step)}
          <li aria-current={s === step ? 'step' : undefined}>
            <strong>{#if past}<span class="ok" aria-hidden="true">●</span> {/if}{t(`sh.s.${s}` as MessageKey)}</strong>{#if past}, <span class="muted">{t('sh.s.done')}</span>{/if}
            {#if s === step}
              <p>{t(`sh.s.${s}Body` as MessageKey)}</p>
              {#if s === 'install'}
                <p><code dir="ltr">sudo apt install samba smbclient</code></p>
                <a class="btn" href="#/packages?q=samba">{t('sh.s.installGo')}</a>
              {:else if s === 'join'}<button type="button" class="btn" disabled={busy} onclick={join}>{t('sh.s.joinGo')}</button>
              {:else if s === 'login'}<button type="button" class="btn" onclick={load}>{t('sh.reload')}</button>
              {:else}{@render passwordForm()}{/if}
            {/if}
          </li>
        {/each}
      </ol>
    </section>
  {/if}

  {#if v.installed}
    <section class="card" aria-labelledby="sh-state">
      <h2 id="sh-state">{t('sh.state')}</h2>
      <ul class="facts">
        <li class={v.running ? 'ok' : 'warn'}>{v.running ? '●' : '▲'} {t(v.running ? 'sh.running' : 'sh.stopped')}</li>
        {#if !v.conf}<li class="warn">▲ {t('sh.noConf')}</li>
        {:else}
          <li class={v.conf.smb1 ? 'crit' : 'ok'}>{v.conf.smb1 ? '▲' : '●'} {t(v.conf.smb1 ? 'sh.smb1' : 'sh.noSmb1', { v: v.conf.protocol })}</li>
          {#if v.conf.guests}<li class="warn">▲ {t('sh.guests')}</li>{/if}
          <li>○ {v.conf.interfaces.length ? t('sh.cards', { list: v.conf.interfaces.join(', ') }) : t('sh.allCards')}</li>
        {/if}
        {#if v.firewall.known || !v.broker}
          <li class={v.firewall.wide ? 'warn' : v.firewall.open ? 'ok' : ''}>
            {v.firewall.wide ? '▲' : v.firewall.open ? '●' : '○'}
            {!v.firewall.known ? t('sh.fw.none') : !v.firewall.on ? t('sh.fw.off') : v.firewall.wide ? t('sh.fw.wide') : v.firewall.from.length ? t('sh.fw.from', { list: v.firewall.from.join(', ') }) : t('sh.fw.closed')}
            <a href="#/network">{t('sh.fw.link')}</a>
          </li>
        {/if}
      </ul>
      {#if v.firewall.known && v.firewall.on && !v.firewall.open}
        {#each v.subnets as n (n)}<button type="button" class="btn" disabled={busy} onclick={() => open(n)}>{t('sh.fw.open', { net: n })}</button>{/each}
      {/if}
      {#if !step && !v.broker}<details><summary>{t('sh.s.change')}</summary>{@render passwordForm()}</details>{/if}
    </section>

    <h2>{t('sh.shared')}</h2>
    {#if v.shares.length === 0}<p class="muted">{t('sh.none')}</p>{/if}
    {#each [...users, ...confs] as s (`${s.from}:${s.name}`)}
      <ShareCard share={s} view={v} {launcher} onlauncher={loadLauncher}
        onstop={(x) => ask({ kind: 'samba', action: 'unshare', target: x.name, params: {}, title: t('sh.stopTitle', { name: x.name }), verb: t('sh.stop'), body: t('sh.stopBody'), done: 'sh.stopped2' })} />
    {/each}

    {#if !step && !v.broker}
      {#key made}
        <ShareForm view={v} onshare={(name, params) => ask({ kind: 'samba', action: 'share', target: name, params, title: t('sh.createTitle', { name }), verb: t('sh.create'), body: t('sh.createBody', { path: params.path ?? '' }), done: 'sh.created' })} />
      {/key}
    {/if}

    {#if !v.broker}
      <section class="card" aria-labelledby="sh-now">
        <h2 id="sh-now">{t('sh.now')}</h2>
        {#if v.missed.length}<p class="warn">▲ {t('sh.missed')}</p>{/if}
        {#if v.sessions.length === 0}<p class="muted">{t('sh.nobody')}</p>
        {:else}
          <ul>
            {#each v.sessions as s, i (i)}
              <li><bdi>{s.user}</bdi>, <bdi dir="ltr">{s.machine}</bdi>{#if s.shares.length}: {s.shares.join(', ')}{/if} <span class="muted">(<bdi dir="ltr">{s.dialect}</bdi>, {t(s.encrypted ? 'sh.encrypted' : 'sh.plain')})</span></li>
            {/each}
          </ul>
        {/if}
        {#if v.files.length}
          <details><summary>{t('sh.files', { n: v.files.length })}</summary>
            <ul>{#each v.files as f, i (i)}<li><code dir="ltr">{f.share}/{f.name}</code> <span class="muted">{t(f.write ? 'sh.m.full' : 'sh.m.read')}</span></li>{/each}</ul>
          </details>
        {/if}
      </section>
    {/if}
  {/if}
{/if}

<ConfirmDialog plan={pending?.plan ?? null} title={pending?.title ?? ''} verb={pending?.verb ?? ''} body={pending?.body ?? ''} onconfirm={(x) => void confirmed(x)} oncancel={() => (pending = null)} />

<style>
  header { margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  p, li, summary, label { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; max-width: 75ch; }
  header p { color: var(--text-muted); }
  ul, ol { margin: 2px 0; padding-inline-start: var(--space-4); }
  ol { padding-inline-start: var(--space-5, 24px); display: grid; gap: var(--space-2); }
  .facts { list-style: none; padding: 0; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); min-width: 0; }
  form { display: flex; flex-wrap: wrap; gap: var(--space-2) var(--space-3); align-items: end; }
  label { display: grid; gap: 2px; }
  input { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border-strong, var(--border)); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .crit { color: var(--crit); }
  .trouble { border-inline-start: 3px solid var(--warn); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; text-decoration: none; display: inline-block; margin-top: var(--space-1); }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
