<script lang="ts">
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import NewsPanel from '../components/updates/NewsPanel.svelte';
  import ReasonRow from '../components/updates/ReasonRow.svelte';
  import { findingText, problemText, stamp } from '../components/updates/text';
  import UpdateDialog from '../components/updates/UpdateDialog.svelte';
  import { preview, reasonKey, run, type Plan } from '../lib/actions';
  import { ApiError } from '../lib/api';
  import { failure } from '../lib/errors';
  import { bytes } from '../lib/format';
  import { t, type MessageKey } from '../lib/i18n';
  import { toast } from '../lib/toast.svelte';
  import { cached, check, groups, look, place, target, type Reason, type View } from '../lib/updates';

  // Why a package is not at its newest version, and what an update brings
  // (docs/specs/plus.md C2). Everything shown comes from apt's own answers.
  const SHOW = 10; // packages of one reason shown before "show all"

  let view = $state.raw<View | null>(null);
  let failed = $state('');
  let busy = $state<'' | 'look' | 'refresh' | 'check' | 'one'>('');
  let counted = $state<'' | 'refresh' | 'check'>(''); // refused, because the network counts its data
  let search = $state('');
  let off = $state(false);
  let open = $state.raw<string[]>([]);
  let updating = $state.raw<{ one: { name: string; arch: string } | null } | null>(null);
  let repair = $state.raw<Plan | null>(null);

  async function again(force: boolean): Promise<void> {
    if (busy) return;
    busy = 'look';
    try {
      view = await look(force);
      failed = '';
    } catch (err) {
      failed = failure(err instanceof ApiError && err.status === 503 ? null : err, 'upd.error'); // in the page's language
    } finally {
      busy = '';
    }
  }

  $effect(() => {
    void cached()
      .then((v) => void (view = v.ready ? v : null))
      .catch(() => undefined) // the look below says what is wrong
      .then(() => again(false));
  });

  async function refresh(anyway = false): Promise<void> {
    if (busy) return;
    busy = 'refresh';
    counted = '';
    try {
      const r = await run('updates', 'refresh', 'all', anyway ? { anyway: 'true' } : {});
      toast(t(r.done > 0 ? 'upd.refreshed' : 'upd.refreshPart'), r.done > 0 ? {} : { tone: 'error' });
      view = await cached();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && !anyway) counted = 'refresh';
      else toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = '';
    }
  }

  async function ask(anyway = false): Promise<void> {
    if (busy) return;
    busy = 'check';
    counted = '';
    try {
      view = await check(off, anyway);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && !anyway) counted = 'check';
      else toast(failure(err, 'upd.error'), { tone: 'error' });
    } finally {
      busy = '';
    }
  }

  async function unhold(r: Reason): Promise<void> {
    busy = 'one';
    try {
      const res = await run('package', 'unhold', target(r));
      const bad = res.failed[0];
      if (bad) toast(bad.detail ?? t(reasonKey(bad.reason), { user: '', detail: '' }), { tone: 'error' });
      else toast(t('upd.unheld', { name: r.name }));
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = '';
    }
    await again(false);
  }

  async function askRepair(): Promise<void> {
    try {
      repair = await preview('updates', 'repair', 'all');
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }

  async function doRepair(): Promise<void> {
    const p = repair;
    repair = null;
    if (!p) return;
    busy = 'one';
    try {
      const r = await run('updates', 'repair', 'all', {}, p.token);
      const bad = r.failed[0];
      if (bad) toast(t('upd.repairFailed', { why: bad.detail ?? '' }), { tone: 'error' });
      else toast(t('upd.repaired'));
      view = await cached();
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      busy = '';
    }
  }

  const toggle = (key: string): void => void (open = open.includes(key) ? open.filter((k) => k !== key) : [...open, key]);
  const sorted = $derived(groups(view?.reasons ?? [], search));
  const signed = (n: number): string => (n < 0 ? `−${bytes(-n)}` : `+${bytes(n)}`);
</script>

<header>
  <div>
    <h1>{t('upd.title')}</h1>
    <p>{t('upd.intro')}</p>
    {#if view}<p>{t('upd.listsAt', { time: view.refreshed ? stamp(view.refreshed) : t('upd.never') })}</p>{/if}
  </div>
  <div class="row">
    <button type="button" class="btn" disabled={busy !== ''} onclick={() => again(true)}>{t('upd.look')}</button>
    <button type="button" class="btn" disabled={busy !== ''} onclick={() => refresh()}>{t(busy === 'refresh' ? 'upd.refreshing' : 'upd.refresh')}</button>
  </div>
</header>

{#if counted}
  <p class="card" role="alert">{t('upd.metered')} <button type="button" class="btn small" onclick={() => (counted === 'check' ? ask(true) : refresh(true))}>{t('upd.fetchAnyway')}</button></p>
{/if}
{#if failed}<EmptyState inline body={failed} />{/if}

{#if !view}
  {#if !failed}<Skeleton label={t('upd.looking')} /><p class="muted">{t('upd.looking')}</p>{/if}
{:else}
  {@const v = view}
  {#if v.stale && busy === 'look'}<p class="muted" role="status">{t('upd.stale')}</p>{/if}

  <section class="card" aria-labelledby="upd-waiting">
    <div class="row between">
      <h2 id="upd-waiting">{t('upd.waiting', { n: v.updates.length })}</h2>
      {#if v.updates.length > 0}<button type="button" class="btn primary" disabled={busy !== ''} onclick={() => (updating = { one: null })}>{t('upd.updateAll')}</button>{/if}
    </div>
    {#if v.updates.length === 0}
      <p>{t(v.unreadable ? 'upd.unreadable' : 'upd.allNew')}</p>
    {:else}
      <p>{t('upd.sum', { updates: v.summary.updates, security: v.summary.security, services: v.summary.services, reboot: v.summary.reboot, major: v.summary.major })}</p>
      <p class="muted">{t('upd.sumSize', { size: bytes(v.summary.size), disk: signed(v.summary.disk) })}</p>
      <ul>
        {#each open.includes('updates') ? v.updates : v.updates.slice(0, SHOW * 3) as u (`${u.name}:${u.arch}`)}
          {@const key = `u ${u.name}:${u.arch}`}
          <li>
            <div class="row">
              <strong><bdi dir="ltr">{u.name}</bdi></strong>
              <bdi class="muted" dir="ltr">{u.old} → {u.new}</bdi>
              {#if u.security}<span class="chip sec">{t('upd.security')}</span>{/if}
              {#if u.major}<span class="chip">{t('upd.major')}</span>{/if}
              {#if u.reboot}<span class="chip">{t('upd.reboot')}</span>{/if}
              {#if u.automatic}<span class="chip">{t('upd.automatic')}</span>{/if}
              <button type="button" class="btn small" disabled={busy !== ''} onclick={() => (updating = { one: u })}>{t('upd.update')}</button>
              <button type="button" class="btn small" aria-expanded={open.includes(key)} onclick={() => toggle(key)}>{t('upd.whatsNew')}</button>
            </div>
            <p class="muted">
              {t('upd.from', { source: u.source })} · {u.size >= 0 ? t('upd.sizes', { size: bytes(u.size), disk: signed(u.disk) }) : t('upd.sizeUnknown')}{u.services.length > 0 ? ` · ${t('upd.restarts', { names: u.services.join(', ') })}` : ''}
            </p>
            {#if open.includes(key)}<NewsPanel name={u.name} arch={u.arch} />{/if}
          </li>
        {/each}
      </ul>
      {#if v.updates.length > SHOW * 3 && !open.includes('updates')}<button type="button" class="btn small" onclick={() => toggle('updates')}>{t('upd.showAll', { n: v.updates.length })}</button>{/if}
    {/if}
  </section>

  {#if v.findings.length > 0}
    <section aria-labelledby="upd-system">
      <h2 id="upd-system">{t('upd.system')}</h2>
      {#each v.findings as f, i (i)}
        {@const x = findingText(f)}
        <div class="card find" data-tone={f.severity}>
          <h3>{x.title}</h3>
          <p>{x.body}</p>
          {#if f.file}<p><code dir="ltr">{place(f)}</code></p>{/if}
          {#if f.problem?.detail}<p class="muted">{t('upd.aptWords')} <bdi dir="ltr">{f.problem.detail}</bdi></p>{/if}
          {#if f.items?.length}<ul class="plain">{#each f.items as l, j (j)}<li><code dir="ltr">{l}</code></li>{/each}</ul>{/if}
          {#each Object.entries(f.groups ?? {}) as [release, names] (release)}<p><bdi dir="ltr"><strong>{release}</strong>: {names.join(', ')}</bdi></p>{/each}
          {#if f.kind === 'interrupted'}<button type="button" class="btn" disabled={busy !== ''} onclick={askRepair}>{t('upd.repair')}</button>{/if}
          {#if f.kind === 'old_lists' || f.kind === 'offline'}<button type="button" class="btn" disabled={busy !== ''} onclick={() => refresh()}>{t('upd.refresh')}</button>{/if}
          {#if f.kind === 'restart'}<a class="btn" href="#/services">{t('upd.toServices')}</a>{/if}
        </div>
      {/each}
    </section>
  {/if}

  <section class="card" aria-labelledby="upd-behind">
    <div class="row between">
      <h2 id="upd-behind">{t('upd.behind', { n: v.reasons.length })}</h2>
      {#if v.reasons.length > 5}<input type="search" bind:value={search} maxlength="100" placeholder={t('upd.search')} aria-label={t('upd.search')} />{/if}
    </div>
    <p class="muted">{t(v.reasons.length > 0 ? 'upd.behindIntro' : 'upd.none')}</p>
    {#each sorted as g (g.kind)}
      {@const all = open.includes(g.kind) || search !== ''}
      <h3>{t(`upd.why.${g.kind}` as MessageKey)} <span class="muted">({g.rows.length})</span></h3>
      <p class="muted">{t(`upd.whyBody.${g.kind}` as MessageKey)}</p>
      <ul>
        {#each all ? g.rows : g.rows.slice(0, SHOW) as r (`${r.name}:${r.arch}`)}
          <ReasonRow {r} busy={busy !== ''} onunhold={() => unhold(r)} onupdate={() => (updating = { one: r })} />
        {/each}
      </ul>
      {#if !all && g.rows.length > SHOW}<button type="button" class="btn small" onclick={() => toggle(g.kind)}>{t('upd.showAll', { n: g.rows.length })}</button>{/if}
    {/each}
  </section>

  <section class="card" aria-labelledby="upd-sources">
    <div class="row between">
      <h2 id="upd-sources">{t('upd.sources', { n: v.sources.length })}</h2>
      <button type="button" class="btn" disabled={busy !== ''} onclick={() => ask()}>{t(busy === 'check' ? 'upd.checking' : 'upd.checkSources')}</button>
    </div>
    <p class="muted">{v.checked ? t('upd.checkedAt', { time: stamp(v.checked) }) : t('upd.notChecked')}</p>
    {#if v.sources.some((s) => !s.enabled)}<label class="check"><input type="checkbox" bind:checked={off} /> {t('upd.checkOff')}</label>{/if}
    <ul>
      {#each v.sources as s (`${s.file}:${s.line} ${s.uri} ${s.suite}`)}
        <li>
          <div class="row">
            <bdi dir="ltr"><strong>{s.suite}</strong> {s.uri} {(s.components ?? []).join(' ')}</bdi>
            {#if s.security}<span class="chip">{t('upd.security')}</span>{/if}
            {#if !s.enabled}<span class="chip">{t('upd.off')}</span>
            {:else if s.problem}<span class="chip sec">{t('upd.trouble')}</span>
            {:else if v.checked}<span class="chip">✓ {t('upd.fine')}</span>{/if}
          </div>
          <p class="muted"><bdi dir="ltr">{place(s)}</bdi>{s.updates > 0 ? ` · ${t('upd.sourceUpdates', { n: s.updates })}` : ''}</p>
          {#if s.problem}<p>{problemText(s.problem)}</p>{/if}
        </li>
      {/each}
    </ul>
    {#if v.unattended.installed && v.unattended.on}
      <h3>{t('upd.auto')}</h3>
      <p>{t('upd.autoOn')} {v.unattended.last ? t('upd.autoLast', { time: stamp(v.unattended.last.time) }) : t('upd.autoNever')}</p>
    {/if}
  </section>

  {#if updating}<UpdateDialog view={v} one={updating.one} onclose={() => (updating = null)} ondone={() => void again(true)} />{/if}
{/if}

<ConfirmDialog plan={repair} title={t('upd.repairTitle')} verb={t('upd.repairVerb')} body={t('upd.repairBody')} onconfirm={doRepair} oncancel={() => (repair = null)} />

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
  .between {
    justify-content: space-between;
  }
  h1 {
    font-size: 22px;
  }
  h2 {
    font-size: 15px;
    margin: 0 0 var(--space-1);
  }
  h3 {
    font-size: 13px;
    margin: var(--space-3) 0 0;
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
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-bottom: var(--space-3);
    min-width: 0;
  }
  .find {
    border-inline-start: 3px solid var(--border);
    margin-bottom: var(--space-2);
  }
  .find h3 {
    margin-top: 0;
  }
  .find[data-tone='crit'] {
    border-inline-start-color: var(--crit);
  }
  .find[data-tone='warn'] {
    border-inline-start-color: var(--warn);
  }
  ul {
    list-style: none;
    margin: var(--space-1) 0 0;
    padding: 0;
  }
  ul > li {
    padding: var(--space-1) 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .plain > li {
    padding: 0;
  }
  code {
    font-family: var(--font-mono);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
    font-weight: 400;
  }
  .chip {
    font-size: 11px;
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 var(--space-2);
  }
  .chip.sec {
    border-color: var(--crit);
  }
  .check {
    font-size: 13px;
  }
  input[type='search'] {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
    min-width: 0;
  }
  .btn {
    display: inline-block;
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
    text-decoration: none;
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
