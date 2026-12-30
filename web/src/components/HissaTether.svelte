<script lang="ts">
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { networkLabel, type HissaProfile, type SavedNetwork } from '../lib/hissa';
  import { t, type MessageKey } from '../lib/i18n';
  import { toast } from '../lib/toast.svelte';

  // Asked once for a network that looks like a phone's hotspot
  // (docs/specs/hissa-tabib.md, Phase 10).
  let { network, profiles, onanswer }: { network: SavedNetwork; profiles: HissaProfile[]; onanswer: (n: SavedNetwork) => void } = $props();

  let chosen = $state<string | null>(null);
  let busy = $state(false);
  const profile = $derived(chosen ?? String(network.profile_id));

  async function answer(hotspot: boolean): Promise<void> {
    busy = true;
    try {
      const body = hotspot ? { hotspot, profile_id: Number(profile) } : { hotspot };
      onanswer((await api<{ network: SavedNetwork }>(`/hissa/networks/${network.id}`, { method: 'PUT', body: JSON.stringify(body) })).network);
    } catch (err) {
      toast(failure(err, 'hissaask.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }
</script>

<section aria-labelledby="hissa-hotspot">
  <h2 id="hissa-hotspot">{t('hissaask.title')}</h2>
  <p>{t(`hissaask.${network.hotspot}` as MessageKey, { name: networkLabel(network) })}</p>
  <p class="muted">{t('hissaask.body')}</p>
  <div>
    <label>
      {t('hissaask.profile')}
      <select value={profile} disabled={busy} onchange={(e) => (chosen = e.currentTarget.value)}>
        <option value="0">{t('hissaask.none')}</option>
        {#each profiles as p (p.id)}<option value={String(p.id)}>{p.name}</option>{/each}
      </select>
    </label>
    <button type="button" disabled={busy} onclick={() => void answer(true)}>{t('hissaask.yes')}</button>
    <button type="button" disabled={busy} onclick={() => void answer(false)}>{t('hissaask.no')}</button>
  </div>
</section>

<style>
  section {
    background: var(--surface);
    border: 1px solid var(--accent);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-top: var(--space-4);
  }
  h2 {
    margin: 0 0 var(--space-2);
    font-size: 1rem;
  }
  p {
    margin: var(--space-1) 0;
  }
  .muted {
    color: var(--text-muted);
  }
  div {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
    margin-top: var(--space-3);
    font-size: 13px;
  }
  button,
  select {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  button {
    cursor: pointer;
  }
</style>
