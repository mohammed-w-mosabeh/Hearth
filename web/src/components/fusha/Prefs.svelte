<script lang="ts">
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import { toast } from '../../lib/toast.svelte';

  interface Prefs {
    hold_days: number;
    project_days: number;
    large_mb: number;
    nightly: boolean;
    auto_hold: boolean;
    show_metered: boolean;
    apt_mode: 'clean' | 'autoclean';
    journal_mb: number;
    journal_days: number;
    core_days: number;
    trash_days: number;
    docker_days: number;
    exclude: string[];
  }
  let p = $state<Prefs | null>(null);
  let busy = $state(false);
  let skip = $state('');
  let kept = $state.raw<{ id: number; path: string }[]>([]);
  const keeps = async (): Promise<void> => void (kept = (await api<{ items: typeof kept }>('/fusha/keep')).items);
  async function drop(id: number): Promise<void> {
    try {
      await api('/fusha/keep', { method: 'DELETE', body: JSON.stringify({ kept: id }) });
      await keeps();
    } catch (err) {
      toast(failure(err, 'fusha.failed'), { tone: 'error' });
    }
  }
  $effect(() => {
    keeps().catch((err: unknown) => toast(failure(err, 'fusha.failed'), { tone: 'error' }));
    api<Prefs>('/fusha/settings').then(
      (r) => {
        p = r;
        skip = r.exclude.join('\n');
      },
      (err: unknown) => toast(failure(err, 'fusha.failed'), { tone: 'error' }),
    );
  });
  async function save(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    busy = true;
    try {
      const exclude = skip.split('\n').map((s) => s.trim()).filter(Boolean);
      p = await api<Prefs>('/fusha/settings', { method: 'PUT', body: JSON.stringify({ ...p, exclude }) });
      toast(t('fusha.saved'));
    } catch (err) {
      toast(failure(err, 'fusha.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
</script>

{#if p}
  <form class="card" onsubmit={save}>
    <label>{t('fusha.set.hold')} <input type="number" min="1" max="30" required bind:value={p.hold_days} /></label>
    <label>{t('fusha.set.project')} <input type="number" min="1" max="365" required bind:value={p.project_days} /></label>
    <label>{t('fusha.set.large')} <input type="number" min="10" max="100000" required bind:value={p.large_mb} /></label>
    <label>{t('fusha.set.trash')} <input type="number" min="0" max="3650" required bind:value={p.trash_days} /></label>
    <label>{t('fusha.set.docker')} <input type="number" min="0" max="3650" required bind:value={p.docker_days} /></label>
    <label>{t('fusha.set.cores')} <input type="number" min="1" max="3650" required bind:value={p.core_days} /></label>
    <label>{t('fusha.set.journal')} <input type="number" min="100" max="4096" required bind:value={p.journal_mb} /></label>
    <label>{t('fusha.set.journal_days')} <input type="number" min="0" max="3650" required bind:value={p.journal_days} /></label>
    <label><input type="checkbox" checked={p.apt_mode === 'autoclean'} onchange={(e) => p && (p.apt_mode = e.currentTarget.checked ? 'autoclean' : 'clean')} /> {t('fusha.set.apt')}</label>
    <label><input type="checkbox" bind:checked={p.nightly} /> {t('fusha.set.nightly')}</label>
    <label><input type="checkbox" bind:checked={p.show_metered} /> {t('fusha.set.metered')}</label>
    <label><input type="checkbox" bind:checked={p.auto_hold} /> {t('fusha.set.auto')}</label>
    <label>{t('fusha.set.exclude')} <textarea rows="3" dir="ltr" class="mono" bind:value={skip}></textarea></label>
    <button type="submit" disabled={busy}>{t('fusha.set.save')}</button>
  </form>
{/if}
{#if kept.length > 0}
  <section class="card">
    <h2>{t('fusha.keep.title')}</h2>
    <ul class="rows">
      {#each kept as k (k.id)}
        <li><span class="who mono" dir="ltr">{k.path}</span><button type="button" aria-label={t('fusha.keep.end', { name: k.path })} onclick={() => drop(k.id)}>{t('fusha.keep.remove')}</button></li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  form {
    display: grid;
    gap: var(--space-3);
    justify-items: start;
  }
  textarea {
    display: block;
    width: min(480px, 80vw);
  }
</style>
