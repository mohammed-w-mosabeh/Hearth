<script lang="ts">
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { byPlace, noteText, type ImportPlan } from '../../lib/find';
  import { t } from '../../lib/i18n';
  import { hostOf } from '../../lib/launcher';
  import { launcherSetting, readLook, saveLauncherSetting } from '../../lib/look';

  // Moving from another dashboard. hearthd reads the files and keeps what it
  // read, with any key in it, until this preview is applied or closed.
  let { onadded }: { onadded: () => void } = $props();

  let here = $state.raw<{ container: string; app: string; files: string[] }[]>([]);
  let plan = $state.raw<ImportPlan | null>(null);
  let ticked = $state<boolean[]>([]);
  let take = $state({ search: false, clock: false, weather: false });
  let icons = $state(false);
  let busy = $state(false);
  let error = $state('');
  let done = $state.raw<{ added: number; failed: { name: string; error: string }[]; no_icon: number } | null>(null);

  $effect(() => {
    api<{ found: typeof here }>('/launcher/import')
      .then((r) => (here = r.found))
      .catch(() => {}); // files can still be chosen
    return () => drop();
  });

  function drop(): void {
    if (plan) api(`/launcher/import/${plan.id}`, { method: 'DELETE' }).catch(() => {});
    plan = null;
  }

  async function read(body: object): Promise<void> {
    busy = true;
    error = '';
    done = null;
    try {
      const p = await api<ImportPlan>('/launcher/import', { method: 'POST', body: JSON.stringify(body) });
      plan = p;
      ticked = p.items.map((i) => !i.exists);
      take = { search: false, clock: false, weather: false };
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  async function choose(e: Event): Promise<void> {
    const input = e.currentTarget as HTMLInputElement;
    const files = [...(input.files ?? [])];
    if (files.length === 0) return;
    if (files.reduce((n, f) => n + f.size, 0) > 1_000_000) {
      error = t('lc.i.big');
      input.value = '';
      return;
    }
    const texts = await Promise.all(files.map(async (f) => ({ name: f.name, text: await f.text() })));
    input.value = '';
    await read({ files: texts });
  }

  async function apply(): Promise<void> {
    if (!plan || busy) return;
    const p = plan;
    busy = true;
    error = '';
    try {
      done = await api('/launcher/import/' + p.id, { method: 'POST', body: JSON.stringify({ items: ticked.flatMap((on, i) => (on ? [i] : [])), icons }) });
      plan = null;
      if (take.search || take.clock || take.weather) {
        const { cards } = readLook(await launcherSetting());
        await saveLauncherSetting({
          ...(take.search && p.look.search ? { search: p.look.search } : {}),
          cards: { ...cards, clock: cards.clock || take.clock, weather: take.weather ? (p.look.weather ?? null) : cards.weather },
        });
      }
      onadded();
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  const count = $derived(ticked.filter(Boolean).length);
  const looks = $derived(plan && (plan.look.search || plan.look.clock || plan.look.weather));
</script>

{#if done}
  <p role="status">{t('lc.i.result', { n: done.added })}{#if done.no_icon > 0}&nbsp;{t('lc.i.noIcons', { n: done.no_icon })}{/if}</p>
  {#each done.failed as f, i (i)}<p class="l-err">{t('lc.d.failed', { name: f.name, why: f.error })}</p>{/each}
{/if}

{#if plan}
  <div class="l-row top"><strong>{t('lc.i.preview', { n: plan.items.length })}</strong> <span class="l-hint">{t('lc.i.nothingSaved')}</span> <button type="button" class="l-btn" onclick={drop}>{t('lc.i.back')}</button></div>
  <ul>
    {#each plan.items as x, i (i)}
      <li>
        <label>
          <input type="checkbox" bind:checked={ticked[i]} />
          <span>
            <strong><bdi>{x.name}</bdi></strong> <bdi class="mono">{hostOf(x.url)}</bdi>
            <span class="why">
              {#if x.group}<bdi>{x.group}</bdi>{/if}
              {#if x.exists}<span>{t('lc.i.exists')}</span>{/if}
              {#if x.card}<span>{t('lc.i.card', { app: x.card.app })}</span>{/if}
              {#if x.keys}<span>{t('lc.i.keys')} <span class="mono" aria-hidden="true">••••</span></span>{/if}
            </span>
          </span>
        </label>
      </li>
    {/each}
  </ul>
  {#if looks}
    <fieldset>
      <legend>{t('lc.i.look')}</legend>
      {#if plan.look.search}<label class="l-check"><input type="checkbox" bind:checked={take.search} /> {t('lc.i.search', { site: hostOf(plan.look.search) })}</label>{/if}
      {#if plan.look.clock}<label class="l-check"><input type="checkbox" bind:checked={take.clock} /> {t('lc.i.clock')}</label>{/if}
      {#if plan.look.weather}<label class="l-check"><input type="checkbox" bind:checked={take.weather} /> {t('lc.i.weather', { place: plan.look.weather.name })}</label>{/if}
    </fieldset>
  {/if}
  {#if plan.items.some((x) => x.icon_name)}<label class="l-check"><input type="checkbox" bind:checked={icons} /> {t('lc.d.icons')}</label>{/if}
  {#if plan.notes.length > 0}
    <details open>
      <summary>{t('lc.i.notes', { n: plan.notes.length })}</summary>
      <dl>
        {#each byPlace(plan.notes) as g (g.where)}
          <dt><bdi>{g.where}</bdi></dt>
          {#each g.notes as n, i (i)}<dd>{noteText(n)}</dd>{/each}
        {/each}
      </dl>
    </details>
  {/if}
  <div class="l-row l-end"><button type="button" class="l-btn primary" disabled={busy || count === 0} onclick={apply}>{busy ? t('lc.d.adding') : t('lc.d.add', { n: count })}</button></div>
{:else}
  <p class="l-hint">{t('lc.i.intro')}</p>
  {#each here as h (h.container)}
    <div class="l-row"><span>{t('lc.i.found', { app: h.app, name: h.container })}</span><button type="button" class="l-btn" disabled={busy} onclick={() => read({ container: h.container })}>{t('lc.i.readIt')}</button></div>
  {/each}
  <label class="l-field">{t('lc.i.files')}<input type="file" multiple accept=".yaml,.yml,.json,.html,.htm" disabled={busy} onchange={choose} aria-describedby="import-files" /></label>
  <p id="import-files" class="l-hint">{t('lc.i.filesHint')}</p>
  {#if busy}<p role="status">{t('lc.i.reading')}</p>{/if}
{/if}
{#if error}<p class="l-err" role="alert">{error}</p>{/if}

<style>
  p {
    margin: 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .l-hint {
    font-size: 12px;
  }
  .top .l-btn {
    margin-inline-start: auto;
  }
  fieldset {
    display: grid;
    gap: var(--space-2);
    margin: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-2) var(--space-3);
  }
  legend,
  summary {
    font-size: 13px;
  }
  summary {
    cursor: pointer;
    min-height: 24px;
  }
  dl {
    margin: 0;
    font-size: 12px;
    max-height: 30vh;
    overflow-y: auto;
  }
  dt {
    font-weight: 600;
    margin-top: var(--space-2);
    overflow-wrap: anywhere;
  }
  dd {
    margin: 0;
    color: var(--text-muted);
    overflow-wrap: anywhere;
  }
</style>
