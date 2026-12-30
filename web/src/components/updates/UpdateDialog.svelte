<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { preview, reasonKey, run, type Blocked, type Item, type Plan } from '../../lib/actions';
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { before, full, percent } from '../../lib/full';
  import { t, type MessageKey } from '../../lib/i18n';
  import { health, make, names, point, type After, type Change, type Download, type Made } from '../../lib/restore';
  import { target, wantsRefresh, type Update, type View } from '../../lib/updates';

  // One update from beginning to end: fetch the lists, work out what changes,
  // show it, and once the user says so make a restore point, download, install
  // and look at what still runs. Only the installation asks for the password.
  let { view, one, onclose, ondone }: { view: View; one: { name: string; arch: string } | null; onclose: () => void; ondone: () => void } = $props();

  const STEPS = ['refresh', 'plan', 'point', 'download', 'install', 'health'] as const;
  type Step = (typeof STEPS)[number];
  const SHOW = 12;

  let dialog: HTMLDialogElement;
  let at = $state<Step>('refresh');
  let busy = $state(true);
  let skipped = $state(false); // the lists were not fetched
  let plan = $state.raw<Plan | null>(null);
  let failed = $state('');
  let done = $state(false);
  let typed = $state('');
  let all = $state(false);
  let wants = $state(true); // a restore point
  let made = $state.raw<Made | null>(null);
  let unsaved = $state.raw<Change[] | null>(null);
  let pointFailed = $state(false);
  let after = $state.raw<After | null>(null);
  let looked = $state(false);
  let whole = $state(-1); // how far the full point is, in percent
  let ticking: ReturnType<typeof setInterval> | undefined;

  const what = $derived(one ? target(one) : 'all');
  const op = $derived(one ? 'update' : 'update-all');
  const known = $derived(new Map(view.updates.map((u) => [`${u.name}:${u.arch}`, u])));
  const removed = $derived(plan?.items.filter((i) => /^(removing|obsoleting) /.test(i.detail ?? '')) ?? []);
  const added = $derived(plan?.items.filter((i) => /^installing /.test(i.detail ?? '')) ?? []);
  const rest = $derived(plan?.items.filter((i) => !removed.includes(i) && !added.includes(i)) ?? []);
  const chosen = $derived(rest.map((i) => known.get(i.id)).filter((u): u is Update => u !== undefined));
  const facts = $derived.by(() => {
    const out: string[] = [];
    const size = chosen.reduce((n, u) => n + Math.max(u.size, 0), 0);
    const services = [...new Set(chosen.flatMap((u) => u.services))];
    const major = chosen.filter((u) => u.major).map((u) => u.name);
    if (size > 0) out.push(t('upd.factSize', { size: bytes(size) }));
    if (chosen.some((u) => u.security)) out.push(t('upd.factSecurity', { n: chosen.filter((u) => u.security).length }));
    if (services.length > 0) out.push(t('upd.factServices', { names: services.slice(0, 8).join(', ') + (services.length > 8 ? ' …' : '') }));
    if (major.length > 0) out.push(t('upd.factMajor', { names: major.slice(0, 8).join(', ') + (major.length > 8 ? ' …' : '') }));
    if (chosen.some((u) => u.reboot)) out.push(t('upd.factReboot'));
    return out;
  });
  const ready = $derived(plan !== null && plan.items.length > 0 && !busy && !done && at !== 'point' && (!plan.confirm || typed === plan.confirm));

  async function simulate(): Promise<void> {
    at = 'plan';
    busy = true;
    plan = null;
    typed = '';
    try {
      const p = await preview('package', op, what);
      if (p.items.length === 0 && p.blocked[0]) failed = t('upd.refused', { name: p.blocked[0].name, why: t(reasonKey(p.blocked[0].reason), { user: '', detail: '' }) });
      plan = p;
    } catch (err) {
      failed = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  async function begin(): Promise<void> {
    if (wantsRefresh(view, Date.now())) {
      try {
        const r = await run('updates', 'refresh', 'all');
        skipped = r.done === 0;
      } catch {
        skipped = true; // an old list still gives a right plan
      }
    } else skipped = view.metered;
    await simulate();
  }

  // Once: a page that reloads its data underneath must not start it over.
  onMount(() => {
    dialog.showModal();
    void begin();
  });

  const why = (b: Blocked): string => b.detail ?? t(reasonKey(b.reason), { user: '', detail: '' });
  const same = (p: Plan): string => p.items.map((i) => `${i.id} ${i.detail ?? ''}`).sort().join('\n');

  async function go(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!ready || !plan) return;
    if (!wants || (made?.id && !failed)) return install();
    await makePoint('ask');
  }

  /** The versions that go are saved first. What cannot be saved is named, and
   *  then it is the user who goes on. */
  async function makePoint(how: Download): Promise<void> {
    at = 'point';
    busy = true;
    failed = '';
    pointFailed = false;
    made = null;
    try {
      const m = await make(how, op, what);
      made = m;
      if (!m.id) return; // a question
      if (m.not > 0) {
        unsaved = (await point(m.id)).changes.filter((c) => c.old && !c.file);
        return;
      }
      await makeFull(m.id);
    } catch (err) {
      pointFailed = true;
      failed = `${t(made?.id ? 'upd.fullFailed' : 'upd.pointFailed')} ${failure(err, 'action.failed')}`;
      return;
    } finally {
      busy = false;
    }
    await install();
  }

  /** Deep updates get a full point as well, where the user turned that on. */
  async function makeFull(light: string): Promise<void> {
    ticking = setInterval(() => void full().then((l) => (whole = l.work ? percent(l.work) : whole)).catch(() => undefined), 2000);
    try {
      await before(op, what, light);
    } finally {
      clearInterval(ticking);
      whole = -1;
    }
  }
  onDestroy(() => clearInterval(ticking));

  async function goOn(): Promise<void> {
    busy = true;
    unsaved = null;
    try {
      await makeFull(made?.id ?? '');
    } catch (err) {
      pointFailed = true;
      failed = `${t('upd.fullFailed')} ${failure(err, 'action.failed')}`;
      return;
    } finally {
      busy = false;
    }
    await install();
  }

  async function look(): Promise<void> {
    if (!made?.id) return;
    at = 'health';
    busy = true;
    after = await health(made.id);
    looked = true;
    busy = false;
  }

  async function install(): Promise<void> {
    if (!plan) return;
    busy = true;
    failed = '';
    unsaved = null;
    try {
      at = 'download';
      const got = await run('package', 'download', what);
      if (got.failed[0]) {
        failed = `${t('upd.downloadFailed')} ${why(got.failed[0])}`;
        return;
      }
      // The preview's permission may have run out during a long download. It is
      // renewed only when the same changes come out.
      const fresh = await preview('package', op, what);
      if (same(fresh) !== same(plan)) {
        plan = fresh;
        at = 'plan';
        failed = t('upd.changed');
        return;
      }
      at = 'install';
      const r = await run('package', op, what, {}, fresh.token, typed);
      if (r.failed[0]) failed = `${t('upd.installFailed')} ${why(r.failed[0])}`;
      done = r.done > 0;
    } catch (err) {
      failed = failure(err, 'action.failed');
    } finally {
      busy = false;
      if (at === 'install') ondone();
    }
    if (done) await look();
  }

  const change = (i: Item): string => {
    const u = known.get(i.id);
    const next = (i.detail ?? '').replace(/^\S+ /, '');
    return u ? `${u.old} → ${next}` : next;
  };
  const mark = (s: Step): MessageKey | null => {
    const now = STEPS.indexOf(at);
    const n = STEPS.indexOf(s);
    if (s === 'refresh' && skipped && now > 0) return 'upd.stepSkipped';
    if (s === 'point' && now > n && !made?.id) return 'upd.stepSkipped';
    if (n < now || (done && n === now && !(s === 'health' && busy)) || (s === 'plan' && at === 'plan' && plan)) return 'upd.stepDone';
    if (n === now) return busy ? 'upd.stepNow' : failed ? 'upd.stepFailed' : null;
    return null;
  };
</script>

{#snippet list(title: string, items: Item[], warn = false)}
  {#if items.length > 0}
    <h3 class:warn>{title}</h3>
    <ul>
      {#each all ? items : items.slice(0, SHOW) as i (i.id)}<li><bdi dir="ltr"><strong>{i.name}</strong> {change(i)}</bdi></li>{/each}
    </ul>
    {#if !all && items.length > SHOW}<button type="button" class="btn small" onclick={() => (all = true)}>{t('upd.showAll', { n: items.length })}</button>{/if}
  {/if}
{/snippet}

<dialog bind:this={dialog} aria-labelledby="upd-dialog" {onclose} oncancel={(e) => busy && at === 'install' && e.preventDefault()}>
  <form method="dialog" onsubmit={go}>
    <h2 id="upd-dialog">{one ? t('upd.updateOne', { name: one.name }) : t('upd.updateAll')}</h2>
    <ol class="steps">
      {#each STEPS as s (s)}
        {@const k = mark(s)}
        <li aria-current={at === s && !done ? 'step' : undefined}>{t(`upd.step.${s}` as MessageKey)}{#if k}<span class="muted">{t(k)}</span>{/if}</li>
      {/each}
    </ol>
    {#if failed}<p class="error" role="alert">{failed}</p>{/if}
    {#if whole >= 0}<p role="status">{t('upd.full', { n: whole })}</p>{/if}
    {#if done}
      <p role="status">{t('upd.updated')}</p>
      {#if after?.health.ok}<p role="status">{t('upd.healthy')}</p>
      {:else if after}
        {@const broken = names(after.health.trouble ?? [])}
        <div class="broken" role="alert">
          <p>{broken.length > 0 ? t('upd.broken', { n: broken.length }) : t('upd.brokenOther')}</p>
          {#if broken.length > 0}<ul>{#each broken as u (u)}<li><bdi dir="ltr">{u}</bdi></li>{/each}</ul>{/if}
          <a href={`#/restore?q=${encodeURIComponent(made?.id ?? '')}`} onclick={() => dialog.close()}>{t('upd.seeBack')}</a>
        </div>
      {:else if looked}<p class="muted">{t('upd.healthNone')}</p>{/if}
    {:else if at === 'point' && !busy && made?.need}
      <p role="alert">{made.metered ? `${t('upd.pointMetered')} ` : ''}{t('upd.pointNeed', { n: made.need.packages, size: bytes(made.need.bytes) })}</p>
      <div class="row start">
        <button type="button" class="btn" onclick={() => makePoint('yes')}>{t('upd.pointFetch')}</button>
        <button type="button" class="btn" onclick={() => makePoint('no')}>{t('upd.pointPack')}</button>
      </div>
    {:else if at === 'point' && !busy && unsaved}
      <p role="alert">{t('upd.pointNot', { n: unsaved.length })}</p>
      <ul>{#each unsaved.slice(0, SHOW) as c (`${c.name}:${c.arch}`)}<li><bdi dir="ltr">{c.name} {c.old}</bdi></li>{/each}</ul>
      <div class="row start"><button type="button" class="btn" onclick={goOn}>{t('upd.goOn')}</button></div>
    {:else if pointFailed && !busy}
      <div class="row start"><button type="button" class="btn" onclick={install}>{t('upd.pointWithout')}</button></div>
    {:else if plan && plan.items.length > 0}
      {#if facts.length > 0}<ul class="facts">{#each facts as f (f)}<li>{f}</li>{/each}</ul>{/if}
      {@render list(t('upd.willRemove', { n: removed.length }), removed, true)}
      {@render list(t('upd.willAdd', { n: added.length }), added)}
      {@render list(t('upd.willUpdate', { n: rest.length }), rest)}
      {#if plan.confirm}
        <label>{t('confirm.type', { name: plan.confirm })} <input type="text" bind:value={typed} autocomplete="off" spellcheck="false" /></label>
      {/if}
      <label class="check"><input type="checkbox" bind:checked={wants} disabled={busy} /> {t('upd.point')}</label>
      <p class="muted">{t('upd.password')}</p>
    {/if}
    <div class="row">
      <button type="button" class="btn" disabled={busy && at === 'install'} onclick={() => dialog.close()}>{t(done ? 'upd.close' : 'upd.cancel')}</button>
      {#if !done}
        {#if failed && !busy}<button type="button" class="btn" onclick={() => ((failed = ''), (pointFailed = false), void simulate())}>{t('upd.tryAgain')}</button>{/if}
        <button type="submit" class="btn primary" disabled={!ready}>{t('upd.go')}</button>
      {/if}
    </div>
  </form>
</dialog>

<style>
  dialog {
    width: min(720px, calc(100vw - 32px));
    max-height: calc(100vh - 64px);
    overflow: auto;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-4);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  h2 {
    font-size: 17px;
    margin: 0 0 var(--space-3);
  }
  h3 {
    font-size: 13px;
    margin: var(--space-3) 0 var(--space-1);
  }
  h3.warn,
  .error {
    color: var(--crit);
  }
  .error {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .steps {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-4);
    list-style-position: inside;
    margin: 0 0 var(--space-3);
    padding: 0;
    font-size: 13px;
  }
  .steps [aria-current] {
    font-weight: 600;
  }
  .steps .muted {
    margin-inline-start: var(--space-1);
  }
  ul {
    margin: 0;
    padding-inline-start: var(--space-4);
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
    font-weight: 400;
  }
  label {
    display: block;
    margin-top: var(--space-3);
    font-size: 13px;
  }
  input {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    justify-content: flex-end;
    margin-top: var(--space-3);
  }
  .row.start {
    justify-content: flex-start;
  }
  .broken {
    border-inline-start: 3px solid var(--crit);
    padding-inline-start: var(--space-3);
    font-size: 13px;
  }
  a {
    color: var(--accent);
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
    margin-top: var(--space-1);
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
