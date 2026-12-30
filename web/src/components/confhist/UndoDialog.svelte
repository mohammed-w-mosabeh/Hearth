<script lang="ts">
  import { preview as previewAction, run, type Plan } from '../../lib/actions';
  import { ApiError } from '../../lib/api';
  import { checkFailed, leftKey, plan, write, type Ask, type Preview } from '../../lib/confhist';
  import { failure } from '../../lib/errors';
  import { t, type MessageKey } from '../../lib/i18n';
  import { toast } from '../../lib/toast.svelte';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import Skeleton from '../Skeleton.svelte';
  import DiffView from './DiffView.svelte';

  // Shows the exact result of an undo, writes it once the user says so, and
  // then offers to reload what reads the files. Nothing reloads by itself.
  let { ask, onclose, ondone }: { ask: Ask; onclose: () => void; ondone: () => void } = $props();

  const OPEN = 3; // previews shown open; the rest open by hand
  let dialog: HTMLDialogElement;
  let view = $state.raw<Preview | null>(null);
  let failed = $state('');
  let check = $state.raw<string[] | null>(null);
  let busy = $state(false);
  let done = $state(false);
  let reloading = $state<{ unit: string; plan: Plan } | null>(null);
  let reloaded = $state.raw<string[]>([]);

  async function load(): Promise<void> {
    view = null;
    try {
      view = await plan(ask);
    } catch (err) {
      failed = failure(err, 'ch.error');
    }
  }

  $effect(() => {
    dialog.showModal();
    void load();
  });

  async function go(): Promise<void> {
    if (!view || busy) return;
    busy = true;
    failed = '';
    check = null;
    const [action, target, params] = write(ask, view.hash);
    try {
      const p = await previewAction('config', action, target, params);
      const r = await run('config', action, target, params, p.token);
      if (r.failed.length > 0) {
        failed = r.failed.map((f) => `${f.name}: ${f.detail ?? ''}`).join('\n');
      }
      done = r.done > 0;
      if (done) ondone();
    } catch (err) {
      check = err instanceof ApiError ? checkFailed(err.message) : null;
      if (!check) {
        failed = failure(err, 'action.failed');
        if (err instanceof ApiError && err.status === 409) await load(); // it changed: show what it would do now
      }
    } finally {
      busy = false;
    }
  }

  async function askReload(unit: string): Promise<void> {
    try {
      reloading = { unit, plan: await previewAction('unit', 'reload', `system/${unit}`) };
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }

  async function reload(typed: string): Promise<void> {
    const r = reloading;
    reloading = null;
    if (!r) return;
    try {
      const res = await run('unit', 'reload', `system/${r.unit}`, {}, r.plan.token, typed);
      if (res.done > 0) reloaded = [...reloaded, r.unit];
      else toast(t('ch.reloadFailed', { unit: r.unit, why: res.failed[0]?.detail ?? '' }), { tone: 'error' });
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="ch-undo" {onclose}>
  <h2 id="ch-undo">{done ? t('ch.doneTitle') : 'merge' in ask ? t(ask.keep === 'mine' ? 'ch.keepMine' : 'ch.takePackage') : t('ch.undoTitle')}</h2>
  {#if failed}<p class="error" role="alert">{failed}</p>{/if}
  {#if done && view}
    <p role="status">{t('ch.done')}</p>
    {#if view.units.length > 0}
      <p>{t('ch.reloadIntro')}</p>
      <ul>
        {#each view.units as u (u.name)}
          <li class="row">
            <code>{u.name}</code>
            {#if reloaded.includes(u.name)}<span class="ok">✓ {t('ch.reloaded')}</span>
            {:else}<button type="button" class="btn" onclick={() => askReload(u.name)}>{t('ch.reload', { unit: u.name })}</button>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  {:else if view}
    {#if view.steps.length === 0}
      <p>{t('ch.nothing')}</p>
    {:else}
      <p>{t('ch.undoIntro', { n: view.steps.length })}</p>
      {#each view.steps as s, i (s.id)}
        <details open={i < OPEN}>
          <summary><span class="op">{t(`ch.op.${s.op}` as MessageKey)}</span> <bdi dir="ltr">/etc/{s.path}</bdi></summary>
          <DiffView detail={s} was={t('ch.now')} is={t('ch.after')} />
        </details>
      {/each}
    {/if}
    {#if view.left.length > 0}
      <h3>{t('ch.leftTitle', { n: view.left.length })}</h3>
      <ul>
        {#each view.left as l (l.id)}<li><bdi dir="ltr"><code>/etc/{l.path}</code></bdi> <span class="muted">{t(leftKey(l.reason, l.why))}</span></li>{/each}
      </ul>
    {/if}
    {#if view.checks.length > 0 && view.steps.length > 0}<p class="muted">{t('ch.checks', { names: view.checks.join(', ') })}</p>{/if}
    {#if check}
      <div class="refused" role="alert">
        <p>{t('ch.refused', { name: check[0] ?? '' })}</p>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
        <pre tabindex="0" dir="ltr">{check.slice(1).join('\n')}</pre>
      </div>
    {/if}
  {:else if !failed}
    <Skeleton label={t('ch.loading')} rows={3} />
  {/if}
  <div class="buttons">
    <button type="button" class="btn" onclick={() => dialog.close()}>{done || view?.steps.length === 0 ? t('ch.close') : t('confirm.cancel')}</button>
    {#if !done && view && view.steps.length > 0}
      <button type="button" class="btn danger" disabled={busy} onclick={go}>{busy ? t('ch.writing') : t('ch.write', { n: view.steps.length })}</button>
    {/if}
  </div>
</dialog>

<ConfirmDialog plan={reloading?.plan ?? null} title={t('ch.reload', { unit: reloading?.unit ?? '' })} verb={t('ch.reloadVerb')} body={t('ch.reloadBody')} onconfirm={reload} oncancel={() => (reloading = null)} />

<style>
  dialog {
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-4) var(--space-5);
    width: min(860px, calc(100vw - 32px));
    max-height: calc(100vh - 48px);
    overflow: auto;
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  h2 {
    font-size: 17px;
    margin: 0 0 var(--space-2);
  }
  h3 {
    font-size: 14px;
    margin: var(--space-3) 0 var(--space-1);
  }
  p,
  li,
  summary {
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  summary {
    cursor: pointer;
    padding: var(--space-1) 0;
  }
  summary bdi {
    font-family: var(--font-mono);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    align-items: center;
    padding: var(--space-1) 0;
  }
  .op,
  .muted {
    color: var(--text-muted);
  }
  .ok {
    color: var(--ok);
  }
  .error {
    color: var(--crit);
    white-space: pre-wrap;
  }
  .refused {
    border: 1px solid var(--crit);
    border-radius: var(--radius-s);
    padding: var(--space-2) var(--space-3);
    margin-top: var(--space-3);
  }
  .refused p {
    margin: 0;
  }
  .refused pre {
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 160px;
    overflow: auto;
    margin: var(--space-2) 0 0;
  }
  .buttons {
    display: flex;
    gap: var(--space-2);
    justify-content: flex-end;
    margin-top: var(--space-4);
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
  .btn.danger {
    border-color: var(--crit);
    color: var(--crit);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
