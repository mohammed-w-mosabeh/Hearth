<script lang="ts">
  import Lazy from '../components/Lazy.svelte';
  import { onMount } from 'svelte';
  import Browse from '../components/backups/Browse.svelte';
  import Kit from '../components/backups/Kit.svelte';
  import Progress from '../components/backups/Progress.svelte';
  import Setup from '../components/backups/Setup.svelte';
  import System from '../components/backups/System.svelte';
  import Tests from '../components/backups/Tests.svelte';
  import { why, word } from '../components/backups/words';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import { preview, run, type Plan } from '../lib/actions';
  import { kit, kitSaved, view as fetchView, type Backup, type Run, type Trouble, type View } from '../lib/backups';
  import { bytes } from '../lib/format';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import type { Live } from '../lib/ws';
  import { toast } from '../lib/toast.svelte';

  // Backups of the user's files (docs/specs/plus.md C4).
  let { live }: { live: Live } = $props();

  let v = $state.raw<View | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let editing = $state.raw<{ backup: Backup | null } | null>(null);
  let kitOf = $state('');
  let open = $state(0);
  let more = $state<Record<string, boolean>>({});
  let asking = $state.raw<{ what: 'forget' | 'mend'; b: Backup; plan: Plan } | null>(null);
  let browsing = $state('');
  let system = $state<'' | 'setup' | 'kit'>('');
  let rehearsing = $state('');
  let to = $state('');
  let keep = $state(false);

  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const browsed = $derived(v?.backups.find((b) => b.id === browsing) ?? null);
  const kitBackup = $derived(v?.backups.find((b) => b.id === kitOf) ?? null);

  async function load(): Promise<void> {
    try {
      v = await fetchView();
      failed = '';
    } catch (err) {
      failed = why(err);
    }
  }
  onMount(() => {
    void load();
    return live.subscribe('backups', () => void load());
  });
  $effect(() => {
    if (!v?.job) return;
    const timer = setInterval(() => void load(), 1500);
    return () => clearInterval(timer);
  });

  async function act(name: string, b: Backup, token?: string, typed?: string, params: Record<string, string> = {}): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await run('backup', name, b.id, params, token, typed);
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      busy = false;
    }
    await load();
  }
  async function askFor(what: 'forget' | 'mend', b: Backup): Promise<void> {
    try {
      asking = { what, b, plan: await preview('backup', what, b.id) };
    } catch (err) {
      toast(why(err), { tone: 'error' });
    }
  }
  function sure(typed: string): void {
    const f = asking;
    asking = null;
    if (f) void act(f.what, f.b, f.plan.token, typed);
  }
  function rehearse(b: Backup): void {
    rehearsing = '';
    void act('rehearse', b, undefined, undefined, { to: to.trim(), ...(keep ? { keep: 'true' } : {}) });
  }
  /** The restore that proved the backup last. */
  const proof = (b: Backup): string => {
    const x = b.tests.find((y) => (y.kind === 'sample' || y.kind === 'rehearsal') && y.result === 'ok');
    return x ? t('fb.proof', { n: x.files, p: Math.floor((b.round.done / Math.max(1, b.round.of)) * 100) }) : '';
  };

  const trouble = (x: Trouble): string =>
    x.kind === 'broken' ? `${t(x.code === 'password' || x.code === 'no_repo' ? 'fb.trouble.lost' : 'fb.trouble.broken')} ${x.code === 'files' || x.code === 'damaged' ? '' : word(x.code ?? '')}`
    : x.kind === 'failed' ? `${t('fb.trouble.failed')} ${word(x.code ?? '')}` : t(`fb.trouble.${x.kind}` as MessageKey, { time: x.since ? stamp(x.since) : '' });
  const mark = (r: Run): { mark: string; tone: string } => (r.result === 'ok' && !r.unusual ? { mark: '●', tone: 'ok' } : { mark: '▲', tone: r.result === 'partial' ? 'warn' : 'bad' });
  const result = (r: Run): string => (r.result === 'failed' ? word(r.code) : t(r.unusual ? 'fb.res.unusual' : r.result === 'partial' ? 'fb.res.partial' : 'fb.res.ok', { n: r.unread_count }));
  const next = (b: Backup): string => {
    if (b.when === 'hand') return t('fb.next.hand');
    if (b.waits) return t(`fb.waits.${b.waits}` as MessageKey);
    if (!b.next) return '';
    return b.next <= Date.now() ? t('fb.next.soon') : t('fb.next.at', { time: stamp(b.next) });
  };
</script>

{#if editing && v}
  <Setup view={v} backup={editing.backup} onclose={() => { editing = null; void load(); }} onsaved={() => void load()} onkit={(id) => { editing = null; void load().then(() => (kitOf = id)); }} />
{:else if browsed && v}
  {#key browsed.id}<Browse backup={browsed} home={v.home} onclose={() => { browsing = ''; void load(); }} />{/key}
{:else if kitBackup}
  {#key kitBackup.id}<Kit load={() => kit(kitBackup.id)} saved={(tail, where) => kitSaved(kitBackup.id, tail, where)} onclose={() => (kitOf = '')} ondone={() => { kitOf = ''; toast(t('fb.kitSaved')); void load(); }} />{/key}
{:else}
  {#if !system}
  <header>
    <div>
      <h1>{t('fb.title')}</h1>
      <p>{t('fb.intro')}</p>
    </div>
    {#if v && v.backups.length > 0}<button type="button" class="btn" onclick={() => (editing = { backup: null })}>{t('fb.another')}</button>{/if}
  </header>
  <Lazy part="recovery" props={{ here: 'backups', seen: v }} />
  {#if failed}
    <EmptyState body={failed} />
  {:else if !v}
    <Skeleton label={t('fb.loading')} />
  {:else if v.backups.length === 0}
    <section class="card">
      <h2>{t('fb.noneTitle')}</h2>
      <p>{t('fb.none')}</p>
      <button type="button" class="btn primary" onclick={() => (editing = { backup: null })}>{t('fb.setup')}</button>
    </section>
  {:else}
    {#each v.backups as b (b.id)}
      {@const mine = v.job?.backup === b.id ? v.job : undefined}
      {@const ready = b.ready_at > 0 && b.kit_at > 0}
      <section class="card" aria-labelledby="fb-{b.id}">
        <div class="row between">
          <h2 id="fb-{b.id}">{b.name}</h2>
          <div class="row">
            {#if mine?.do === 'run' || mine?.do === 'test' || mine?.do === 'restore'}
              <button type="button" class="btn" disabled={busy} onclick={() => act('stop', b)}>{t('fb.stop')}</button>
            {:else if ready}
              <button type="button" class="btn primary" disabled={busy || !!v.job} onclick={() => act('run', b)}>{t('fb.now')}</button>
              {#if b.last_ok}<button type="button" class="btn" disabled={busy || !!v.job} onclick={() => act('test', b)}>{t('fb.testNow')}</button>{/if}
            {/if}
          </div>
        </div>
        <p class="muted">{t(`fb.kind.${b.target.kind}` as MessageKey)}: <bdi dir="ltr">{b.place}</bdi></p>
        {#if b.ready_at === 0}
          <p>{t('fb.notReady')}</p>
          <button type="button" class="btn primary" onclick={() => (editing = { backup: b })}>{t('fb.continue')}</button>
        {:else}
          {#if ready && b.last_ok}
            <p class="proven" data-testid="proven">{b.proven ? t('fb.proven', { time: stamp(b.proven) }) : t('fb.unproven')}</p>
            {#if b.proven}<p>{proof(b)}</p>{/if}
          {/if}
          {#if ready}
            <p>{b.last_ok ? t('fb.last', { time: stamp(b.last_ok) }) : t('fb.never')} {#if !mine}{next(b)}{/if}</p>
          {/if}
          {#if mine}<Progress job={mine} />{/if}
          {#each b.trouble as x (x.kind)}
            <div class="trouble {x.severity}" role="note">
              <p><span aria-hidden="true">▲</span> {trouble(x)}</p>
              {#each (x.kind === 'ill' ? x.test?.ill : x.kind === 'broken' ? x.test?.bad : null) ?? [] as f (f.path)}<p class="muted"><bdi dir="ltr">{f.path}</bdi> {t('fb.inRun', { time: stamp(f.run) })}</p>{/each}
              {#if x.kind === 'broken' && x.code !== 'password' && x.code !== 'no_repo'}<button type="button" class="btn small" disabled={busy || !!v.job} onclick={() => askFor('mend', b)}>{t('fb.mend')}</button>{/if}
              {#if x.kind === 'unproven'}<button type="button" class="btn small" disabled={busy || !!v.job} onclick={() => act('test', b)}>{t('fb.testNow')}</button>{/if}
              {#if x.kind === 'ill'}<button type="button" class="btn small" disabled={busy} onclick={() => act('clear', b)}>{t('fb.seen')}</button>{/if}
              {#if x.kind === 'unusual'}<button type="button" class="btn small" disabled={busy} onclick={() => act('clear', b)}>{t('fb.wasMe')}</button>{/if}
              {#if x.kind === 'kit_missing' || x.kind === 'kit_inside'}<button type="button" class="btn small" onclick={() => (kitOf = b.id)}>{t('fb.kit')}</button>{/if}
            </div>
          {/each}
          {#if b.runs.length > 0}
            <h3>{t('fb.runs')}</h3>
            <ul class="runs">
              {#each b.runs.slice(0, more[b.id] ? b.runs.length : 5) as r (r.id)}
                {@const m = mark(r)}
                <li>
                  <div class="row">
                    <strong>{stamp(r.started)}</strong>
                    <span class={m.tone}><span aria-hidden="true">{m.mark}</span> {result(r)}</span>
                    {#if r.result !== 'failed'}<span class="muted">{t('fb.sums', { n: r.new, changed: r.changed, gone: r.gone, size: bytes(r.added) })}</span>{/if}
                    <button type="button" class="btn small" aria-expanded={open === r.id} onclick={() => (open = open === r.id ? 0 : r.id)}>{t('fb.details')}</button>
                  </div>
                  {#if open === r.id}
                    <dl>
                      <dt>{t('fb.d.took')}</dt><dd>{stamp(r.ended)}</dd>
                      {#if r.result !== 'failed'}<dt>{t('fb.d.holds')}</dt><dd>{t('fb.files', { n: r.files })}, {bytes(r.bytes)}</dd>
                        <dt>{t('fb.d.pruned')}</dt><dd>{t(r.pruned ? 'fb.d.prunedYes' : 'fb.d.prunedNo')}</dd>{/if}
                    </dl>
                    {#if r.detail}<pre dir="ltr">{r.detail}</pre>{/if}
                    {#if (r.unread ?? []).length > 0}<p>{t('fb.unread', { n: r.unread_count })}</p><ul class="unread">{#each r.unread ?? [] as u (u.path)}<li><bdi dir="ltr">{u.path}</bdi> <span class="muted"><bdi dir="ltr">{u.why}</bdi></span></li>{/each}</ul>{/if}
                  {/if}
                </li>
              {/each}
            </ul>
            {#if b.runs.length > 5 && !more[b.id]}<button type="button" class="btn small" onclick={() => (more[b.id] = true)}>{t('fb.more', { n: b.runs.length - 5 })}</button>{/if}
          {/if}
          {#if ready && b.last_ok}<Tests tests={b.tests} />{/if}
          {#if rehearsing === b.id}
            <form class="rehearse" onsubmit={(e) => { e.preventDefault(); rehearse(b); }}>
              <p>{t('fb.rehearseBody')}</p>
              <label>{t('fb.r.to')} <input type="text" id="fb-reh" bind:value={to} dir="ltr" spellcheck="false" autocomplete="off" /></label>
              <label><input type="checkbox" bind:checked={keep} /> {t('fb.rehearseKeep')}</label>
              <div class="row"><button type="submit" class="btn primary" disabled={busy || !!v.job || !to.trim()}>{t('fb.rehearseGo')}</button>
                <button type="button" class="btn" onclick={() => (rehearsing = '')}>{t('confirm.cancel')}</button></div>
            </form>
          {/if}
          <div class="row foot">
            <button type="button" class="btn small" disabled={busy || !!v.job} onclick={() => (browsing = b.id)}>{t('fb.browse')}</button>
            {#if ready && b.last_ok}<button type="button" class="btn small" disabled={busy || !!mine} onclick={() => { to = v?.home ?? ''; keep = false; rehearsing = b.id; }}>{t('fb.rehearse')}</button>{/if}
            <button type="button" class="btn small" disabled={!!mine} onclick={() => (editing = { backup: b })}>{t('fb.edit')}</button>
            <button type="button" class="btn small" onclick={() => (kitOf = b.id)}>{t('fb.kit')}</button>
            <button type="button" class="btn small" disabled={busy || !!mine} onclick={() => askFor('forget', b)}>{t('fb.forget')}</button>
          </div>
        {/if}
        {#if b.ready_at === 0}<button type="button" class="btn small" disabled={busy || !!mine} onclick={() => askFor('forget', b)}>{t('fb.forget')}</button>{/if}
      </section>
    {/each}
  {/if}
  {/if}
  {#if v}<System restic={v.restic} bind:full={system} oninstalled={() => void load()} />{/if}
{/if}
<ConfirmDialog plan={asking?.plan ?? null} title={t(asking?.what === 'mend' ? 'fb.mendTitle' : 'fb.forgetTitle')} verb={t(asking?.what === 'mend' ? 'fb.mend' : 'fb.forget')} body={t(asking?.what === 'mend' ? 'fb.mendBody' : 'fb.forgetBody')} onconfirm={sure} oncancel={() => (asking = null)} />

<style>
  header, .row { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  header, .between { justify-content: space-between; }
  header { align-items: flex-start; margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); overflow-wrap: anywhere; }
  h3 { font-size: 13px; margin: var(--space-3) 0 0; }
  p, .row, li, dl { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; }
  header p { color: var(--text-muted); max-width: 75ch; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); min-width: 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .bad { color: var(--crit); }
  .trouble { border-inline-start: 3px solid var(--warn); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; color: var(--text); }
  .trouble.crit { border-color: var(--crit); }
  .runs { list-style: none; margin: var(--space-1) 0; padding: 0; }
  .runs > li { padding: var(--space-2) 0; border-bottom: 1px solid var(--border); }
  .unread { margin: 0; padding-inline-start: var(--space-4); }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 2px var(--space-3); margin: var(--space-1) 0; }
  dt { color: var(--text-muted); }
  dd { margin: 0; }
  pre { font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; margin: var(--space-1) 0; }
  .proven { font-size: 15px; font-weight: 600; }
  .rehearse { display: grid; gap: var(--space-2); margin: var(--space-2) 0; font-size: 13px; }
  .rehearse input[type='text'] { font: inherit; color: var(--text); background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); width: 24em; max-width: 100%; }
  .foot { margin-top: var(--space-3); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
