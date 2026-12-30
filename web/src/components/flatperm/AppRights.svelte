<script lang="ts">
  import { preview, run, type Plan } from '../../lib/actions';
  import { choices, chosen, GROUPS, isOn, through, type App, type Right, type View } from '../../lib/flatperm';
  import { t, type MessageKey } from '../../lib/i18n';
  import { toast } from '../../lib/toast.svelte';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import { label, reason, why } from './words';

  // One app: what it may do, where each right comes from, and its switches.
  let { app, view, onback, onchanged }: { app: App; view: View; onback: () => void; onchanged: () => Promise<void> } = $props();

  let busy = $state(false);
  let restart = $state(false); // a change waits for it
  let more = $state('');
  let asking = $state.raw<{ do: 'set' | 'reset' | 'stop'; plan: Plan; params: Record<string, string> } | null>(null);

  const groups = $derived(GROUPS.map((g) => ({ id: g, rights: app.rights.filter((r) => r.group === g) })).filter((g) => g.rights.length > 0));
  const extra = $derived(view.more.filter((m) => !app.rights.some((r) => r.id === m.id)));
  const mark = { well: '●', some: '◐', files: '◐', none: '▲', '': '○' };

  async function act(what: 'set' | 'reset' | 'stop', params: Record<string, string>, token?: string): Promise<void> {
    if (busy) return;
    busy = true;
    try {
      if (!token) {
        const plan = await preview('flatperm', what, app.id, params);
        if (plan.risk === 'destructive') {
          asking = { do: what, plan, params };
          return;
        }
      }
      await run('flatperm', what, app.id, params, token);
      if (what === 'stop') {
        await run('app', 'launch', app.app).catch((err: unknown) => toast(why(err), { tone: 'error' }));
        restart = false;
      } else if (app.running) restart = true;
      more = '';
      await onchanged();
    } catch (err) {
      toast(why(err), { tone: 'error' });
      await onchanged();
    } finally {
      busy = false;
    }
  }
  function confirmed(): void {
    const a = asking;
    asking = null;
    if (a?.plan.token) void act(a.do, a.params, a.plan.token);
  }
  async function seen(): Promise<void> {
    try {
      await run('flatperm', 'seen', app.id);
      await onchanged();
    } catch (err) {
      toast(why(err), { tone: 'error' });
    }
  }
  const set = (r: Right, want: string): void => void act('set', { right: r.id, want });
  const title = $derived(asking?.do === 'set' ? t('fr.sureOut') : asking?.do === 'reset' ? t('fr.sureReset') : t('fr.sureStop'));
  const body = $derived(asking?.do === 'set' ? reason({ rule: asking.plan.items[0]?.detail ?? 'files-write', right: asking.params['right'] ?? '' }, [...app.rights, ...view.more]) : asking?.do === 'reset' ? t('fr.resetBody') : t('fr.stopBody'));
  // The rule's name is said in words above, so it is not shown again.
  const shown = $derived(asking ? { ...asking.plan, items: asking.plan.items.map((i) => ({ id: i.id, name: i.name })) } : null);
</script>

<header>
  <div>
    <h1>{app.name}</h1>
    <p class="muted"><bdi dir="ltr">{app.app}</bdi>, {app.install === 'user' ? t('fr.forMe') : t('fr.forAll')}</p>
  </div>
  <span class="row">
    {#if app.changed}<button type="button" class="btn" disabled={busy} onclick={() => act('reset', {})}>{t('fr.reset')}</button>{/if}
    <button type="button" class="btn" onclick={onback}>{t('fr.back')}</button>
  </span>
</header>

{#if restart && app.running}
  <p class="note" role="status">{t('fr.restartNote')} <button type="button" class="btn small" disabled={busy} onclick={() => act('stop', {})}>{t('fr.restart')}</button></p>
{/if}

{#if app.gained.length > 0}
  <section class="card gained" aria-labelledby="fr-new">
    <h2 id="fr-new">{t('fr.gained')}</h2>
    <ul>{#each app.gained as r (r.id)}<li>{label(r)}{#if r.mode === 'ro'}, {t('fr.m.ro')}{/if}</li>{/each}</ul>
    <button type="button" class="btn small" onclick={seen}>{t('fr.seen')}</button>
  </section>
{/if}

<section class="card" aria-labelledby="fr-verdict">
  <h2 id="fr-verdict" class={app.verdict} data-testid="verdict"><span aria-hidden="true">{mark[app.verdict]}</span> {app.verdict ? t(`fr.v.${app.verdict}` as MessageKey) : t('fr.unread')}</h2>
  {#if app.broken}<p class="none">{t('fr.broken')}</p>{/if}
  {#if app.doors.length > 0}<ul>{#each app.doors as d (d.rule)}<li>{reason(d, app.rights)}</li>{/each}</ul>
  {:else if app.verdict}<p>{t('fr.wellBody')}</p>{/if}
</section>

{#each groups as g (g.id)}
  <section class="card" aria-labelledby="fr-g-{g.id}">
    <h2 id="fr-g-{g.id}">{t(`fr.g.${g.id}` as MessageKey)}</h2>
    <ul class="rights">
      {#each g.rights as r (r.id)}
        {@const over = through(app, r)}
        <li class:off={!isOn(r.mode)}>
          <div>
            <strong>{label(r)}</strong>
            <span class="muted">{t(`fr.from.${r.from}` as MessageKey)}{#if r.own && r.from !== 'app' && r.own !== r.mode}, {t('fr.asksFor', { mode: t(`fr.m.${r.own}` as MessageKey) })}{/if}</span>
            {#if r.if}<span class="muted">{t('fr.if')} <bdi dir="ltr">{r.if.join('; ')}</bdi></span>{/if}
            {#if over}<span class="files">{t('fr.still', { right: label(over) })}</span>{/if}
            {#if r.breaks && isOn(r.mode) && !r.fixed}<span class="muted">{t('fr.without')} {t(`fr.b.${r.breaks}` as MessageKey)}</span>{/if}
          </div>
          {#if r.kind === 'document'}
            <button type="button" class="btn small" disabled={busy} onclick={() => set(r, 'off')} aria-label={`${t('fr.take')}: ${label(r)}`}>{t('fr.take')}</button>
          {:else if choices(r).length === 2}
            <label class="switch"><input type="checkbox" role="switch" checked={isOn(r.mode)} disabled={busy} onclick={(e) => { e.preventDefault(); set(r, isOn(r.mode) ? 'off' : 'on'); }} aria-label={label(r)} /> {t(`fr.m.${r.mode}` as MessageKey)}</label>
          {:else if choices(r).length > 2}
            <select value={chosen(r.mode)} disabled={busy} aria-label={label(r)} onchange={(e) => { const want = e.currentTarget.value; e.currentTarget.value = chosen(r.mode); set(r, want); }}>
              {#each choices(r) as c (c)}<option value={c}>{t(`fr.m.${c}` as MessageKey)}</option>{/each}
            </select>
          {:else}<span class="muted">{t(`fr.m.${r.mode}` as MessageKey)}</span>{/if}
        </li>
      {/each}
    </ul>
  </section>
{/each}

{#if app.verdict}
  <form class="card row" onsubmit={(e) => { e.preventDefault(); const r = extra.find((x) => x.id === more); if (r) set(r, r.kind === 'filesystems' ? 'ro' : 'on'); }}>
    <label for="fr-more">{t('fr.more')}</label>
    <select id="fr-more" bind:value={more} disabled={busy}>
      <option value=""></option>
      {#each extra as r (r.id)}<option value={r.id}>{label(r)}{r.kind === 'filesystems' ? `, ${t('fr.m.ro')}` : ''}</option>{/each}
    </select>
    <button type="submit" class="btn" disabled={busy || !more}>{t('fr.give')}</button>
  </form>
{/if}

<ConfirmDialog plan={shown} {title} {body} verb={asking?.do === 'stop' ? t('fr.restart') : asking?.do === 'reset' ? t('fr.reset') : t('fr.give')} onconfirm={confirmed} oncancel={() => (asking = null)} />

<style>
  header, .row { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: center; }
  header { justify-content: space-between; align-items: flex-start; margin-bottom: var(--space-3); }
  h1 { font-size: 22px; overflow-wrap: anywhere; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  p, li, label, select { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 2px 0; }
  ul { margin: var(--space-1) 0; padding-inline-start: var(--space-4); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); min-width: 0; }
  .gained { border-color: var(--warn); }
  .muted { color: var(--text-muted); font-size: 12px; }
  .well { color: var(--ok); }
  .some, .files { color: var(--warn); }
  .none { color: var(--crit); }
  .note { border-inline-start: 3px solid var(--warn); padding: var(--space-1) var(--space-3); margin: var(--space-2) 0; }
  .rights { list-style: none; padding: 0; margin: 0; }
  .rights > li { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); justify-content: space-between; align-items: center; padding: var(--space-2) 0; border-bottom: 1px solid var(--border); }
  .rights > li:last-child { border-bottom: 0; }
  .rights > li > div { display: grid; gap: 2px; flex: 1 1 20em; min-width: 0; }
  .off strong { font-weight: 400; color: var(--text-muted); }
  .switch { display: flex; gap: var(--space-2); align-items: center; }
  select { font: inherit; font-size: 13px; color: var(--text); background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); max-width: 100%; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
