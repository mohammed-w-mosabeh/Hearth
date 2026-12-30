<script lang="ts">
  import { preview, reasonKey, run, type Plan } from '../../lib/actions';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import ConfirmDialog from '../ConfirmDialog.svelte';

  // restic and rclone come from Debian's own packages.
  let { name, ondone }: { name: string; ondone: () => void } = $props();

  let plan = $state.raw<Plan | null>(null);
  let failed = $state('');

  async function ask(): Promise<void> {
    failed = '';
    try {
      const p = await preview('package', 'install', name);
      if (p.items.length > 0) plan = p;
      else failed = t(reasonKey(p.blocked[0]?.reason ?? 'error'), { user: '', detail: '' });
    } catch (err) {
      failed = failure(err, 'action.failed');
    }
  }
  async function install(typed: string): Promise<void> {
    const p = plan;
    plan = null;
    if (!p) return;
    try {
      const r = await run('package', 'install', name, {}, p.token, typed);
      if (r.failed[0]) failed = r.failed[0].detail ?? t(reasonKey(r.failed[0].reason), { user: '', detail: '' });
    } catch (err) {
      failed = failure(err, 'action.failed');
    }
    ondone();
  }
</script>

<div class="card" role="note">
  <p>{t('fb.missing', { name })}</p>
  <button type="button" class="btn" onclick={ask}>{t('fb.install', { name })}</button>
  {#if failed}<p class="bad" role="alert">{failed}</p>{/if}
</div>
<ConfirmDialog {plan} title={t('fb.install', { name })} verb={t('fb.install', { name })} onconfirm={(typed) => void install(typed)} oncancel={() => (plan = null)} />

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); }
  p { font-size: 13px; margin: var(--space-1) 0; overflow-wrap: anywhere; }
  .bad { color: var(--crit); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
</style>
