<script lang="ts">
  import StatusMark from '../StatusMark.svelte';
  import { exact, titled, type Held, type PastPlan } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';

  let { held, past, busy, onrestore }: { held: Held[]; past: PastPlan[]; busy: boolean; onrestore: (h: Held) => void } = $props();
  // The time is read for each row: one held after the page opened would
  // otherwise be more than its whole time away.
  const left = (h: Held): string => t('fusha.held.left', { n: Math.max(0, Math.ceil((Date.parse(h.until) - Date.now()) / 3_600_000)) });
</script>

<section class="card">
  <h2>{t('fusha.held.title')}</h2>
  <p class="muted">{t('fusha.held.about')}</p>
  <ul class="rows">
    {#each held as h (h.id)}
      <li>
        <span class="who"><b>{h.title}</b> <span class="muted">{left(h)}</span><span class="muted mono path" dir="ltr">{h.path}</span></span>
        <span class="size"><bdi title={exact(h.bytes)}>{data(h.bytes)}</bdi> <button type="button" disabled={busy} aria-label={t('fusha.restore.for', { name: h.title })} onclick={() => onrestore(h)}>{t('fusha.restore')}</button></span>
      </li>
    {:else}
      <li class="muted">{t('fusha.held.none')}</li>
    {/each}
  </ul>
</section>
{#each past as p (p.id)}
  <section class="card">
    <h2>{new Date(p.at).toLocaleString(locale())} <span class="muted">{t(`fusha.plan.${p.status}` as MessageKey)} · {data(p.freed)}</span></h2>
    <ul class="rows">
      {#each p.steps as s, i (i)}
        <li>
          <span class="who"><StatusMark kind={s.status === 'done' || s.status === 'expired' ? 'ok' : s.status === 'failed' ? 'failed' : 'stopped'} label="" /> {titled(s)} <span class="muted">{t(`fusha.step.${s.status ?? 'pending'}` as MessageKey)}{#if s.error}&nbsp;· {t(`fusha.refuse.${s.error}` as MessageKey)}{/if}</span></span>
          <span class="size" title={exact(s.bytes)}>{data(s.bytes)}</span>
        </li>
      {/each}
    </ul>
  </section>
{/each}
