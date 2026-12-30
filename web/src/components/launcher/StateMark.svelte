<script lang="ts">
  import { t } from '../../lib/i18n';
  import { shapes, type Shown } from '../../lib/launcher';

  // A shape, a colour and a word (or the word for screen readers only).
  let { state, wordless = false }: { state: Shown; wordless?: boolean } = $props();
  const tone = $derived(
    state === 'up' || state === 'login' ? 'l-ok' : state === 'slow' || state === 'warn' ? 'l-warn' : state === 'down' || state === 'offline' || state === 'stopped' ? 'l-crit' : 'l-muted',
  );
</script>

<span class="mark {tone}" title={wordless ? t(`launch.s.${state}`) : undefined}><span class="shape" aria-hidden="true">{shapes[state]}</span><span class:visually-hidden={wordless}>{t(`launch.s.${state}`)}</span></span>

<style>
  .mark {
    display: inline-flex;
    align-items: baseline;
    gap: var(--space-1);
  }
  /* Hearth's own font has none of these, and some others draw tiny ones. */
  .shape {
    font-family: 'DejaVu Sans', sans-serif;
    font-size: 11px;
  }
</style>
