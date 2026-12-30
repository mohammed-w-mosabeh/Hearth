<script lang="ts">
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { locale, t } from '../lib/i18n';
  import { deferTitle, downloadName, freeable, stateLabel, type Deferred, type DeferredReply } from '../lib/hissa';
  import { toast } from '../lib/toast.svelte';

  // What waits for an unmetered network (docs/specs/hissa-tabib.md, Phase 8).
  // tick changes when the list did; allow lets a source through until the
  // network disconnects.
  let { tick, busy, allow }: { tick: number; busy: boolean; allow: (keys: string[]) => Promise<void> } = $props();

  let reply = $state.raw<DeferredReply | null>(null);
  let failed = $state('');
  let working = $state(false);

  const waiting = $derived(reply?.rows.filter((r) => r.state === 'waiting' || r.state === 'running') ?? []);
  const downloads = $derived(waiting.filter((r) => r.source === 'docker'));
  const others = $derived(waiting.filter((r) => r.source === 'flatpak' || r.source === 'sayl'));
  const past = $derived(reply?.rows.filter((r) => r.state !== 'waiting' && r.state !== 'running').slice(0, 10) ?? []);

  async function load(): Promise<void> {
    try {
      reply = await api<DeferredReply>('/hissa/deferred');
      failed = '';
    } catch (err) {
      failed = failure(err, 'hissa.error');
    }
  }
  $effect(() => {
    void tick;
    void load();
  });

  async function send(path: string, method: string, body?: object): Promise<void> {
    working = true;
    try {
      await api<unknown>(`/hissa/deferred${path}`, { method, ...(body ? { body: JSON.stringify(body) } : {}) });
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    } finally {
      working = false;
      await load();
    }
  }
  const now = (d: Deferred): Promise<void> => send(`/${d.id}/run`, 'POST');
  const cancel = (d: Deferred): Promise<void> => send(`/${d.id}`, 'DELETE');
</script>

<section class="card" aria-labelledby="hissa-defer">
  <h2 id="hissa-defer">{t('hissa.defer.title')}</h2>
  {#if failed}<p class="error" role="alert">{failed}</p>{/if}
  {#if reply}
    <p class="muted">{t(reply.active ? 'hissa.defer.active' : 'hissa.defer.idle')}</p>
    <ul>
      {#each reply.sources.filter((s) => s.state !== 'none') as s (s.source)}
        {@const keys = freeable(s)}
        <li>
          <span class="who">{t(deferTitle(s.source))} <span class="muted">· {t(stateLabel(s.state))}</span></span>
          {#if keys.length > 0}
            <button type="button" disabled={busy || working} aria-label="{t('hissa.ask.once')}: {t(deferTitle(s.source))}" onclick={() => void allow(keys)}
              >{t('hissa.ask.once')}</button
            >
          {/if}
        </li>
      {/each}
      {#each others as d (d.id)}
        <li><span class="who">{t(deferTitle(d.source))} <span class="muted">· {t(stateLabel(d.state))}</span></span></li>
      {/each}
      {#each downloads as d (d.id)}
        <li>
          <span class="who"><bdi class="mono">{downloadName(d)}</bdi> <span class="muted">· {t(stateLabel(d.state))}</span></span>
          {#if d.state === 'waiting'}
            <button type="button" disabled={working} aria-label="{t('hissa.defer.now')}: {downloadName(d)}" onclick={() => void now(d)}
              >{t('hissa.defer.now')}</button
            >
            <button type="button" disabled={working} aria-label="{t('hissa.defer.cancel')}: {downloadName(d)}" onclick={() => void cancel(d)}
              >{t('hissa.defer.cancel')}</button
            >
          {/if}
        </li>
      {/each}
    </ul>
    <label class="opt">
      <input
        type="checkbox"
        checked={reply.flatpak_after}
        disabled={working}
        onchange={(e) => void send('', 'PUT', { flatpak_after: e.currentTarget.checked })}
      />
      {t('hissa.defer.flatpak')}
    </label>
    {#if past.length > 0}
      <details>
        <summary>{t('hissa.defer.past')}</summary>
        <ul>
          {#each past as d (d.id)}
            <li>
              <span class="who">
                {#if d.source === 'docker'}<bdi class="mono">{downloadName(d)}</bdi>{:else}{t(deferTitle(d.source))}{/if}
                <span class="muted">· {t(stateLabel(d.state))}{d.released_at ? ` · ${new Date(d.released_at).toLocaleString(locale())}` : ''}</span>
                {#if d.error}<br /><span class="error">{d.error}</span>{/if}
              </span>
              {#if d.state === 'failed' && d.source === 'docker'}
                <button type="button" disabled={working} aria-label="{t('hissa.defer.again')}: {downloadName(d)}" onclick={() => void now(d)}
                  >{t('hissa.defer.again')}</button
                >
              {/if}
            </li>
          {/each}
        </ul>
      </details>
    {/if}
  {/if}
</section>

<style>
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-top: var(--space-4);
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-1) 0;
  }
  h2 {
    margin: 0 0 var(--space-2);
    font-size: 1rem;
  }
  .muted {
    color: var(--text-muted);
  }
  .error {
    color: var(--crit);
  }
  button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
    cursor: pointer;
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .who {
    flex: 1 1 14rem;
    overflow-wrap: anywhere;
  }
  .opt {
    display: flex;
    gap: var(--space-2);
    align-items: center;
  }
</style>
