<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte';
  import AppRights from '../components/flatperm/AppRights.svelte';
  import { label, reason, why } from '../components/flatperm/words';
  import Skeleton from '../components/Skeleton.svelte';
  import { run } from '../lib/actions';
  import { api } from '../lib/api';
  import type { App as AnyApp } from '../lib/apps';
  import { sorted, view as fetchView, type App, type Change, type View } from '../lib/flatperm';
  import { locale, t, type MessageKey } from '../lib/i18n';
  import { router } from '../lib/router.svelte';
  import { toast } from '../lib/toast.svelte';

  // What Flatpak apps may reach (docs/specs/plus.md C5).
  let v = $state.raw<View | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let tab = $state<'apps' | 'who' | 'changes'>('apps');
  let picked = $state('');
  let what = $state('camera');
  let others = $state.raw<AnyApp[] | null>(null);

  const mark = { well: '●', some: '◐', files: '◐', none: '▲', '': '○' };
  const TABS = ['apps', 'who', 'changes'] as const;
  const open = $derived(v?.apps.find((a) => a.id === picked) ?? null);
  const apps = $derived(v ? sorted(v.apps, locale()) : []);
  const can = $derived(apps.filter((a) => a.reach[what]?.length));
  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const nameOf = (id: string): string => v?.apps.find((a) => a.app === id)?.name ?? id;

  async function load(): Promise<void> {
    try {
      v = await fetchView();
      failed = '';
    } catch (err) {
      failed = why(err);
    }
  }
  $effect(() => {
    picked = router.q ?? ''; // from Home
    void load();
    api<AnyApp[]>('/apps').then((l) => (others = l.filter((a) => a.source !== 'flatpak'))).catch(() => (others = null));
  });
  function pick(a: App): void {
    picked = a.id;
    window.scrollTo(0, 0);
  }
  async function undo(c: Change): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      await run('flatperm', 'undo', String(c.id));
      toast(t('fr.undone'));
    } catch (err) {
      toast(why(err), { tone: 'error' });
    } finally {
      busy = false;
    }
    await load();
  }
  const said = (c: Change): string => (c.what.right ? t('fr.ch.set', { right: label(c.what.right), mode: t(`fr.m.${c.what.want ?? 'off'}` as MessageKey) }) : t('fr.ch.reset'));
</script>

{#if open && v}
  <AppRights app={open} view={v} onback={() => (picked = '')} onchanged={load} />
{:else}
  <header>
    <h1>{t('nav.permissions')}</h1>
    <p>{t('fr.lead')}</p>
  </header>
  {#if failed}<p class="trouble" role="alert"><span aria-hidden="true">▲</span> {failed} <button type="button" class="btn small" onclick={load}>{t('fr.again')}</button></p>{/if}
  {#if !v}
    {#if !failed}<Skeleton label={t('fr.reading')} rows={6} />{/if}
  {:else}
    <div class="row tabs" role="group" aria-label={t('nav.permissions')}>
      {#each TABS as x (x)}<button type="button" class="btn" aria-pressed={tab === x} onclick={() => (tab = x)}>{t(`fr.tab.${x}`)}</button>{/each}
    </div>
    {#if !v.portal && v.apps.length > 0}<p class="muted">{t('fr.noPortal')}</p>{/if}

    {#if tab === 'apps'}
      {#if apps.length === 0}
        <EmptyState title={t('fr.empty')} body={v.available ? t('fr.emptyBody') : t('fr.noFlatpak')} icon="shield" />
      {:else}
        <ul class="card list">
          {#each apps as a (a.id)}
            <li>
              <div>
                <button type="button" class="link" onclick={() => pick(a)}>{a.name}</button>
                <span class="muted"><bdi dir="ltr">{a.app}</bdi>{#if a.changed}, {t('fr.changed')}{/if}{#if a.running}, {t('fr.running')}{/if}</span>
              </div>
              <span class="row">
                {#if a.gained.length > 0}<span class="files">▲ {t('fr.gainedN', { n: a.gained.length })}</span>{/if}
                <span class={a.verdict}><span aria-hidden="true">{mark[a.verdict]}</span> {a.verdict ? t(`fr.v.${a.verdict}` as MessageKey) : t('fr.unread')}</span>
              </span>
            </li>
          {/each}
        </ul>
      {/if}
      <details class="card">
        <summary>{t('fr.rules')}</summary>
        <h3>{t('fr.v.none')}</h3>
        <ul>{#each v.out_rules as r (r)}<li>{t(`fr.rule.${r}` as MessageKey)}</li>{/each}</ul>
        <h3>{t('fr.v.files')}</h3>
        <ul><li>{t('fr.rule.files-read')}</li></ul>
        <h3>{t('fr.v.some')}</h3>
        <ul>{#each v.some_rules as r (r)}<li>{t(`fr.rule.${r}` as MessageKey)}</li>{/each}</ul>
        <h3>{t('fr.v.well')}</h3>
        <ul><li>{t('fr.rule.well')}</li></ul>
      </details>
    {:else if tab === 'who'}
      <div class="row tabs" role="group" aria-label={t('fr.tab.who')}>
        {#each v.reaches as r (r)}<button type="button" class="btn" aria-pressed={what === r} onclick={() => (what = r)}>{t(`fr.w.${r}` as MessageKey)}</button>{/each}
      </div>
      <section class="card" aria-labelledby="fr-can">
        <h2 id="fr-can">{t('fr.can', { n: can.length, what: t(`fr.w.${what}` as MessageKey) })}</h2>
        {#if can.length === 0}<p>{t('fr.canNone')}</p>{/if}
        <ul class="list">
          {#each can as a (a.id)}
            <li>
              <button type="button" class="link" onclick={() => pick(a)}>{a.name}</button>
              <ul class="how">{#each a.reach[what] ?? [] as d, i (i)}<li class={d.rule === 'outside' ? 'none' : ['own', 'dialog', 'given', 'folder'].includes(d.rule) ? '' : 'files'}>{reason(d, a.rights)}</li>{/each}</ul>
            </li>
          {/each}
        </ul>
      </section>
      {#if others}
        <section class="card" aria-labelledby="fr-others">
          <h2 id="fr-others">{t('fr.others')}</h2>
          <p>{t('fr.othersBody', { n: others.length })}</p>
          <details><summary>{t('fr.othersList')}</summary><ul>{#each others as o (o.id)}<li>{o.name}</li>{/each}</ul></details>
        </section>
      {/if}
    {:else}
      {#if v.changes.length === 0}<EmptyState title={t('fr.noChanges')} body={t('fr.noChangesBody')} icon="history" />
      {:else}
        <ul class="card list">
          {#each v.changes as c (c.id)}
            <li>
              <div><strong>{nameOf(c.app)}</strong><span>{said(c)}</span><span class="muted">{stamp(c.at)}{#if c.undone}, {t('fr.wasUndone')}{:else if !c.undo}, {t('fr.later')}{/if}</span></div>
              {#if c.undo}<button type="button" class="btn small" disabled={busy} onclick={() => undo(c)} aria-label={`${t('fr.undo')}: ${nameOf(c.app)}, ${said(c)}`}>{t('fr.undo')}</button>{/if}
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  {/if}
{/if}

<style>
  header { margin-bottom: var(--space-3); }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  h3 { font-size: 13px; margin: var(--space-2) 0 0; }
  p, li, summary { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; }
  header p { color: var(--text-muted); max-width: 75ch; }
  .row { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  .tabs { margin-bottom: var(--space-3); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); min-width: 0; }
  .list { list-style: none; }
  section .list { padding: 0; margin: 0; }
  .list > li { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); justify-content: space-between; align-items: center; padding: var(--space-2) 0; border-bottom: 1px solid var(--border); }
  .list > li:last-child { border-bottom: 0; }
  .list > li > div { display: grid; gap: 2px; min-width: 0; }
  .how { margin: 0; padding-inline-start: var(--space-4); flex: 1 1 20em; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .well { color: var(--ok); }
  .some, .files { color: var(--warn); }
  .none { color: var(--crit); }
  .trouble { border-inline-start: 3px solid var(--crit); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .link { font: inherit; font-size: 14px; font-weight: 600; color: var(--accent); background: none; border: 0; padding: 2px 0; cursor: pointer; text-align: start; overflow-wrap: anywhere; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn[aria-pressed='true'] { border-color: var(--accent); color: var(--accent); }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
