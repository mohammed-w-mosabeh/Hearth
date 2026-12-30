<script lang="ts">
  import { t } from '../../lib/i18n';
  import type { Params } from '../../lib/actions';
  import { nameFor, type View } from '../../lib/shares';

  // The form for a new shared folder. What may be shared is decided by Hearth
  // (internal/samba/folder.go), not here.
  let { view, onshare }: { view: View; onshare: (name: string, params: Params) => void } = $props();

  let path = $state('');
  let typed = $state<string | null>(null);
  let comment = $state('');
  let write = $state(false);
  let others = $state<Record<string, string>>({});

  const name = $derived(typed ?? nameFor(path));
  const people = $derived(view.accounts.filter((a) => a !== view.me.user));

  function send(): void {
    const list = Object.entries(others).filter(([, m]) => m).map(([n, m]) => `${n}:${m}`).join(',');
    onshare(name.trim(), { path: path.trim(), write: write ? 'yes' : 'no', ...(comment.trim() ? { comment: comment.trim() } : {}), ...(list ? { others: list } : {}) });
  }
</script>

<form class="card" aria-labelledby="sh-new" onsubmit={(e) => { e.preventDefault(); send(); }}>
  <h2 id="sh-new">{t('sh.new')}</h2>
  <label>{t('sh.folder')}
    <input list="sh-folders" dir="ltr" autocomplete="off" spellcheck="false" maxlength="4096" bind:value={path} aria-describedby="sh-rules" />
  </label>
  <datalist id="sh-folders">{#each view.folders as f (f)}<option value={f}></option>{/each}</datalist>
  <p id="sh-rules" class="muted">{t('sh.rules')}</p>
  <label>{t('sh.name')} <input dir="ltr" autocomplete="off" spellcheck="false" maxlength="40" value={name} oninput={(e) => (typed = e.currentTarget.value)} /></label>
  <label>{t('sh.comment')} <input autocomplete="off" maxlength="100" bind:value={comment} /></label>
  <fieldset>
    <legend>{t('sh.who')}</legend>
    <label class="check"><input type="checkbox" bind:checked={write} /> {t('sh.meWrite', { user: view.me.user })}</label>
    {#each people as p (p)}
      <label><bdi>{p}</bdi>
        <select value={others[p] ?? ''} onchange={(e) => (others[p] = e.currentTarget.value)}>
          <option value="">{t('sh.m.none')}</option><option value="read">{t('sh.m.read')}</option><option value="full">{t('sh.m.full')}</option>
        </select>
      </label>
    {/each}
    <p class="muted">{t('sh.noGuests')}</p>
  </fieldset>
  <button type="submit" class="btn primary" disabled={!path.trim() || !name.trim()}>{t('sh.create')}</button>
</form>

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin: 0 0 var(--space-3); display: grid; gap: var(--space-2); justify-items: start; min-width: 0; }
  h2 { font-size: 15px; margin: 0; }
  label { font-size: 13px; display: grid; gap: 2px; inline-size: 100%; max-inline-size: 32rem; }
  .check { display: flex; gap: var(--space-2); align-items: center; }
  fieldset { border: 0; padding: 0; margin: 0; display: grid; gap: var(--space-1); inline-size: 100%; min-inline-size: 0; }
  legend { font-size: 13px; font-weight: 600; padding: 0; margin-bottom: var(--space-1); }
  .muted { color: var(--text-muted); font-size: 12px; margin: 0; max-width: 75ch; }
  input:not([type='checkbox']), select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border-strong, var(--border)); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); inline-size: 100%; box-sizing: border-box; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
