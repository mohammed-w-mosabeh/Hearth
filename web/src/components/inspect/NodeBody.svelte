<script lang="ts">
  import Skeleton from '../Skeleton.svelte';
  import StatusMark from '../StatusMark.svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { data } from '../../lib/format';
  import { exact, labelKey, labelKind, type Tree } from '../../lib/fusha';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import type { Inspect } from '../../lib/inspect';

  // A folder or large file on Fusha's map.
  let { item }: { item: Extract<Inspect, { kind: 'node' }> } = $props();
  let tree = $state.raw<Tree | null>(null);
  let failed = $state('');
  $effect(() => {
    api<Tree>(`/fusha/tree?scan=${item.scan}&node=${item.id}&depth=1`).then(
      (r) => (tree = r),
      (err: unknown) => (failed = failure(err, 'inspect.error')),
    );
  });
</script>

{#if tree}
  {@const n = tree.node}
  <h2 id="inspect-title" dir="ltr">{tree.path[tree.path.length - 1]?.name}</h2>
  <p class="sub">{t(`fusha.kind.${n.kind}` as MessageKey)}</p>
  <dl>
    <dt>{t('fusha.node.path')}</dt>
    <dd class="mono" dir="ltr">{tree.full}</dd>
    <dt>{t('fusha.node.size')}</dt>
    <dd>{data(n.bytes)} <span class="muted">({exact(n.bytes)})</span></dd>
    <dt>{t('fusha.node.files')}</dt>
    <dd>{n.files.toLocaleString('en')}</dd>
    {#if n.newest}<dt>{t('fusha.node.newest')}</dt><dd>{new Date(n.newest * 1000).toLocaleString(locale())}</dd>{/if}
    {#if n.label}
      <dt>{t('fusha.node.label')}</dt>
      <dd><StatusMark kind={labelKind[n.label]} label="" /> {t(labelKey[n.label])}<br /><span class="muted">{t(`fusha.about.${n.label}` as MessageKey)}</span></dd>
    {/if}
  </dl>
{:else}
  <h2 id="inspect-title">{t('fusha.kind.folder')}</h2>
  {#if failed}<p class="error">{failed}</p>{:else}<Skeleton label={t('inspect.loading')} rows={2} />{/if}
{/if}
