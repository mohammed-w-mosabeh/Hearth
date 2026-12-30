<script lang="ts">
  import { onMount } from 'svelte';
  import { preview, reasonKey, run, type Plan } from '../../lib/actions';
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { ready, setupParams, type Ready, type Risk } from '../../lib/full';
  import { t, type MessageKey } from '../../lib/i18n';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import Skeleton from '../Skeleton.svelte';

  // The readiness check (docs/specs/plus.md C3): how, where, how large, what
  // is in a point and what is not, and every risk, before the first one.
  let { onclose, ondone }: { onclose: () => void; ondone: () => void } = $props();

  let dialog: HTMLDialogElement;
  let view = $state.raw<Ready | null>(null);
  let failed = $state('');
  let busy = $state(false);
  let auto = $state(true);
  let keep = $state(5);
  let place = $state('');
  let binds = $state.raw<Record<string, boolean>>({});
  let installing = $state.raw<Plan | null>(null);

  const places = $derived(view?.places ?? []);
  const bound = $derived((view?.parts ?? []).filter((p) => p.bind));
  const own = $derived((view?.parts ?? []).filter((p) => !p.bind));
  const possible = $derived(!!view && view.provider !== '' && view.missing === '');

  async function load(first = false): Promise<void> {
    busy = true;
    failed = '';
    try {
      const v = await ready(place, binds);
      view = v;
      place = v.place;
      binds = Object.fromEntries((v.parts ?? []).filter((p) => p.bind).map((p) => [p.path, p.include]));
      if (first) {
        auto = v.settings.on ? v.settings.auto : true;
        keep = v.settings.keep;
      }
    } catch (err) {
      failed = failure(err, 'rf.checkFailed');
    } finally {
      busy = false;
    }
  }
  onMount(() => {
    dialog.showModal();
    void load(true);
  });

  async function save(on: boolean): Promise<void> {
    busy = true;
    failed = '';
    try {
      await run('restore', 'full-setup', 'full', setupParams({ on, auto, keep, place, binds }));
      ondone();
      dialog.close();
    } catch (err) {
      failed = failure(err, 'action.failed');
      ondone();
    } finally {
      busy = false;
    }
  }

  async function askInstall(): Promise<void> {
    failed = '';
    try {
      const p = await preview('package', 'install', view?.missing ?? '');
      if (p.items.length > 0) installing = p;
      else failed = t(reasonKey(p.blocked[0]?.reason ?? 'error'), { user: '', detail: '' });
    } catch (err) {
      failed = failure(err, 'action.failed');
    }
  }
  async function install(typed: string): Promise<void> {
    const p = installing;
    installing = null;
    if (!p) return;
    busy = true;
    try {
      const r = await run('package', 'install', view?.missing ?? '', {}, p.token, typed);
      if (r.failed[0]) failed = r.failed[0].detail ?? t(reasonKey(r.failed[0].reason), { user: '', detail: '' });
    } catch (err) {
      failed = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
    if (!failed) await load();
  }

  const risk = (r: Risk): string => t(`rf.risk.${r.kind}` as MessageKey, { path: r.path ? `/${r.path.replace(/^\//, '')}` : '', size: bytes(r.size ?? 0) });
</script>

{#snippet paths(l: readonly string[])}
  <ul>{#each l as p (p)}<li><bdi dir="ltr">/{p}</bdi></li>{/each}</ul>
{/snippet}

<dialog bind:this={dialog} aria-labelledby="rf-setup" {onclose}>
  <form method="dialog" onsubmit={(e) => { e.preventDefault(); void save(true); }}>
    <h2 id="rf-setup">{t('rf.setupTitle')}</h2>
    {#if failed}<p class="error" role="alert">{failed}</p>{/if}
    {#if view}
      {@const v = view}
      <p>{t(`rf.why.${v.why}` as MessageKey)}</p>
      {#if v.missing}
        <p>{t('rf.missing', { name: v.missing })}</p>
        <button type="button" class="btn" disabled={busy} onclick={askInstall}>{t('rf.install', { name: v.missing })}</button>
      {:else if v.provider !== ''}
        {#if places.length > 0 && v.provider === 'copy'}
          <fieldset disabled={busy}>
            <legend>{t('rf.where')}</legend>
            {#each places as p (p.id)}
              <label><input type="radio" name="rf-place" value={p.id} checked={place === p.id} onchange={() => { place = p.id; void load(); }} /> <bdi dir="ltr">{p.at}</bdi> – {t('rf.placeFree', { free: bytes(p.free), total: bytes(p.total) })}{#if p.root}
                <span class="muted">{t('rf.placeRoot')}</span>{/if}</label>
            {/each}
          </fieldset>
        {/if}
        <p>{t(v.provider === 'copy' ? 'rf.sizes' : 'rf.sizesSnapshot', { first: bytes(v.first), later: bytes(v.later), after: bytes(v.after) })}</p>
        {#if !v.fits}<p class="error" role="alert">{t('rf.noRoom')}</p>{/if}
        {#if (v.risks ?? []).length > 0}
          <h3>{t('rf.risks')}</h3>
          <ul class="refused">{#each v.risks ?? [] as r, i (i)}<li>{risk(r)}</li>{/each}</ul>
        {/if}
        <h3>{t('rf.in')}</h3>
        <ul>{#each own as p (p.path)}<li><bdi dir="ltr">/{p.path}</bdi>{#if p.size > 0}
          <span class="muted">{bytes(p.size)}</span>{/if}</li>{/each}</ul>
        {#if bound.length > 0}
          <fieldset disabled={busy}>
            <legend>{t('rf.binds', { n: bound.length })}</legend>
            <p class="muted">{t('rf.bindsBody')}</p>
            {#each bound as p (p.path)}
              <label><input type="checkbox" checked={binds[p.path] ?? p.include} onchange={(e) => { binds = { ...binds, [p.path]: e.currentTarget.checked }; void load(); }} /> <bdi dir="ltr">/{p.path}</bdi>
                <span class="muted">{#if p.from}{t('rf.from', { path: p.from })}{/if}
                  {bytes(p.size)}</span></label>
            {/each}
          </fieldset>
        {/if}
        <h3>{t('rf.out')}</h3>
        <p>{t('rf.notMine')}</p>
        {#if (v.left ?? []).length > 0}{@render paths(v.left ?? [])}{/if}
        <details><summary>{t('rf.skipAll')}</summary>{@render paths(v.skip ?? [])}</details>
        {#if (v.docker.roots ?? []).length > 0}
          <h3>{t('rf.docker')}</h3>
          <p>{t('rf.dockerBody')}</p>
          <p class="muted">{t('rf.timeshift')} <q lang="en" dir="ltr">Docker and containerized systems are not supported. Running Timeshift on such systems will have unpredictable results.</q></p>
          {@render paths([...(v.docker.roots ?? []), ...(v.docker.mounts ?? [])])}
        {/if}
        <h3>{t('rf.when')}</h3>
        <label><input type="checkbox" bind:checked={auto} disabled={busy} /> {t('rf.auto')}</label>
        <p class="muted">{t('rf.autoBody')}</p>
        <label>{t('rf.keep')} <input type="number" min="1" max="20" required bind:value={keep} /></label>
        <p class="muted">{t('rf.keepBody')}</p>
        <p class="muted">{t('rf.menu')} {t('rp.password')}</p>
      {/if}
    {:else if !failed}
      <Skeleton label={t('rf.checking')} rows={5} />
    {/if}
    {#if busy && view}<p role="status">{t('rp.working')}</p>{/if}
    <div class="buttons">
      <button type="button" class="btn" onclick={() => dialog.close()}>{t('confirm.cancel')}</button>
      {#if view?.settings.on}<button type="button" class="btn" disabled={busy} onclick={() => save(false)}>{t('rf.turnOff')}</button>{/if}
      {#if possible}<button type="submit" class="btn primary" disabled={busy || !view?.fits}>{t(view?.settings.on ? 'rp.save' : 'rf.turnOn')}</button>{/if}
    </div>
  </form>
</dialog>
<ConfirmDialog plan={installing} title={t('rf.install', { name: view?.missing ?? '' })} verb={t('rf.install', { name: view?.missing ?? '' })} onconfirm={(typed) => void install(typed)} oncancel={() => (installing = null)} />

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
  p,
  li,
  label,
  legend,
  summary {
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  ul {
    margin: 0;
    padding-inline-start: var(--space-4);
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
  }
  .error {
    color: var(--crit);
  }
  .refused {
    border-inline-start: 3px solid var(--crit);
    padding-inline-start: var(--space-3);
  }
  label {
    display: block;
    margin-top: var(--space-2);
  }
  input:not([type="checkbox"], [type="radio"]) {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    justify-content: flex-end;
    margin-top: var(--space-3);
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
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .btn.primary {
    border-color: var(--accent);
    color: var(--accent);
  }
  fieldset {
    margin: var(--space-3) 0 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    min-width: 0;
  }
  legend {
    font-weight: 600;
  }
</style>
