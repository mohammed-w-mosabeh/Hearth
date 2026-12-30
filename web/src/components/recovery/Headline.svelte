<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import { api } from '../../lib/api';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import { rowsOf, type Recovery } from '../../lib/recovery';
  import { href } from '../../lib/router.svelte';

  // The one headline of Recovery (docs/specs/plus.md B), on Home and on top
  // of its pages. here: the page it is on, whose own row needs no link.
  // seen: whatever changes when it should be read again.
  let { here = '', seen = null }: { here?: string; seen?: unknown } = $props();

  const EVERY = 5 * 60 * 1000;
  let got = $state.raw<Recovery | null>(null);
  let failed = $state(false);
  const list = $derived(got ? rowsOf(got, Date.now()) : []);
  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const mark = { ok: 'ok', warning: 'warning', unknown: 'stopped' } as const;

  function load(): void {
    api<Recovery>('/recovery').then(
      (r) => ((got = r), (failed = false)),
      () => (failed = true),
    );
  }

  $effect(() => {
    void seen;
    load();
    const timer = setInterval(load, EVERY);
    return () => clearInterval(timer);
  });
</script>

<section class="recovery" aria-labelledby="recovery-title" data-testid="recovery">
  <h2 id="recovery-title">{t('rec.title')}</h2>
  {#if got}
    <ul>
      {#each list as r (r.route)}
        <li>
          <StatusMark kind={mark[r.tone]} label={t(`rec.tone.${r.tone}` as MessageKey)} />
          <span class="text">{t(`rec.${r.route}.${r.text}` as MessageKey, { time: r.at ? stamp(r.at) : '', n: r.n ?? 0 })}</span>
          {#if r.route !== here}<a class="button" href={href(r.route)}>{t(`rec.open.${r.route}` as MessageKey)}</a>{/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p role="status">{failed ? t('rec.failed') : t('rec.loading')}</p>
  {/if}
</section>

<style>
  .recovery {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-bottom: var(--space-3);
  }
  h2 {
    font-size: 15px;
    margin: 0 0 var(--space-2);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-1) 0;
  }
  .text {
    flex: 1 1 16rem;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .button {
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    text-decoration: none;
    font-size: 13px;
  }
  p {
    color: var(--text-muted);
    margin: 0;
  }
</style>
