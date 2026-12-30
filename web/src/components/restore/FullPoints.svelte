<script lang="ts">
  import { onMount } from 'svelte';
  import { preview, reasonKey, run, type Plan } from '../../lib/actions';
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { cardDiffers, full, percent, type List, type Point } from '../../lib/full';
  import { t, type MessageKey } from '../../lib/i18n';
  import { toast } from '../../lib/toast.svelte';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import FullRollback from './FullRollback.svelte';
  import FullSetup from './FullSetup.svelte';

  // Whole copies of the system, beside the light points: the way back when
  // more broke than a few packages (docs/specs/plus.md C3 level 2).
  let { stamp }: { stamp: (ms: number) => string } = $props();

  let view = $state.raw<List | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let setup = $state(false);
  let rolling = $state.raw<{ id: string; time: number } | null>(null);
  let deleting = $state.raw<{ id: string; plan: Plan } | null>(null);
  let restarting = $state.raw<Plan | null>(null);

  const points = $derived(view?.points ?? []);
  const working = $derived(view?.work ?? null);

  async function load(): Promise<void> {
    try {
      view = await full();
      failed = '';
    } catch (err) {
      failed = failure(err, 'rp.error');
    }
  }
  onMount(() => void load());

  // A point takes minutes; the page may be left and opened again meanwhile.
  $effect(() => {
    if (!working && !busy) return;
    const timer = setInterval(() => void load(), 2000);
    return () => clearInterval(timer);
  });

  async function simple(name: string, target: string, token?: string): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      const r = await run('restore', name, target, {}, token);
      const bad = r.failed[0];
      if (bad) toast(bad.detail ?? t(reasonKey(bad.reason), { user: '', detail: '' }), { tone: 'error' });
      else if (name === 'full-create') toast(t('rf.made'));
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
    await load();
  }

  async function ask(kind: string, name: string, target: string): Promise<Plan | null> {
    try {
      return await preview(kind, name, target);
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
      return null;
    }
  }
  async function askDelete(id: string): Promise<void> {
    const plan = await ask('restore', 'full-delete', id);
    if (plan) deleting = { id, plan };
  }
  async function restart(): Promise<void> {
    const plan = restarting;
    restarting = null;
    if (!plan) return;
    try {
      await run('power', 'reboot', 'machine', {}, plan.token);
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }
  const health = (p: Point): { tone: string; text: string } => (!p.after ? { tone: '', text: '○ ' + t('rp.notLooked') } : p.after.health.ok ? { tone: 'ok', text: '● ' + t('rp.healthy') } : { tone: 'bad', text: '▲ ' + t('rf.broke') });
</script>

{#if view?.restoring && working?.kind !== 'restore'}
  {@const r = view.restoring}
  <section class="card warn" aria-labelledby="rf-cut">
    <h2 id="rf-cut">{t('rf.cutTitle')}</h2>
    <p>{t('rf.cutBody', { time: stamp(r.began) })}</p>
    <div class="row"><button type="button" class="btn primary" onclick={() => (rolling = { id: r.point, time: r.began })}>{t('rf.finish')}</button></div>
  </section>
{:else if view?.restart && view.restored}
  {@const r = view.restored}
  <section class="card warn" aria-labelledby="rf-restart">
    <h2 id="rf-restart">{t('rf.restartTitle')}</h2>
    <p>{t('rf.restartBody', { n: r.files })}</p>
    {#if r.failed?.length}
      <p class="bad">{t('rf.someFailed', { n: r.failed.length })}</p>
      <ul>{#each r.failed.slice(0, 20) as f (f)}<li><bdi dir="ltr">/{f}</bdi></li>{/each}</ul>
    {/if}
    <div class="row"><button type="button" class="btn primary" onclick={async () => (restarting = await ask('power', 'reboot', 'machine'))}>{t('rf.restart')}</button></div>
  </section>
{/if}

<section class="card" aria-labelledby="rf-title">
  <h2 id="rf-title">{t('rf.title')}</h2>
  <p class="muted">{t('rf.intro')}</p>
  {#if failed}<p class="bad" role="alert">{failed}</p>
  {:else if view}
    {@const v = view}
    {@const old = cardDiffers(v)}
    {#if old.length > 0}<p class="warn">{t('rf.cardOld', { what: old.map((k) => t(`rf.cardWas.${k}` as MessageKey)).join(', ') })} <a href="#/restore?q=card">{t('rf.cardOpen')}</a></p>{/if}
    {#if working}
      <p role="status">{t(working.kind === 'restore' ? 'rf.restoring' : 'rf.making', { n: percent(working) })}</p>
      <progress max="100" value={percent(working)} aria-label={t('rf.title')}></progress>
    {/if}
    {#if points.length > 0}
      <ul class="points">
        {#each points as p (p.id)}
          {@const h = health(p)}
          <li>
            <div class="row">
              <strong>{stamp(p.time)}</strong>
              <span>{#if p.adopted}{t('rf.adopted')} <bdi>{p.note ?? ''}</bdi>{:else}{t(`rp.trigger.${p.trigger}` as MessageKey)}{/if}</span>
              <span class="chip">{t(p.provider === 'snapper' ? 'rf.snapshot' : 'rf.copy')}</span>
              {#if p.pinned}<span class="chip">{t('rp.pinned')}</span>{/if}
              {#if p.kept}<span class="chip">{t('rp.kept')}</span>{/if}
              <span class={h.tone}>{h.text}</span>
            </div>
            <p class="muted">{t('rf.sums', { n: p.packages, kernel: p.kernel || '?' })}{#if p.written > 0}
              {t('rf.size', { all: bytes(p.bytes), own: bytes(p.written) })}{/if}</p>
            <div class="row">
              <button type="button" class="btn" disabled={busy || !!working} onclick={() => (rolling = p)}>{t('rp.rollBack')}</button>
              {#if !p.adopted}
                <button type="button" class="btn" disabled={busy || !!working} onclick={() => simple(p.pinned ? 'full-unpin' : 'full-pin', p.id)}>{t(p.pinned ? 'rp.unpin' : 'rp.pin')}</button>
                {#if !p.pinned && !p.kept}<button type="button" class="btn" disabled={busy || !!working} onclick={() => askDelete(p.id)}>{t('rp.delete')}</button>{/if}
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else}<p>{t(v.settings.on ? 'rf.none' : 'rf.off')}</p>{/if}
    <div class="row">
      {#if v.settings.on}<button type="button" class="btn primary" disabled={busy || !!working} onclick={() => simple('full-create', 'full')}>{t('rf.make')}</button>{/if}
      <button type="button" class="btn" class:primary={!v.settings.on} disabled={busy || !!working} onclick={() => (setup = true)}>{t(v.settings.on ? 'rf.change' : 'rf.setup')}</button>
      {#if v.settings.on}<a href="#/restore?q=card">{t('rf.toCard')}</a>{/if}
    </div>
    {#if v.settings.on && !v.menu}<p class="bad">{t('rf.noMenu')}</p>{/if}
  {/if}
</section>

{#if setup}<FullSetup onclose={() => (setup = false)} ondone={() => void load()} />{/if}
{#if rolling}{#key rolling.id}<FullRollback id={rolling.id} when={stamp(rolling.time)} onclose={() => (rolling = null)} ondone={() => void load()} />{/key}{/if}
<ConfirmDialog plan={deleting?.plan ?? null} title={t('rf.deleteTitle')} verb={t('rp.delete')} body={t('rf.deleteBody')}
  onconfirm={() => { const d = deleting; deleting = null; if (d) void simple('full-delete', d.id, d.plan.token); }} oncancel={() => (deleting = null)} />
<ConfirmDialog plan={restarting} title={t('rf.restart')} verb={t('rf.restart')} body={t('rf.restartAsk')} onconfirm={() => void restart()} oncancel={() => (restarting = null)} />

<style>
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
    align-items: center;
    font-size: 13px;
  }
  h2 {
    font-size: 15px;
    margin: 0 0 var(--space-1);
  }
  p,
  ul {
    margin: 2px 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-bottom: var(--space-3);
    min-width: 0;
  }
  .warn {
    border-inline-start: 3px solid var(--crit);
  }
  .points {
    list-style: none;
    padding: 0;
  }
  .points > li {
    padding: var(--space-2) 0;
    border-bottom: 1px solid var(--border);
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
  }
  .ok {
    color: var(--ok);
  }
  .bad {
    color: var(--crit);
  }
  .chip {
    font-size: 11px;
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 var(--space-2);
  }
  a {
    color: var(--accent);
  }
  progress {
    width: 100%;
    accent-color: var(--accent);
  }
  .btn {
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: 2px var(--space-2);
    cursor: pointer;
  }
  .btn.primary {
    border-color: var(--accent);
    color: var(--accent);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
