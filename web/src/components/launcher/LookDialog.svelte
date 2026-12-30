<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { lang, t } from '../../lib/i18n';
  import { saveLauncherSetting, shrink, type Look, type WeatherPlace } from '../../lib/look';
  import { toast } from '../../lib/toast.svelte';

  // How the Launcher looks: sizes, order, background and the extra cards.
  let {
    look, background, onsaved, onclose, ondemo,
  }: { look: Look; background: boolean; onsaved: () => void; onclose: () => void; ondemo: () => void } = $props();

  let dialog: HTMLDialogElement;
  const start = untrack(() => look);
  let view = $state({ ...start.view });
  let clock = $state(start.cards.clock);
  let note = $state(start.cards.note);
  let weather = $state.raw<WeatherPlace | null>(start.cards.weather);
  let picture = $state.raw<Blob | 'none' | null>(null); // null keeps what is there
  let name = $state('');
  let places = $state.raw<WeatherPlace[] | null>(null);
  let busy = $state(false);
  let error = $state('');

  $effect(() => dialog.showModal());

  async function pick(e: Event): Promise<void> {
    const file = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!file) return;
    try {
      picture = await shrink(file);
      error = '';
    } catch {
      picture = null;
      error = t('launch.l.badPicture');
    }
  }

  async function find(): Promise<void> {
    if (name.trim().length < 2 || busy) return;
    busy = true;
    error = '';
    try {
      places = (await api<{ places: WeatherPlace[] }>('/launcher/places', { method: 'POST', body: JSON.stringify({ name: name.trim(), lang: lang() }) })).places;
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  async function save(): Promise<void> {
    busy = true;
    error = '';
    try {
      if (picture === 'none') await api('/launcher/background', { method: 'DELETE' });
      else if (picture) await api('/launcher/background', { method: 'PUT', body: picture });
      await saveLauncherSetting({ view, cards: { clock, note: note.trim(), weather } });
      onsaved();
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  async function forget(): Promise<void> {
    try {
      await api('/launcher/uses', { method: 'DELETE' });
      toast(t('launch.l.usesCleared'));
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }
</script>

<dialog bind:this={dialog} class="l-dialog" aria-labelledby="look-title" onclose={onclose}>
  <form novalidate onsubmit={(e) => { e.preventDefault(); void save(); }}>
    <h2 id="look-title">{t('launch.l.title')}</h2>
    <div class="l-grid">
      <label class="l-field">
        {t('launch.l.size')}
        <select class="l-input" bind:value={view.size}>
          <option value="">{t('launch.l.card')}</option><option value="compact">{t('launch.l.compact')}</option><option value="icon">{t('launch.l.icon')}</option>
        </select>
      </label>
      <label class="l-field">
        {t('launch.l.sort')}
        <select class="l-input" bind:value={view.sort}>
          <option value="">{t('launch.l.byHand')}</option><option value="name">{t('launch.l.byName')}</option><option value="used">{t('launch.l.byUse')}</option><option value="recent">{t('launch.l.byTime')}</option>
        </select>
      </label>
      <label class="l-field">
        {t('launch.l.columns')}
        <select class="l-input" bind:value={view.columns}>
          <option value={0}>{t('launch.l.auto')}</option>
          {#each [1, 2, 3, 4, 5, 6, 7, 8] as n (n)}<option value={n}>{n}</option>{/each}
        </select>
      </label>
    </div>
    <div class="l-row"><span class="l-hint">{t('launch.l.usesHint')}</span><button type="button" class="l-btn" onclick={forget}>{t('launch.l.clearUses')}</button></div>

    <fieldset>
      <legend>{t('launch.l.background')}</legend>
      <label class="l-field">{t('launch.l.upload')}<input type="file" accept="image/png,image/jpeg,image/webp" onchange={pick} aria-describedby="look-picture" /></label>
      <p id="look-picture" class="l-hint">{t('launch.l.backgroundHint')}</p>
      {#if background && picture !== 'none'}<div><button type="button" class="l-btn" onclick={() => (picture = 'none')}>{t('launch.l.noPicture')}</button></div>{/if}
      {#if picture === 'none'}<p class="l-hint" role="status">{t('launch.l.pictureGoes')}</p>{/if}
    </fieldset>

    <fieldset>
      <legend>{t('launch.l.cards')}</legend>
      <label class="l-check"><input type="checkbox" bind:checked={clock} /> {t('launch.l.clock')}</label>
      <label class="l-field">{t('launch.l.note')}<textarea class="l-input" rows="3" maxlength="1000" bind:value={note}></textarea></label>
      {#if weather}
        {@const w = weather}
        <div class="l-row">
          <span>{t('launch.l.weatherIn', { place: w.name })}</span>
          <button type="button" class="l-btn" onclick={() => (weather = null)}>{t('launch.l.noWeather')}</button>
        </div>
        <label class="l-check"><input type="checkbox" checked={w.fahrenheit} onchange={(e) => (weather = { ...w, fahrenheit: e.currentTarget.checked })} /> {t('launch.l.fahrenheit')}</label>
      {:else}
        <label class="l-field" for="look-place">{t('launch.l.weather')}</label>
        <div class="find">
          <input id="look-place" class="l-input" bind:value={name} maxlength="80" aria-describedby="look-weather" onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void find(); } }} />
          <button type="button" class="l-btn" disabled={busy || name.trim().length < 2} onclick={find}>{t('launch.l.findPlace')}</button>
        </div>
        {#if places}
          <div class="l-row" role="group" aria-label={t('launch.l.places')}>
            {#each places as p (`${p.lat},${p.lon}`)}<button type="button" class="l-btn" onclick={() => { weather = p; places = null; }}><bdi>{p.name}</bdi></button>{/each}
          </div>
          {#if places.length === 0}<p class="l-hint" role="status">{t('launch.l.noPlace')}</p>{/if}
        {/if}
        <p id="look-weather" class="l-hint">{t('launch.l.weatherHint')}</p>
      {/if}
    </fieldset>

    <div class="l-row"><button type="button" class="l-btn" onclick={ondemo}>{t('launch.l.demo')}</button><span class="l-hint">{t('launch.l.demoHint')}</span></div>
    {#if error}<p class="l-err" role="alert">{error}</p>{/if}
    <div class="l-row l-end">
      <button type="button" class="l-btn" onclick={() => dialog.close()}>{t('launch.f.cancel')}</button>
      <button type="submit" class="l-btn primary" disabled={busy}>{t('launch.f.save')}</button>
    </div>
  </form>
</dialog>

<style>
  fieldset {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-2) var(--space-3) var(--space-3);
    font-size: 13px;
  }
  legend {
    padding: 0 var(--space-1);
  }
  .find {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: var(--space-2);
  }
</style>
