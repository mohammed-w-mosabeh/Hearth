<script lang="ts">
  import { failure } from '../../lib/errors';
  import { bytes } from '../../lib/format';
  import { t } from '../../lib/i18n';
  import { cves, news, type News } from '../../lib/updates';

  // What a newer version brings. Changelogs are other people's words: they are
  // shown as plain text, and an address is never a link (SECURITY S30).
  let { name, arch }: { name: string; arch: string } = $props();

  let got = $state.raw<News | null>(null);
  let failed = $state('');
  let busy = $state(false);

  async function load(opts: { anyway?: boolean; package?: boolean } = {}): Promise<void> {
    busy = true;
    failed = '';
    try {
      got = await news(name, arch, opts);
    } catch (err) {
      failed = failure(err, 'upd.newsError');
    } finally {
      busy = false;
    }
  }

  $effect(() => {
    void [name, arch];
    void load();
  });

  const ids = $derived(got ? cves([...got.news, ...got.entries]) : []);
</script>

<div class="news" aria-busy={busy}>
  {#if failed}<p class="error" role="alert">{failed}</p>{/if}
  {#if !got}
    {#if busy}<p class="muted" role="status">{t('upd.newsLoading')}</p>{/if}
  {:else}
    {#if got.skipped}
      <p role="status">{t(got.skipped === 'metered' ? 'upd.newsMetered' : 'upd.newsOffline')}</p>
      <button type="button" class="btn" disabled={busy} onclick={() => load({ anyway: true })}>{t(got.skipped === 'metered' ? 'upd.fetchAnyway' : 'upd.tryAgain')}</button>
    {:else if got.from === ''}
      <p role="status">{t('upd.newsNone')}</p>
      {#if got.homepage}<p>{t('upd.homepage')} <bdi dir="ltr">{got.homepage}</bdi></p>{/if}
    {/if}
    {#if ids.length > 0}<p>{t('upd.cves')} {#each ids as c (c)}<bdi class="chip sec" dir="ltr">{c}</bdi>{/each}</p>{/if}
    {#if got.news.length > 0}
      <h4>{t('upd.readFirst')}</h4>
      {#each got.news as e, i (i)}<pre dir="ltr">{e.text}</pre>{/each}
    {/if}
    {#each got.entries as e, i (i)}
      <h4><bdi dir="ltr">{e.version}</bdi> <span class="muted">{[e.date, e.urgency].filter(Boolean).join(' · ')}</span></h4>
      <pre dir="ltr">{e.text}</pre>
    {/each}
    {#if got.more}<p class="muted">{t('upd.newsMore')}</p>{/if}
    {#if !got.skipped && got.from !== 'package'}
      <button type="button" class="btn" disabled={busy} onclick={() => load({ package: true, anyway: true })}>{got.size > 0 ? t('upd.fromPackageSize', { size: bytes(got.size) }) : t('upd.fromPackage')}</button>
    {/if}
  {/if}
</div>

<style>
  .news {
    border-inline-start: 2px solid var(--border);
    padding-inline-start: var(--space-3);
    margin: var(--space-2) 0;
    font-size: 13px;
    min-width: 0;
  }
  h4 {
    font-size: 13px;
    margin: var(--space-2) 0 var(--space-1);
  }
  p {
    margin: var(--space-1) 0;
    overflow-wrap: anywhere;
  }
  pre {
    font-family: var(--font-mono);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    margin: 0;
  }
  .muted {
    color: var(--text-muted);
    font-size: 12px;
    font-weight: 400;
  }
  .error {
    color: var(--crit);
  }
  .chip {
    display: inline-block;
    font-size: 11px;
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 var(--space-2);
    margin-inline-end: var(--space-1);
  }
  .chip.sec {
    border-color: var(--crit);
  }
  .btn {
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: 2px var(--space-2);
    cursor: pointer;
    margin-top: var(--space-1);
  }
  .btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
