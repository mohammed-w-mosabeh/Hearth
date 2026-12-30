<script lang="ts">
  import { cardApps, labelOf, shown, tone, why, type Card, type CardField, type CardState } from '../../lib/cards';
  import { latest, mergeStats, type Point, type Snapshot, type StatsMsg } from '../../lib/docker';
  import { api } from '../../lib/api';
  import { bytes, pct, rate } from '../../lib/format';
  import { locale, t } from '../../lib/i18n';
  import type { Service } from '../../lib/launch';
  import type { Live } from '../../lib/ws';

  // The numbers of one tile. Those that could not be read again stay, with
  // their age and the reason.
  let { service, card, state: st, live, onset }: { service: Service; card: Card; state: CardState | undefined; live: Live; onset: (() => void) | undefined } = $props();

  let known = $state.raw<CardField[]>([]);
  let point = $state.raw<Point | null>(null);
  let gone = $state(false);

  const custom = $derived(card.app === 'custom');
  const fields = $derived(custom ? (card.fields ?? []) : known);

  $effect(() => {
    if (custom || card.app === 'container') return;
    const id = card.app;
    cardApps()
      .then((all) => (known = all.find((a) => a.id === id)?.fields ?? []))
      .catch(() => {}); // the tile still works; the page says when Hearth does not answer
  });

  // A container's numbers are those of the Docker page, streamed while shown.
  $effect(() => {
    const name = service.container;
    if (card.app !== 'container' || !name) return;
    let id = '';
    let asked = 0;
    let history: Record<string, Point[]> = {};
    const ask = (): void => {
      asked = Date.now();
      api<Snapshot>('/docker')
        .then((s) => {
          const c = s.containers.find((x) => x.name === name);
          id = c?.id ?? '';
          gone = c?.state !== 'running';
        })
        .catch(() => {});
    };
    ask();
    return live.subscribe('docker.stats', (data) => {
      const m = data as StatsMsg;
      if (m?.kind !== 'history' && m?.kind !== 'sample') return;
      history = mergeStats(history, m);
      point = latest(history)[id] ?? null;
      if (m.kind === 'sample' && !(id in (m.sample ?? {}))) {
        point = null;
        if (Date.now() - asked > 10_000) ask(); // started again, it has another id
      }
    });
  });

  const rows = $derived.by((): { label: string; text: string; tone: string }[] => {
    if (card.app === 'container') {
      if (!point) return [];
      return [
        { label: t('lc.n.cpu'), text: pct(point.cpu, point.cpu < 10 ? 1 : 0), tone: '' },
        { label: t('lc.n.memory'), text: bytes(point.mem), tone: '' },
        { label: t('lc.n.netIn'), text: rate(point.net_rx), tone: '' },
        { label: t('lc.n.netOut'), text: rate(point.net_tx), tone: '' },
      ];
    }
    const values = st?.values ?? [];
    return fields.slice(0, values.length).map((f, i) => {
      const v = values[i];
      return { label: labelOf(f, custom), text: v && !v.none ? shown(f, v.n) : '–', tone: v && !v.none ? tone(f, v.n) : '' };
    });
  });

  const lower = $derived(fields.map((f) => f.lower ?? false));
  const word = (i: number, tn: string): string => t(tn === 'bad' ? 'lc.t.bad' : lower[i] ? 'lc.t.warnLow' : 'lc.t.warn');
  const age = (ms: number): string => {
    const d = new Date(ms);
    return d.toLocaleString(locale(), d.toDateString() === new Date().toDateString() ? { timeStyle: 'short' } : { dateStyle: 'medium', timeStyle: 'short' });
  };
</script>

{#if rows.length > 0}
  <dl aria-label={t('lc.t.label', { name: service.name })} class:old={!!st?.reason} class:two={rows.length === 4}>
    {#each rows as r, i (i)}
      <div class={r.tone}><dt><bdi>{r.label}</bdi></dt><dd><bdi>{r.text}</bdi>{#if r.tone}<span class="word">▲ {word(i, r.tone)}</span>{/if}</dd></div>
    {/each}
  </dl>
{/if}
{#if card.app === 'container'}
  {#if gone}<p>{t('lc.t.stopped')}</p>{:else if !point}<p>{t('lc.t.waiting')}</p>{/if}
{:else if st?.reason}
  <p>
    {st.at ? t('lc.t.old', { when: age(st.at), why: why(st) }) : why(st)}
    {#if onset && ['no_key', 'key_moved', 'unauthorized', 'no_field', 'not_json'].includes(st.reason)}<button type="button" aria-label={t('lc.t.setOf', { name: service.name })} onclick={onset}>{t('lc.t.set')}</button>{/if}
  </p>
{:else if rows.length === 0 && !service.paused}
  <p>{t('lc.t.waiting')}</p>
{/if}

<style>
  dl {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(84px, 1fr));
    gap: var(--space-1) var(--space-2);
    margin: 0;
    padding: var(--space-2) 0 0;
    border-top: 1px solid var(--border);
  }
  dl.two {
    grid-template-columns: 1fr 1fr;
  }
  dl > div {
    display: flex;
    flex-direction: column-reverse;
    min-width: 0;
  }
  dt {
    font-size: 11px;
    color: var(--text-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  dd {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }
  .old dd {
    color: var(--text-muted);
    font-weight: 400;
  }
  .warn dd {
    color: var(--warn);
  }
  .bad dd {
    color: var(--crit);
  }
  .word {
    display: block;
    font-size: 11px;
    font-weight: 400;
  }
  p {
    margin: 0;
    font-size: 12px;
    color: var(--text-muted);
    overflow-wrap: anywhere;
  }
  button {
    font: inherit;
    color: var(--text);
    background: none;
    border: 0;
    padding: 0 2px;
    min-height: 24px;
    text-decoration: underline;
    cursor: pointer;
  }
</style>
