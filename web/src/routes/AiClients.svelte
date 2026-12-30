<script lang="ts">
  import CallList from '../components/ai/CallList.svelte';
  import ClientCard from '../components/ai/ClientCard.svelte';
  import ClientForm from '../components/ai/ClientForm.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import { failure } from '../lib/errors';
  import { t, type MessageKey } from '../lib/i18n';
  import { add, freeId, setSwitch, view as fetchView, type View, type Wish } from '../lib/mcp';
  import { toast } from '../lib/toast.svelte';

  // AI clients that may read what Hearth shows (docs/specs/plus.md C7,
  // SECURITY S36). Off until the user switches it on.
  let v = $state.raw<View | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let fresh = $state(''); // the client just added: how to connect it is open
  let adding = $state(false);

  async function load(): Promise<void> {
    try {
      v = await fetchView();
      failed = '';
    } catch (err) {
      failed = failure(err, 'ai.failed');
    }
  }
  $effect(() => void load());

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
  const turn = (on: boolean, paused: boolean): Promise<void> => act(async () => { v = await setSwitch(on, paused); });
  const create = (w: Wish): Promise<void> =>
    act(async () => {
      const id = freeId(w.kind, v?.clients ?? []);
      v = await add(id, w);
      fresh = id;
      adding = false;
    });
</script>

<header>
  <h1>{t('nav.ai')}</h1>
  <p>{t('ai.lead')}</p>
</header>
{#if failed}<p class="trouble" role="alert"><span aria-hidden="true">▲</span> {failed} <button type="button" class="btn" onclick={load}>{t('ai.reload')}</button></p>{/if}
{#if !v}
  {#if !failed}<Skeleton label={t('ai.reading')} rows={5} />{/if}
{:else}
  <section class="card" aria-labelledby="ai-switch">
    <h2 id="ai-switch">{t('ai.switch')}</h2>
    <p role="status" class={v.on ? (v.paused ? 'warn' : 'ok') : ''}><span aria-hidden="true">{v.on ? (v.paused ? '▲' : '●') : '○'}</span> {t(v.on ? (v.paused ? 'ai.paused' : 'ai.on') : 'ai.off')}</p>
    {#if !v.on}<button type="button" class="btn main" disabled={busy} onclick={() => turn(true, false)}>{t('ai.turnOn')}</button>
    {:else}
      <button type="button" class="btn main" disabled={busy} onclick={() => turn(true, !v?.paused)}>{t(v.paused ? 'ai.resume' : 'ai.pause')}</button>
      <button type="button" class="btn" disabled={busy} onclick={() => turn(false, false)}>{t('ai.turnOff')}</button>
    {/if}
    <ul>
      <li>{t('ai.rule.read')}</li>
      <li>{t('ai.rule.secret')}</li>
      <li>{t('ai.rule.injection')}</li>
      <li>{t('ai.rule.approve')}</li>
    </ul>
  </section>

  <section class="card" aria-labelledby="ai-clients">
    <h2 id="ai-clients">{t('ai.clients')}</h2>
    {#if v.clients.length === 0}<p class="muted">{t('ai.none')}</p>{/if}
    {#each v.clients as c (c.id)}<ClientCard view={v} client={c} open={c.id === fresh} onview={(x) => (v = x)} />{/each}
    {#if adding || v.clients.length === 0}
      <h3>{t('ai.addTitle')}</h3>
      <ClientForm view={v} {busy} onsave={create} oncancel={v.clients.length ? () => (adding = false) : undefined} />
    {:else}<button type="button" class="btn" onclick={() => (adding = true)}>{t('ai.addTitle')}</button>{/if}
    <details><summary>{t('ai.web')}</summary><p>{t('ai.webBody')}</p></details>
  </section>

  <section class="card" aria-labelledby="ai-calls">
    <h2 id="ai-calls">{t('ai.calls')}</h2>
    <p class="muted">{t('ai.callsBody')}</p>
    <CallList view={v} />
  </section>

  <section class="card" aria-labelledby="ai-tools">
    <h2 id="ai-tools">{t('ai.tools')}</h2>
    <dl>
      {#each v.groups as g (g)}
        <dt>{t(`ai.g.${g}` as MessageKey)}</dt>
        <dd>{#each v.tools.filter((x) => x.group === g) as x, i (x.name)}{i ? ', ' : ''}<code dir="ltr">{x.name}</code>{/each}</dd>
      {/each}
    </dl>
  </section>
{/if}

<style>
  header { margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  h3 { font-size: 14px; margin: var(--space-2) 0; }
  p, li, summary, dt, dd { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; max-width: 75ch; }
  header p { color: var(--text-muted); }
  ul { margin: var(--space-2) 0 0; padding-inline-start: var(--space-4); max-width: 75ch; }
  dl { display: grid; grid-template-columns: minmax(0, max-content) minmax(0, 1fr); gap: 2px var(--space-3); margin: 0; }
  dt { font-weight: 600; }
  dd { margin: 0; }
  details { margin-top: var(--space-3); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); min-width: 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .trouble { border-inline-start: 3px solid var(--warn); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; margin-top: var(--space-1); }
  .btn.main { border-color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
