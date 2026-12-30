<script lang="ts">
  import { untrack } from 'svelte';
  import { t, type MessageKey } from '../../lib/i18n';
  import { daysLeft, firstGroups, type Client, type View, type Wish } from '../../lib/mcp';

  // What a client may see, for a new one or an old one.
  let { view, client = null, busy, onsave, oncancel }: { view: View; client?: Client | null; busy: boolean; onsave: (w: Wish) => void; oncancel?: (() => void) | undefined } = $props();

  const first = untrack(() => client);
  let kind = $state(first?.kind ?? 'claude-code');
  let name = $state(first?.name ?? '');
  let groups = $state<string[]>(first?.groups ?? untrack(() => firstGroups(view.groups)));
  let here = $state(first?.local ?? false);
  let real = $state(first?.real ?? false);
  let days = $state(first ? daysLeft(first, Date.now()) : 90);

  const k = $derived(view.kinds.find((x) => x.id === kind));
  const local = $derived(k?.goes === 'stays' || (k?.goes === 'depends' && here));
  const shown = $derived(name.trim() || t(`ai.k.${kind}` as MessageKey));
  const ok = $derived(groups.length > 0 && Number.isInteger(days) && days >= 1 && days <= view.max_days);
  const uid = $props.id();

  function save(e: SubmitEvent): void {
    e.preventDefault();
    if (ok) onsave({ name: shown, kind, groups, local, real: local && real, days });
  }
</script>

<form onsubmit={save}>
  <div class="row">
    {#if !client}
      <label>{t('ai.program')}
        <select bind:value={kind}>
          {#each view.kinds as x (x.id)}<option value={x.id}>{t(`ai.k.${x.id}` as MessageKey)}</option>{/each}
        </select>
      </label>
    {/if}
    <label>{t('ai.name')} <input bind:value={name} maxlength="60" placeholder={shown} autocomplete="off" /></label>
    <label>{t('ai.days')} <input type="number" min="1" max={view.max_days} bind:value={days} /></label>
  </div>

  <p class={local ? 'ok' : 'warn'}><span aria-hidden="true">{local ? '●' : '▲'}</span> {t(local ? 'ai.goes.stays' : (`ai.goes.${k?.goes ?? 'depends'}` as MessageKey), { company: k?.company ?? '' })}</p>
  {#if k?.goes === 'depends'}<label class="check"><input type="checkbox" bind:checked={here} /> {t('ai.here')}</label>{/if}

  <fieldset>
    <legend>{t('ai.may')}</legend>
    {#each view.groups as g (g)}
      <label class="check"><input type="checkbox" bind:group={groups} value={g} aria-describedby="{uid}-{g}" />
        <span>{t(`ai.g.${g}` as MessageKey)} <span class="muted" id="{uid}-{g}">{t(`ai.g.${g}Body` as MessageKey)}</span></span></label>
    {/each}
  </fieldset>

  <fieldset>
    <legend>{t('ai.names')}</legend>
    <label class="check"><input type="radio" name="{uid}-real" checked={!(local && real)} onchange={() => (real = false)} /> <span>{t('ai.placeholders')} <span class="muted">{t('ai.placeholdersBody')}</span></span></label>
    <label class="check"><input type="radio" name="{uid}-real" checked={local && real} disabled={!local} onchange={() => (real = true)} /> <span>{t('ai.real')} <span class="muted">{t(local ? 'ai.realBody' : 'ai.realNo')}</span></span></label>
    <p class="muted">{t('ai.secrets')}</p>
  </fieldset>

  <div class="row">
    <button type="submit" class="btn main" disabled={busy || !ok}>{t(client ? 'ai.save' : 'ai.add')}</button>
    {#if oncancel}<button type="button" class="btn" onclick={oncancel}>{t('ai.cancel')}</button>{/if}
  </div>
</form>

<style>
  form { display: grid; gap: var(--space-3); }
  .row { display: flex; flex-wrap: wrap; gap: var(--space-2) var(--space-3); align-items: end; }
  label { display: grid; gap: 2px; font-size: 13px; }
  .check { display: flex; gap: var(--space-2); align-items: baseline; margin: 2px 0; }
  .check input { flex: none; }
  fieldset { border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-2) var(--space-3); margin: 0; min-width: 0; }
  legend, p { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: 0; max-width: 75ch; }
  input:not([type='checkbox'], [type='radio']), select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border-strong, var(--border)); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); min-width: 0; max-width: 100%; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.main { border-color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
