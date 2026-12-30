<script lang="ts">
  import { onMount } from 'svelte';
  import { preview, run, type Plan } from '../../lib/actions';
  import { systemKit, systemKitSaved, systemView, type SystemTrouble, type SystemView } from '../../lib/backups';
  import { bytes } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import { toast } from '../../lib/toast.svelte';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import StackBackups from '../StackBackups.svelte';
  import Install from './Install.svelte';
  import Kit from './Kit.svelte';
  import Progress from './Progress.svelte';
  import SystemSetup from './SystemSetup.svelte';
  import Tests from './Tests.svelte';
  import { why, word } from './words';

  // What only root can read: the archives of the apps, the history of /etc and
  // the package lists (docs/specs/plus.md C4). Root makes this one itself.
  let { restic, full = $bindable(''), oninstalled }: { restic: boolean; full: '' | 'setup' | 'kit'; oninstalled: () => void } = $props();

  let v = $state.raw<SystemView | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let from = $state('');
  let app = $state('');
  let asking = $state.raw<{ what: 'forget' | 'mend' | 'restore'; plan: Plan } | null>(null);

  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const ready = $derived(!!v?.plan && v.plan.ready_at > 0 && v.plan.kit_at > 0);
  const run0 = $derived(v?.runs[0]);
  const apps = $derived([...new Set([...(v?.answer?.put ?? []), ...(v?.answer?.kept ?? [])].map((a) => a.app))]);
  const chosen = $derived(v?.stored.find((s) => s.snapshot === from) ?? v?.stored[0]);

  async function load(): Promise<void> {
    try {
      v = await systemView();
      failed = '';
    } catch (err) {
      failed = why(err);
    }
  }
  onMount(() => void load());
  $effect(() => {
    if (!v?.busy) return;
    const timer = setInterval(() => void load(), 1500);
    return () => clearInterval(timer);
  });

  async function act(name: string, params: Record<string, string> = {}, token?: string, typed?: string): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await run('sysbackup', name, 'system', params, token, typed);
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      busy = false;
    }
    await load();
  }
  const paramsOf = (what: string): Record<string, string> => (what === 'restore' ? { snapshot: chosen?.snapshot ?? '' } : {});
  async function askFor(what: 'forget' | 'mend' | 'restore'): Promise<void> {
    try {
      asking = { what, plan: await preview('sysbackup', what, 'system', paramsOf(what)) };
    } catch (err) {
      toast(why(err), { tone: 'error' });
    }
  }
  function sure(typed: string): void {
    const a = asking;
    asking = null;
    if (a) void act(a.what, paramsOf(a.what), a.plan.token, typed);
  }
  const trouble = (x: SystemTrouble): string =>
    x.kind === 'broken' ? `${t(x.code === 'password' || x.code === 'no_repo' ? 'fb.trouble.lost' : 'fb.sys.broken')} ${x.code === 'files' || x.code === 'damaged' ? '' : word(x.code ?? '')}`
    : x.kind === 'failed' ? `${t('fb.trouble.failed')} ${word(x.code ?? '')}` : t(`fb.trouble.${x.kind}` as MessageKey, { time: x.since ? stamp(x.since) : '' });
</script>

{#if full === 'setup'}
  <SystemSetup plan={v?.plan ?? null} onclose={() => (full = '')} ondone={(kit) => void load().then(() => (full = kit && !v?.plan?.kit_at ? 'kit' : ''))} />
{:else if full === 'kit'}
  <Kit load={systemKit} saved={(tail) => systemKitSaved(tail)} onclose={() => (full = '')} ondone={() => { full = ''; toast(t('fb.kitSaved')); void load(); }} />
{:else}
  <section class="card" aria-labelledby="fb-system" data-testid="system-backup">
    <div class="row between">
      <h2 id="fb-system">{t('fb.sys.title')}</h2>
      {#if ready}
        <div class="row">
          <button type="button" class="btn primary" disabled={busy || v?.busy} onclick={() => act('run')}>{t('fb.now')}</button>
          {#if v?.last_ok}<button type="button" class="btn" disabled={busy || v.busy} onclick={() => act('test')}>{t('fb.testNow')}</button>{/if}
        </div>
      {/if}
    </div>
    <p class="muted">{t('fb.sys.what')}</p>
    {#if failed}<p class="bad">{failed}</p>
    {:else if v && !v.plan}
      {#if !restic}<Install name="restic" ondone={oninstalled} />
      {:else}<button type="button" class="btn primary" onclick={() => (full = 'setup')}>{t('fb.sys.setup')}</button>{/if}
    {:else if v?.plan}
      {@const s = v}
      <p class="muted">{t(`fb.kind.${v.plan.target.kind}` as MessageKey)}: <bdi dir="ltr">{s.place}</bdi></p>
      {#if ready}
        {#if s.last_ok}<p class="proven" data-testid="system-proven">{s.proven ? t('fb.proven', { time: stamp(s.proven) }) : t('fb.unproven')}</p>{/if}
        <p>{s.last_ok ? t('fb.last', { time: stamp(s.last_ok) }) : t('fb.never')}</p>
      {/if}
      {#if s.busy}<Progress job={s.progress ? { progress: s.progress } : {}} />{/if}
      {#each s.trouble as x (x.kind)}
        <div class="trouble {x.severity}" role="note">
          <p><span aria-hidden="true">▲</span> {trouble(x)}</p>
          {#if x.kind === 'broken'}{#each x.test?.bad ?? [] as b (b.path)}<p class="muted"><bdi dir="ltr">{b.path}</bdi> {t('fb.inRun', { time: stamp(b.run) })}</p>{/each}
            {#if x.code !== 'password' && x.code !== 'no_repo'}<button type="button" class="btn small" disabled={busy || s.busy} onclick={() => askFor('mend')}>{t('fb.mend')}</button>{/if}{/if}
          {#if x.kind === 'unusual'}<button type="button" class="btn small" disabled={busy} onclick={() => act('seen')}>{t('fb.wasMe')}</button>{/if}
          {#if x.kind === 'kit_missing'}<button type="button" class="btn small" onclick={() => (full = 'kit')}>{t('fb.kit')}</button>{/if}
        </div>
      {/each}
      {#if !s.busy && s.answer?.do === 'restore'}
        <div class="done" role="status">
          {#if s.answer.code}<p class="bad">{word(s.answer.code)} {#if s.answer.detail}<bdi dir="ltr">{s.answer.detail}</bdi>{/if}</p>
          {:else}<p>{t('fb.sys.put', { n: s.answer.put?.length ?? 0, kept: s.answer.kept?.length ?? 0 })}</p>
            <div class="row">{#each apps as a (a)}<button type="button" class="btn small" aria-expanded={app === a} onclick={() => (app = app === a ? '' : a)}>{t('fb.sys.app', { name: a })}</button>{/each}</div>
            {#if app}{#key app}<StackBackups name={app} />{/key}{/if}{/if}
        </div>
      {/if}
      {#if run0?.detail && run0.result === 'failed'}<details><summary>{t('fb.details')}</summary><pre dir="ltr">{run0.detail}</pre></details>{/if}
      {#if s.last_ok}<Tests tests={s.tests} />{/if}
      {#if chosen}
        <details>
          <summary>{t('fb.sys.back')}</summary>
          <p>{t('fb.sys.backBody')}</p>
          <label for="fs-run">{t('fb.run')}</label>
          <select id="fs-run" value={chosen.snapshot} onchange={(e) => (from = e.currentTarget.value)}>
            {#each s.stored as x (x.snapshot)}<option value={x.snapshot}>{stamp(x.time)} – {x.host}</option>{/each}
          </select>
          {#if chosen.archives.length === 0}<p>{t('fb.sys.none')}</p>
          {:else}
            <ul>{#each chosen.archives as a (`${a.app}/${a.file}`)}<li><bdi>{a.app}</bdi> <span class="muted"><bdi dir="ltr">{a.file}</bdi>, {bytes(a.size)}</span></li>{/each}</ul>
            <button type="button" class="btn small" disabled={busy || s.busy} onclick={() => askFor('restore')}>{t('fb.sys.backGo')}</button>
          {/if}
        </details>
      {/if}
      <div class="row foot">
        {#if ready && s.last_ok}<button type="button" class="btn small" disabled={busy || s.busy} onclick={() => act('rehearse')}>{t('fb.rehearse')}</button>{/if}
        <button type="button" class="btn small" disabled={s.busy} onclick={() => (full = 'setup')}>{t('fb.edit')}</button>
        <button type="button" class="btn small" onclick={() => (full = 'kit')}>{t('fb.kit')}</button>
        <button type="button" class="btn small" disabled={busy || s.busy} onclick={() => askFor('forget')}>{t('fb.forget')}</button>
      </div>
    {/if}
  </section>
{/if}
<ConfirmDialog plan={asking?.plan ?? null} title={t(asking?.what === 'mend' ? 'fb.mendTitle' : asking?.what === 'restore' ? 'fb.sys.backTitle' : 'fb.forgetTitle')} verb={t(asking?.what === 'mend' ? 'fb.mend' : asking?.what === 'restore' ? 'fb.sys.backGo' : 'fb.forget')} body={t(asking?.what === 'mend' ? 'fb.sys.mendBody' : asking?.what === 'restore' ? 'fb.sys.backBody' : 'fb.forgetBody')} onconfirm={sure} oncancel={() => (asking = null)} />

<style>
  .row { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  .between { justify-content: space-between; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  p, li, summary, label { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; max-width: 75ch; }
  summary { cursor: pointer; font-weight: 600; }
  details { margin: var(--space-3) 0; }
  ul { margin: var(--space-1) 0; padding-inline-start: var(--space-4); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); min-width: 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .bad { color: var(--crit); }
  .proven { font-size: 15px; font-weight: 600; }
  .trouble { border-inline-start: 3px solid var(--warn); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .trouble.crit { border-color: var(--crit); }
  .done { margin: var(--space-2) 0; }
  pre { font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; margin: var(--space-1) 0; }
  select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); max-width: 100%; }
  .foot { margin-top: var(--space-3); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
