<script lang="ts">
  import type { Package, Summary } from '../../lib/fusha';
  import { data } from '../../lib/format';
  import { locale, t } from '../../lib/i18n';
  import { itemFor, uninstallHref } from '../../lib/uninstall';

  // What the trash holds, and packages that the uninstall page removes.
  let { trash, packages }: { trash: Summary['trash']; packages: Package[] } = $props();
  const KINDS = ['kernel', 'auto', 'config'] as const;
</script>

{#if trash && trash.count > 0}
  <section class="card">
    <h2>{t('fusha.trash')}</h2>
    <p>
      {t('fusha.trash.sum', { size: data(trash.bytes), n: trash.count })}
      {#if trash.oldest}<span class="muted">{t('fusha.trash.oldest', { when: new Date(trash.oldest).toLocaleDateString(locale()) })}</span>{/if}
    </p>
  </section>
{/if}
{#if packages.length > 0}
  <section class="card">
    <h2>{t('fusha.pkg')}</h2>
    {#each KINDS as k (k)}
      {@const list = packages.filter((p) => p.kind === k)}
      {#if list.length > 0}
        <h3>{t(`fusha.pkg.${k}`)}</h3>
        <ul class="rows">
          {#each list as p (p.id)}
            <li><a class="who mono" dir="ltr" href={uninstallHref(itemFor('apt', p.id) ?? '')}>{p.id}</a>{#if p.bytes > 0}<span class="size">{data(p.bytes)}</span>{/if}</li>
          {/each}
        </ul>
      {/if}
    {/each}
  </section>
{/if}
