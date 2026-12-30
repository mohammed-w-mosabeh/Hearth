<script lang="ts">
  import Lazy from '../components/Lazy.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import FullPoints from '../components/restore/FullPoints.svelte';
  import PointDetail from '../components/restore/PointDetail.svelte';
  import RescueCard from '../components/restore/RescueCard.svelte';
  import RollbackDialog from '../components/restore/RollbackDialog.svelte';
  import TroubleList from '../components/restore/TroubleList.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import { preview, reasonKey, run, type Plan } from '../lib/actions';
  import { api, ApiError } from '../lib/api';
  import { failure } from '../lib/errors';
  import { bytes } from '../lib/format';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import { list, make, names, type Attention, type Brief, type Download, type List, type Made } from '../lib/restore';
  import { router } from '../lib/router.svelte';
  import { toast } from '../lib/toast.svelte';

  // Restore points (docs/specs/plus.md C3): what each one holds, how the
  // system was after the update, and the way back. Nothing goes back by itself.
  let view = $state.raw<List | null>(null);
  let trouble = $state.raw<Attention>({ trouble: [] });
  let failed = $state('');
  let refused = $state(false);
  let busy = $state(false);
  let need = $state.raw<Made | null>(null);
  let open = $state('');
  let rolling = $state.raw<Brief | null>(null);
  let deleting = $state.raw<{ id: string; plan: Plan } | null>(null);
  let keep = $state(20);

  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const broken = $derived(view?.points.find((p) => p.id === trouble.point) ?? null);

  async function load(): Promise<void> {
    try {
      view = await list();
      keep = view.settings.keep;
      failed = '';
      refused = false;
      trouble = await api<Attention>('/restore/attention').catch(() => ({ trouble: [] }));
    } catch (err) {
      refused = err instanceof ApiError && (err.status === 403 || err.status === 503);
      failed = failure(err, 'rp.error');
    }
  }

  $effect(() => {
    open = router.q; // from Home and from the update dialog
    void load();
  });

  // While an update is being looked at, the answer is worth waiting for.
  $effect(() => {
    if (!view?.open) return;
    const timer = setInterval(() => void load(), 5000);
    return () => clearInterval(timer);
  });

  async function act(what: () => Promise<unknown>): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await what();
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
    await load();
  }

  const create = (d: Download): Promise<void> =>
    act(async () => {
      need = null;
      const m = await make(d);
      if (m.need) need = m;
      else toast(t('rp.made'));
    });

  const simple = (name: string, target: string, params: Record<string, string> = {}, token?: string): Promise<void> =>
    act(async () => {
      const r = await run('restore', name, target, params, token);
      const bad = r.failed[0];
      if (bad) toast(bad.detail ?? t(reasonKey(bad.reason), { user: '', detail: '' }), { tone: 'error' });
    });

  async function askDelete(id: string): Promise<void> {
    try {
      deleting = { id, plan: await preview('restore', 'delete', id) };
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }

  function doDelete(): void {
    const d = deleting;
    deleting = null;
    if (d) void simple('delete', d.id, {}, d.plan.token);
  }

  const healthOf = (p: Brief): { mark: string; tone: string; text: string } => {
    if (!p.after) return { mark: '○', tone: '', text: t(view?.open && view.points[0]?.id === p.id ? 'rp.looking' : 'rp.notLooked') };
    const l = p.after.health.trouble ?? [];
    return p.after.health.ok ? { mark: '●', tone: 'ok', text: t('rp.healthy') } : { mark: '▲', tone: 'bad', text: t('rp.stopped', { n: Math.max(names(l).length, 1) }) };
  };
</script>

{#if router.q === 'card'}
  <RescueCard {stamp} />
{:else}
<header>
  <div>
    <h1>{t('rp.title')}</h1>
    <p>{t('rp.intro')}</p>
  </div>
  <button type="button" class="btn primary" disabled={busy || !view} onclick={() => create('ask')}>{t(busy ? 'rp.working' : 'rp.make')}</button>
</header>

<Lazy part="recovery" props={{ here: 'restore', seen: view }} />

{#if need?.need}
  <div class="card" role="alert">
    <p>{t(need.metered ? 'rp.needMetered' : 'rp.need', { n: need.need.packages, size: bytes(need.need.bytes) })}</p>
    <div class="row">
      <button type="button" class="btn" onclick={() => create('yes')}>{t('rp.fetch')}</button>
      <button type="button" class="btn" onclick={() => create('no')}>{t('rp.pack')}</button>
    </div>
  </div>
{/if}

{#if broken}
  {@const b = broken}
  <section class="card warn" aria-labelledby="rp-broken">
    <h2 id="rp-broken">{t('rp.brokenTitle', { n: Math.max(names(trouble.trouble).length, 1) })}</h2>
    <p>{t('rp.brokenBody', { time: stamp(b.after?.time ?? b.time) })}</p>
    <TroubleList trouble={trouble.trouble} />
    <div class="row"><button type="button" class="btn primary" onclick={() => (rolling = b)}>{t('rp.rollBack')}</button></div>
  </section>
{/if}

{#if failed}
  <EmptyState body={refused ? t('rp.needsGroup') : failed} />
{:else if !view}
  <Skeleton label={t('rp.loading')} />
{:else}
  {@const v = view}
  <section class="card" aria-labelledby="rp-list">
    <h2 id="rp-list">{t('rp.list', { n: v.points.length })}</h2>
    {#if v.points[0]}<p>{t('rp.can', { time: stamp(v.points[0].time) })}</p>{/if}
    {#if v.points.length === 0}
      <p>{t('rp.none')}</p>
    {:else}
      <ul class="points">
        {#each v.points as p (p.id)}
          {@const h = healthOf(p)}
          <li>
            <div class="row">
              <strong>{stamp(p.time)}</strong>
              <span>{t(`rp.trigger.${p.trigger}` as MessageKey)}</span>
              {#if p.pinned}<span class="chip">{t('rp.pinned')}</span>{/if}
              {#if p.kept}<span class="chip">{t('rp.kept')}</span>{/if}
              <span class={h.tone}><span aria-hidden="true">{h.mark}</span> {h.text}</span>
            </div>
            <p class="muted">
              {t('rp.sums', { n: p.changed, saved: p.saved, size: bytes(p.size) })}
              {#if p.not > 0}<span class="bad">{t('rp.notSaved', { n: p.not })}</span>{/if}
              {#if p.names.length > 0}<br /><bdi dir="ltr">{p.names.map((n) => n.name).join(', ')}{p.changed > p.names.length ? ' …' : ''}</bdi>{/if}
            </p>
            <div class="row">
              <button type="button" class="btn small" disabled={busy} onclick={() => (rolling = p)}>{t('rp.rollBack')}</button>
              <button type="button" class="btn small" aria-expanded={open === p.id} onclick={() => (open = open === p.id ? '' : p.id)}>{t('rp.show')}</button>
              <button type="button" class="btn small" disabled={busy} onclick={() => simple(p.pinned ? 'unpin' : 'pin', p.id)}>{t(p.pinned ? 'rp.unpin' : 'rp.pin')}</button>
              {#if !p.pinned && !p.kept}<button type="button" class="btn small" disabled={busy} onclick={() => askDelete(p.id)}>{t('rp.delete')}</button>{/if}
            </div>
            {#if open === p.id}
              {#if p.after && !p.after.health.ok && p.id !== trouble.point}<TroubleList trouble={p.after.health.trouble ?? []} />{/if}
              <PointDetail id={p.id} />
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    <p class="muted">{t('rp.where', { used: bytes(v.used), free: bytes(v.free) })}</p>
  </section>

  <FullPoints {stamp} />

  <section class="card" aria-labelledby="rp-set">
    <h2 id="rp-set">{t('rp.settings')}</h2>
    <label class="check"><input type="checkbox" checked={v.settings.hook} disabled={busy} onchange={(e) => { const on = e.currentTarget.checked; e.currentTarget.checked = v.settings.hook; void simple('setup', 'light', { hook: String(on), keep: String(v.settings.keep) }); }} /> {t('rp.hook')}</label>
    <p class="muted">{t('rp.hookBody')}</p>
    <form class="row" onsubmit={(e) => { e.preventDefault(); void simple('setup', 'light', { hook: String(v.settings.hook), keep: String(keep) }); }}>
      <label for="rp-keep">{t('rp.keep')}</label>
      <input id="rp-keep" type="number" min="3" max="100" required bind:value={keep} />
      <button type="submit" class="btn small" disabled={busy || keep === v.settings.keep}>{t('rp.save')}</button>
    </form>
    <p class="muted">{t('rp.keepBody')}</p>
  </section>
{/if}

{#if rolling}{#key rolling.id}<RollbackDialog id={rolling.id} when={stamp(rolling.time)} onclose={() => (rolling = null)} ondone={() => void load()} />{/key}{/if}
<ConfirmDialog plan={deleting?.plan ?? null} title={t('rp.deleteTitle')} verb={t('rp.delete')} body={t('rp.deleteBody')} onconfirm={doDelete} oncancel={() => (deleting = null)} />
{/if}

<style>
  header,
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-3);
    align-items: center;
  }
  header {
    justify-content: space-between;
    align-items: flex-start;
    margin-bottom: var(--space-3);
  }
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 15px;
    margin: 0 0 var(--space-1);
  }
  p {
    margin: 2px 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  header p {
    color: var(--text-muted);
    max-width: 75ch;
  }
  .row {
    font-size: 13px;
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
    margin: var(--space-1) 0;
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
  .check {
    font-size: 13px;
  }
  input[type='number'] {
    font: inherit;
    font-size: 13px;
    width: 6em;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  .btn {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
  .btn.small {
    font-size: 12px;
    padding: 2px var(--space-2);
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
