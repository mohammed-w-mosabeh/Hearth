<script lang="ts">
  import { launcherSetting, saveLauncherSetting } from '../../lib/look';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import { engines, noSearch, readSearch, searchLink, type SearchSettings } from '../../lib/launcher';
  import { toast } from '../../lib/toast.svelte';

  // Where the Launcher's box searches when no service matches. Off until the
  // user chooses one: Hearth picks no company for anyone.
  let set = $state<SearchSettings>({ ...noSearch });
  let own = $state(false);
  let busy = $state(false);
  let error = $state('');

  $effect(() => {
    launcherSetting()
      .then((v) => {
        set = readSearch(v);
        own = set.search !== '' && !engines.some((e) => e.url === set.search);
      })
      .catch((err: unknown) => (error = failure(err, 'action.failed')));
  });

  const good = (u: string): boolean => u.split('%s').length === 2 && searchLink(u, 'x') !== null;
  const bad = $derived((own && !good(set.search)) || set.prefixes.some((p) => p.prefix.trim() === '' || !good(p.url)));

  function choose(v: string): void {
    own = v === 'own';
    set.search = own ? '' : v;
  }

  async function save(): Promise<void> {
    busy = true;
    error = '';
    try {
      await saveLauncherSetting({ search: set.search, prefixes: set.prefixes.map((p) => ({ prefix: p.prefix.trim(), url: p.url.trim() })) });
      toast(t('launch.c.savedSearch'));
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }
</script>

<h3 id="launcher-search">{t('launch.c.search')}</h3>
<p class="l-hint">{t('launch.c.searchHint')}</p>
<form novalidate aria-labelledby="launcher-search" onsubmit={(e) => { e.preventDefault(); if (!bad) void save(); }}>
  <label class="l-field">
    {t('launch.c.engine')}
    <select class="l-input" value={own ? 'own' : set.search} onchange={(e) => choose(e.currentTarget.value)}>
      <option value="">{t('launch.c.noEngine')}</option>
      {#each engines as e (e.url)}<option value={e.url}>{e.name}</option>{/each}
      <option value="own">{t('launch.c.ownEngine')}</option>
    </select>
  </label>
  {#if own}
    <label class="l-field">{t('launch.c.template')}<input class="l-input mono l-ltr" bind:value={set.search} placeholder="https://search.example/?q=%s" aria-invalid={set.search !== '' && !good(set.search)} spellcheck="false" /></label>
  {/if}
  <fieldset>
    <legend>{t('launch.c.prefixes')}</legend>
    <p class="l-hint">{t('launch.c.prefixesHint')}</p>
    {#each set.prefixes as p, i (i)}
      <div class="prefix">
        <input class="l-input" aria-label={t('launch.c.prefix')} bind:value={p.prefix} maxlength="20" size="6" />
        <input class="l-input mono l-ltr" aria-label={t('launch.c.template')} bind:value={p.url} placeholder="https://en.wikipedia.org/w/index.php?search=%s" aria-invalid={p.url !== '' && !good(p.url)} spellcheck="false" />
        <button type="button" class="l-btn" aria-label={t('launch.c.removePrefix', { name: p.prefix })} onclick={() => (set.prefixes = set.prefixes.filter((_, j) => j !== i))}>✕</button>
      </div>
    {/each}
    <div><button type="button" class="l-btn" disabled={set.prefixes.length >= 30} onclick={() => (set.prefixes = [...set.prefixes, { prefix: '', url: '' }])}>{t('launch.c.addPrefix')}</button></div>
  </fieldset>
  {#if bad}<p class="l-hint">{t('launch.c.badTemplate')}</p>{/if}
  {#if error}<p class="l-err" role="alert">{error}</p>{/if}
  <div><button type="submit" class="l-btn" disabled={busy || bad}>{t('launch.c.saveSearch')}</button></div>
</form>

<style>
  h3 {
    font-size: 14px;
  }
  form {
    display: grid;
    gap: var(--space-3);
    margin-top: var(--space-2);
  }
  fieldset {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-2) var(--space-3) var(--space-3);
  }
  legend {
    font-size: 13px;
    padding: 0 var(--space-1);
  }
  .prefix {
    display: grid;
    grid-template-columns: 80px 1fr auto;
    gap: var(--space-2);
  }
</style>
