<script lang="ts">
  import Skeleton from '../Skeleton.svelte';
  import StatusMark from '../StatusMark.svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { data } from '../../lib/format';
  import { exact, labelKey, labelKind, reasons, titled, type Finding } from '../../lib/fusha';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import type { Inspect } from '../../lib/inspect';

  // One thing Fusha found: what it is, why it is listed and what happens if
  // it goes.
  let { item }: { item: Extract<Inspect, { kind: 'find' }> } = $props();
  let f = $state.raw<Finding | null>(null);
  let failed = $state('');
  $effect(() => {
    api<{ items: Finding[] }>('/fusha/findings').then(
      (r) => {
        f = r.items.find((x) => x.id === item.id) ?? null;
        failed = f ? '' : t('fusha.find.gone');
      },
      (err: unknown) => (failed = failure(err, 'inspect.error')),
    );
  });
</script>

{#if f}
  <h2 id="inspect-title">{titled(f)}</h2>
  <p class="sub">{reasons(f, Date.now())}</p>
  {#if f.in_use_by}<p class="lock">{t('fusha.inuse', { name: f.in_use_by })}</p>{/if}
  <dl>
    {#if f.path}<dt>{t('fusha.node.path')}</dt><dd class="mono" dir="ltr">{f.path}</dd>{/if}
    <dt>{t('fusha.node.size')}</dt>
    <dd>{f.upto ? t('fusha.upto', { size: data(f.bytes) }) : data(f.bytes)} <span class="muted">({exact(f.bytes)})</span></dd>
    {#if f.last_activity}<dt>{t('fusha.find.used')}</dt><dd>{new Date(f.last_activity).toLocaleString(locale())}</dd>{/if}
    <dt>{t('fusha.node.label')}</dt>
    <dd><StatusMark kind={labelKind[f.label]} label="" /> {t(labelKey[f.label])}<br /><span class="muted">{t(`fusha.about.${f.label}` as MessageKey)}</span></dd>
    {#if f.command}<dt>{t('fusha.find.command')}</dt><dd><code dir="ltr">{f.command}</code></dd>{/if}
    {#if f.note || f.hint}<dt>{t('fusha.find.back')}</dt><dd>{#if f.note}{f.note} {/if}{f.hint}</dd>{/if}
  </dl>
{:else}
  <h2 id="inspect-title">{t('nav.fusha')}</h2>
  {#if failed}<p class="error">{failed}</p>{:else}<Skeleton label={t('inspect.loading')} rows={2} />{/if}
{/if}
