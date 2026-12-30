<script lang="ts" module>
  import type { HissaProfile, Limits, RuleAction, SavedNetwork } from '../lib/hissa';

  /** What the form edits: an app's rule in a profile, or a network's plan. */
  export type Target = { p: HissaProfile; key: string; name: string } | { n: SavedNetwork };
  export type RuleChange = { action: RuleAction } & Partial<Limits>;
</script>

<script lang="ts">
  import { networkLabel } from '../lib/hissa';
  import { t } from '../lib/i18n';

  let {
    target,
    busy,
    onrule,
    onplan,
    onclose,
  }: {
    target: Target | null;
    busy: boolean;
    onrule: (p: HissaProfile, key: string, change: RuleChange) => void;
    onplan: (n: SavedNetwork, capMB: number, startDay: number) => void;
    onclose: () => void;
  } = $props();

  let dialog = $state<HTMLDialogElement>();
  let action = $state<RuleAction>('allow');
  // An empty number field reads as null: no limit.
  let rate = $state<number | null>(null);
  let session = $state<number | null>(null);
  let day = $state<number | null>(null);
  let cycle = $state<number | null>(null);
  let start = $state<number | null>(1);

  const orNull = (v: number | undefined): number | null => v || null;

  $effect(() => {
    if (!target) {
      dialog?.close();
      return;
    }
    if ('n' in target) {
      cycle = orNull(target.n.cycle_cap_mb);
      start = target.n.cycle_start_day;
    } else {
      const { p, key } = target;
      const r = p.rules.find((x) => x.key === key);
      // Limits are for an app that may use the network.
      action = r?.action === 'throttle' ? 'throttle' : 'allow';
      rate = orNull(r?.rate_kb);
      session = orNull(r?.session_mb);
      day = orNull(r?.day_mb);
      cycle = orNull(r?.cycle_mb);
    }
    if (!dialog?.open) dialog?.showModal();
  });

  function save(): void {
    if (!target) return;
    if ('n' in target) {
      onplan(target.n, cycle ?? 0, start ?? 1);
      return;
    }
    onrule(target.p, target.key, {
      action,
      ...(action === 'throttle' && rate !== null ? { rate_kb: rate } : {}),
      session_mb: session ?? 0,
      day_mb: day ?? 0,
      cycle_mb: cycle ?? 0,
    });
  }
</script>

<dialog bind:this={dialog} aria-labelledby="hissa-limits-title" {onclose}>
  {#if target}
    <form
      method="dialog"
      onsubmit={(e) => {
        e.preventDefault();
        if (!busy) save();
      }}
    >
      {#if 'n' in target}
        <h2 id="hissa-limits-title">{t('hissa.plan.title', { name: networkLabel(target.n) })}</h2>
        <p class="muted">{t('hissa.plan.hint')}</p>
        <label>
          {t('hissa.plan.cap')}
          <input type="number" min="1" max="10000000" step="1" bind:value={cycle} />
        </label>
        <label>
          {t('hissa.plan.start')}
          <input type="number" min="1" max="31" step="1" required bind:value={start} />
        </label>
      {:else}
        <h2 id="hissa-limits-title">{t('hissa.limits.title', { name: target.name })}</h2>
        <p class="muted">{t('hissa.limits.hint', { profile: target.p.name })}</p>
        <label>
          {t('hissa.limits.speed')}
          <select bind:value={action}>
            <option value="allow">{t('hissa.limits.full')}</option>
            <option value="throttle">{t('hissa.action.throttle')}</option>
          </select>
        </label>
        {#if action === 'throttle'}
          <label>
            {t('hissa.limits.rate')}
            <input type="number" min="8" max="1000000" step="1" required bind:value={rate} />
          </label>
        {/if}
        <fieldset>
          <legend>{t('hissa.limits.caps')}</legend>
          <label>{t('hissa.period.session')} <input type="number" min="1" max="10000000" step="1" bind:value={session} /></label>
          <label>{t('hissa.period.day')} <input type="number" min="1" max="10000000" step="1" bind:value={day} /></label>
          <label>{t('hissa.period.cycle')} <input type="number" min="1" max="10000000" step="1" bind:value={cycle} /></label>
        </fieldset>
      {/if}
      <div class="row">
        <button type="button" onclick={() => dialog?.close()}>{t('confirm.cancel')}</button>
        <button type="submit" class="primary" disabled={busy}>{t('hissa.form.save')}</button>
      </div>
    </form>
  {/if}
</dialog>

<style>
  dialog {
    width: min(420px, calc(100vw - 32px));
    padding: var(--space-5);
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    box-shadow: var(--shadow);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 35%);
  }
  form {
    display: grid;
    gap: var(--space-3);
  }
  h2,
  p {
    margin: 0;
    font-size: 1rem;
    overflow-wrap: anywhere;
  }
  p {
    font-size: 13px;
  }
  .muted,
  label,
  legend {
    color: var(--text-muted);
  }
  label,
  fieldset {
    display: grid;
    gap: var(--space-1);
    font-size: 13px;
  }
  fieldset {
    gap: var(--space-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
  }
  .row {
    display: flex;
    justify-content: flex-end;
    gap: var(--space-2);
  }
  input,
  select,
  button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  button {
    cursor: pointer;
  }
  .primary {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
</style>
