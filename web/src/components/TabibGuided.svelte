<script lang="ts">
  import type { Plan } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { locale, t } from '../lib/i18n';
  import { guidedKey, isPicture, LOCAL_PROBES, mark, probeKey, statusKey, type GuidedReply, type TabibLive } from '../lib/tabib';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import StatusMark from './StatusMark.svelte';
  import TabibEvidence from './TabibEvidence.svelte';

  // The checks that need the user (docs/specs/hissa-tabib.md, Phase 6).
  // Each one says what will happen before it starts and what to do while
  // it runs; where only a person can tell, it asks.
  let { live, available, busy }: { live: Live; available: boolean; busy: boolean } = $props();

  let guided = $state.raw<GuidedReply | null>(null);
  let failed = $state('');
  let sending = $state(false);
  let sleep = $state.raw<Plan | null>(null);

  async function load(): Promise<void> {
    try {
      guided = await api<GuidedReply>('/tabib/guided');
      failed = '';
    } catch (err) {
      if (guided === null) failed = failure(err, 'tabib.error');
    }
  }

  $effect(() => {
    void load();
    return live.subscribe('tabib', (data) => {
      if ((data as TabibLive | null)?.guided) void load();
    });
  });
  const active = $derived(guided?.active ?? '');
  // The machine may have slept, and an update can be lost.
  $effect(() => {
    if (!active) return;
    const timer = setInterval(() => void load(), 2000);
    return () => clearInterval(timer);
  });

  async function send(path: string, body: object, words: 'tabib.start.failed' | 'tabib.answer.failed'): Promise<void> {
    sending = true;
    try {
      await api(`/tabib/guided/${path}`, { method: 'POST', body: JSON.stringify(body) });
    } catch (err) {
      toast(failure(err, words), { tone: 'error' });
    } finally {
      sending = false;
      await load();
    }
  }

  function start(probe: string): void {
    if (probe === 'sleep') {
      sleep = { summary: '', items: [{ id: 'sleep', name: t('tabib.probe.sleep') }], blocked: [], risk: 'reversible' };
      return;
    }
    void send(probe, {}, 'tabib.start.failed');
  }

  const text = (kind: 'do' | 'now' | 'ask', probe: string): string => {
    const k = guidedKey(kind, probe);
    return k ? t(k) : '';
  };
  const name = (probe: string): string => {
    const k = probeKey(probe);
    return k ? t(k) : probe;
  };
</script>

<section class="card" aria-labelledby="tabib-guided">
  <h2 id="tabib-guided">{t('tabib.guided')}</h2>
  <p class="muted">{t('tabib.guided.intro')}</p>
  {#if failed}<p class="muted" role="status">{failed}</p>{/if}
  <p class="now" role="status">{active ? text('now', active) : ''}</p>
  <ul>
    {#each guided?.probes ?? [] as g (g.probe)}
      <li>
        <div class="row">
          {#if g.status}<StatusMark kind={mark(g.status)} label={t(statusKey(g.status))} />{/if}
          <b>{name(g.probe)}</b>
          {#if g.status}<span class="muted" aria-hidden="true">{t(statusKey(g.status))}</span>{/if}
          <button
            type="button"
            class="btn"
            aria-label="{t(g.status ? 'tabib.again' : 'tabib.try')}: {name(g.probe)}"
            disabled={sending || busy || active !== '' || (!available && !LOCAL_PROBES.includes(g.probe))}
            onclick={() => start(g.probe)}
          >
            {t(active === g.probe ? 'tabib.running' : g.status ? 'tabib.again' : 'tabib.try')}
          </button>
        </div>
        <p class="muted">{text('do', g.probe)}</p>
        {#if active !== g.probe && g.evidence}
          {#if g.status === 'needs_user'}
            {#if g.probe === 'camera_frame' && isPicture(guided?.image)}
              <img src="data:image/jpeg;base64,{guided?.image}" alt={t('tabib.picture')} />
            {/if}
            {#if g.probe !== 'camera_frame' || guided?.image}
              <div class="ask" role="group" aria-label={text('ask', g.probe)}>
                <span>{text('ask', g.probe)}</span>
                <button type="button" class="btn" disabled={sending} onclick={() => void send(`${g.probe}/answer`, { works: true }, 'tabib.answer.failed')}>{t('reports.yes')}</button>
                <button type="button" class="btn" disabled={sending} onclick={() => void send(`${g.probe}/answer`, { works: false }, 'tabib.answer.failed')}>{t('reports.no')}</button>
              </div>
            {/if}
          {/if}
          <TabibEvidence evidence={g.evidence} />
          {#if g.at}<p class="muted small">{new Date(g.at).toLocaleString(locale())} · <span dir="ltr">{g.kernel}</span></p>{/if}
        {/if}
      </li>
    {/each}
  </ul>
</section>

<ConfirmDialog
  plan={sleep}
  title={t('tabib.sleep.title')}
  verb={t('tabib.sleep.verb')}
  body={t('tabib.sleep.body')}
  onconfirm={() => {
    sleep = null;
    void send('sleep', { confirm: true }, 'tabib.start.failed');
  }}
  oncancel={() => (sleep = null)}
/>

<style>
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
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
    overflow-wrap: anywhere;
  }
  .muted {
    color: var(--text-muted);
  }
  .small {
    font-size: 12px;
  }
  .now {
    font-weight: 600;
  }
  .now:empty {
    margin: 0;
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0;
    padding: 0;
  }
  li {
    border-top: 1px solid var(--border);
    padding: var(--space-2) 0;
  }
  .row,
  .ask {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--space-2);
  }
  .row .btn {
    margin-inline-start: auto;
  }
  img {
    display: block;
    max-width: 100%;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    margin: var(--space-2) 0;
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
    white-space: nowrap;
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
