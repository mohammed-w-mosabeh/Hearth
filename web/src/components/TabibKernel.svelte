<script lang="ts">
  import type { Plan } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { t } from '../lib/i18n';
  import { findingKey, probeKey, type KernelWatch, type TabibLive } from '../lib/tabib';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';
  import ConfirmDialog from './ConfirmDialog.svelte';

  // Kernel regression watch (docs/specs/hissa-tabib.md, Phase 9). Nothing is
  // shown unless the running kernel broke something.
  let { live }: { live: Live } = $props();

  let k = $state.raw<KernelWatch | null>(null);
  let plan = $state.raw<Plan | null>(null);
  let sending = $state(false);

  async function load(): Promise<void> {
    try {
      k = await api<KernelWatch>('/tabib/kernel');
    } catch {
      // an extra: the page works without it
    }
  }
  $effect(() => {
    void load();
    return live.subscribe('tabib', (data) => {
      if ((data as TabibLive | null)?.kernel) void load();
    });
  });

  const words = (w: KernelWatch['worse'][number]): string => {
    const p = probeKey(w.probe);
    const f = findingKey(w.code);
    return `${p ? t(p) : w.probe}: ${f ? t(f, { subject: w.subject ?? '' }) : w.code}`;
  };

  async function send(path: string, body: object, done: string): Promise<void> {
    sending = true;
    try {
      await api(`/tabib/kernel/${path}`, { method: 'POST', body: JSON.stringify(body) });
      if (done) toast(done);
    } catch (err) {
      toast(failure(err, 'tabib.blocked.other'), { tone: 'error' });
    } finally {
      sending = false;
      await load();
    }
  }
</script>

{#if k && k.worse.length > 0}
  <section aria-labelledby="tabib-kernel">
    <h2 id="tabib-kernel">{t('tabib.kernel.title')}</h2>
    <p>{t('tabib.kernel.body', { previous: k.previous, kernel: k.kernel })}</p>
    <ul>
      {#each k.worse as w, i (i)}<li>{words(w)}</li>{/each}
    </ul>
    {#if k.installed}
      <button
        type="button"
        disabled={sending}
        onclick={() => (plan = { summary: '', items: [{ id: 'k', name: k?.previous ?? '' }], blocked: [], risk: 'reversible' })}
        >{t('tabib.kernel.once')}</button
      >
    {/if}
    <button type="button" disabled={sending} onclick={() => void send('dismiss', {}, '')}>{t('tabib.kernel.dismiss')}</button>
  </section>
{/if}

<ConfirmDialog
  {plan}
  title={t('tabib.kernel.once')}
  verb={t('tabib.kernel.once')}
  body={t('tabib.kernel.once_body')}
  onconfirm={() => {
    plan = null;
    void send('previous', { confirm: true }, t('tabib.kernel.done', { kernel: k?.previous ?? '' }));
  }}
  oncancel={() => (plan = null)}
/>

<style>
  section {
    background: var(--surface);
    border: 1px solid var(--warn);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-top: var(--space-4);
  }
  h2 {
    margin: 0 0 var(--space-2);
    font-size: 1rem;
  }
  p,
  li {
    overflow-wrap: anywhere;
  }
  button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
</style>
