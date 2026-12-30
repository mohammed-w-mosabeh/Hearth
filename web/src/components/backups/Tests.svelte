<script lang="ts">
  import type { Test } from '../../lib/backups';
  import { bytes, duration } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import { word } from './words';

  // What the tests of a backup found. One that did not run says so.
  let { tests }: { tests: Test[] } = $props();

  const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
  const tone = (x: Test): string => (x.result === 'ok' ? 'ok' : x.result === 'failed' ? 'bad' : 'warn');
  function result(x: Test): string {
    if (x.result === 'not_run') return `${t('fb.t.notRun')} ${word(x.code)}`;
    if (x.result === 'failed') return `${t('fb.t.failed')} ${x.code === 'files' ? '' : word(x.code)}`;
    if (x.kind === 'data') return t('fb.t.okData', { n: x.slice ?? 0, of: x.of ?? 0 });
    if (x.kind === 'structure') return t('fb.t.ok');
    return t(x.kind === 'sample' ? 'fb.t.okSample' : 'fb.t.okAll', { n: x.files, size: bytes(x.bytes), time: duration(Math.max(1, Math.round((x.ended - x.started) / 1000))) });
  }
</script>

<details>
  <summary>{t('fb.tests')}</summary>
  {#if tests.length === 0}<p>{t('fb.t.none')}</p>{/if}
  <ul>
    {#each tests.slice(0, 30) as x (x.id)}
      <li>
        <strong>{stamp(x.started)}</strong> {t(`fb.test.${x.kind}` as MessageKey)}:
        <span class={tone(x)}><span aria-hidden="true">{x.result === 'ok' ? '●' : '▲'}</span> {result(x)}</span>
        {#if x.bad_count > 0}<p>{t('fb.t.bad', { n: x.bad_count })}</p>
          <ul>{#each x.bad ?? [] as b (b.path)}<li><bdi dir="ltr">{b.path}</bdi> <span class="muted">{t(`fb.bad.${b.what}` as MessageKey)} {t('fb.inRun', { time: stamp(b.run) })}</span></li>{/each}</ul>{/if}
        {#if x.dir}<p>{t('fb.t.kept')} <bdi dir="ltr">{x.dir}</bdi></p>{/if}
        {#if x.detail && x.result !== 'ok'}<pre dir="ltr">{x.detail}</pre>{/if}
      </li>
    {/each}
  </ul>
</details>

<style>
  details { margin: var(--space-3) 0; }
  summary, li, p { font-size: 13px; overflow-wrap: anywhere; }
  summary { cursor: pointer; font-weight: 600; }
  p { margin: 2px 0; }
  ul { margin: var(--space-1) 0; padding-inline-start: var(--space-4); }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .bad { color: var(--crit); }
  pre { font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; overflow-wrap: anywhere; margin: var(--space-1) 0; }
</style>
