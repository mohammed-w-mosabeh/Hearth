<script lang="ts">
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { locale, t } from '../../lib/i18n';
  import { sky, type Look } from '../../lib/look';

  // Clock, note and weather. All are off until they are turned on.
  let { cards }: { cards: Look['cards'] } = $props();

  interface Now {
    temperature: number;
    code: number;
    day: boolean;
    high: number;
    low: number;
    time: number;
  }
  let now = $state(new Date());
  let weather = $state.raw<{ now: Now; failed: boolean } | null>(null);
  let error = $state('');
  const place = $derived(cards.weather);

  $effect(() => {
    if (!cards.clock) return;
    const timer = setInterval(() => (now = new Date()), 1000);
    return () => clearInterval(timer);
  });

  $effect(() => {
    if (!place) return;
    const ask = (): void =>
      void api<{ now: Now; failed: boolean }>('/launcher/weather')
        .then((r) => {
          weather = r;
          error = '';
        })
        .catch((err: unknown) => (error = failure(err, 'action.failed')));
    ask();
    const timer = setInterval(() => document.visibilityState === 'visible' && ask(), 30 * 60_000);
    return () => clearInterval(timer);
  });

  const degrees = (n: number): string => `${Math.round(n).toLocaleString(locale())}°${place?.fahrenheit ? 'F' : 'C'}`;
</script>

<section class="cards" aria-label={t('launch.l.cards')}>
  {#if cards.clock}
    <div class="card">
      <time class="big" datetime={now.toISOString()}>{now.toLocaleTimeString(locale(), { timeStyle: 'short' })}</time>
      <span class="l-muted">{now.toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long' })}</span>
    </div>
  {/if}
  {#if place}
    <div class="card">
      {#if weather}
        <span class="l-row"><span class="big"><bdi>{degrees(weather.now.temperature)}</bdi></span> <span>{t(`launch.w.${sky(weather.now.code)}`)}</span></span>
        <span class="l-muted">{t('launch.w.range', { high: degrees(weather.now.high), low: degrees(weather.now.low) })}</span>
      {:else if !error}<span class="l-muted">{t('lazy.loading')}</span>{/if}
      <span class="l-muted"><bdi>{place.name}</bdi></span>
      {#if weather?.failed || error}<span class="l-warn">{weather ? t('launch.w.old', { when: new Date(weather.now.time).toLocaleTimeString(locale(), { timeStyle: 'short' }) }) : error}</span>{/if}
      <a href="https://open-meteo.com/" target="_blank" rel="noopener noreferrer">{t('launch.w.source')}</a>
    </div>
  {/if}
  {#if cards.note}<div class="card note" dir="auto">{cards.note}</div>{/if}
</section>

<style>
  .cards {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }
  .card {
    display: grid;
    align-content: start;
    gap: var(--space-1);
    flex: 0 1 auto;
    min-width: 180px;
    max-width: min(100%, 420px);
    padding: var(--space-3) var(--space-4);
    font-size: 13px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
  }
  .big {
    font-size: 24px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .note {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  a {
    color: var(--text-muted);
    font-size: 12px;
  }
</style>
