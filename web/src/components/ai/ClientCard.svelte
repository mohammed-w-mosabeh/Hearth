<script lang="ts">
  import { failure } from '../../lib/errors';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import { change, revoke, test, type Client, type Tested, type View, type Wish } from '../../lib/mcp';
  import { toast } from '../../lib/toast.svelte';
  import ClientForm from './ClientForm.svelte';
  import Connect from './Connect.svelte';

  let { view, client, open, onview }: { view: View; client: Client; open: boolean; onview: (v: View) => void } = $props();

  let busy = $state(false);
  let editing = $state(false);
  let sure = $state(false);
  let tried = $state.raw<Tested | null>(null);

  const date = (ms: number): string => new Date(ms).toLocaleDateString(locale());
  const when = (ms: number): string => new Date(ms).toLocaleString(locale());

  async function act(run: () => Promise<void>): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await run();
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
  const save = (w: Wish): Promise<void> => act(async () => { onview(await change(client.id, w)); editing = false; });
  const drop = (): Promise<void> => act(async () => { onview(await revoke(client.id)); toast(t('ai.revoked', { name: client.name })); });
  const probe = (): Promise<void> => act(async () => { tried = await test(client.id); });
</script>

<article aria-label={client.name}>
  <h3><bdi>{client.name}</bdi></h3>
  {#if client.broken}<p class="crit"><span aria-hidden="true">▲</span> {t('ai.broken')} <code dir="ltr">{client.file}</code></p>{/if}
  <p class={client.goes === 'stays' ? 'ok' : 'warn'}><span aria-hidden="true">{client.goes === 'stays' ? '●' : '▲'}</span> {t(`ai.goes.${client.goes}` as MessageKey, { company: client.company ?? '' })}</p>
  <p>{t('ai.sees', { list: client.groups.map((g) => t(`ai.g.${g}` as MessageKey)).join(', ') })} {t(client.real ? 'ai.seesReal' : 'ai.seesHidden')}</p>
  <p class={client.expired ? 'crit' : 'muted'}>{#if client.expired}<span aria-hidden="true">▲</span> {/if}{t(client.expired ? 'ai.expired' : 'ai.until', { date: date(client.expires) })} {client.used ? t('ai.used', { date: when(client.used) }) : t('ai.never')}</p>

  <details {open}><summary>{t('ai.connect')}</summary><Connect {view} {client} /></details>

  <div class="row">
    <button type="button" class="btn" disabled={busy || !view.on || view.paused || client.expired} onclick={probe}>{t('ai.test')}</button>
    <button type="button" class="btn" disabled={busy} onclick={() => (editing = !editing)} aria-expanded={editing}>{t('ai.change')}</button>
    {#if sure}
      <span>{t('ai.revokeSure')}</span>
      <button type="button" class="btn crit" disabled={busy} onclick={drop}>{t('ai.revokeYes')}</button>
      <button type="button" class="btn" onclick={() => (sure = false)}>{t('ai.cancel')}</button>
    {:else}<button type="button" class="btn" disabled={busy} onclick={() => (sure = true)}>{t('ai.revoke')}</button>{/if}
  </div>
  <div role="status">
    {#if tried}
      <p class={tried.ok ? 'ok' : 'crit'}><span aria-hidden="true">{tried.ok ? '●' : '▲'}</span> {tried.ok ? t('ai.testOk', { n: tried.tools }) : t('ai.testBad', { why: tried.error ?? '' })}</p>
      {#if !tried.command}<p class="warn"><span aria-hidden="true">▲</span> {t('ai.noCommand')} <code dir="ltr">{view.command}</code></p>{/if}
    {/if}
  </div>
  {#if editing}<ClientForm {view} {client} {busy} onsave={save} oncancel={() => (editing = false)} />{/if}
</article>

<style>
  article { border-top: 1px solid var(--border); padding: var(--space-3) 0; min-width: 0; }
  h3 { font-size: 14px; margin: 0 0 var(--space-1); overflow-wrap: anywhere; }
  p, summary, span { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; max-width: 75ch; }
  details { margin: var(--space-2) 0; }
  .row { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; margin: var(--space-2) 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .crit { color: var(--crit); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.crit { color: var(--crit); border-color: var(--crit); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
