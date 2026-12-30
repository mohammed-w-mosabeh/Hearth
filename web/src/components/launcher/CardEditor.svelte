<script lang="ts">
  import { untrack } from 'svelte';
  import AnswerTree from './AnswerTree.svelte';
  import { api } from '../../lib/api';
  import {
    appFor, cardApps, guess, headerName, isWebAddress, labelOf, nameOf, originOf, plainHttp, shown, why,
    type Card, type CardApp, type CardField, type CardState, type Format, type KeyInfo,
  } from '../../lib/cards';
  import { failure } from '../../lib/errors';
  import { t, type MessageKey } from '../../lib/i18n';
  import type { Service } from '../../lib/launch';
  import { draftOf } from '../../lib/launcher';
  import { toast } from '../../lib/toast.svelte';

  // Which numbers a service shows, and the key to read them. A key that is
  // saved already is never here: the page knows only its name.
  let { service, saved, onsaved, onclose }: { service: Service; saved: KeyInfo | undefined; onsaved: () => void; onclose: () => void } = $props();

  let dialog: HTMLDialogElement;
  const start = untrack(() => service.card);
  let apps = $state.raw<CardApp[]>([]);
  let kind = $state(start?.app ?? '');
  let inputs = $state<Record<string, string>>({ ...start?.inputs });
  let secrets = $state<Record<string, string>>({});
  let forget = $state<Record<string, boolean>>({});
  let address = $state(start?.url ?? '');
  let path = $state(start?.path ?? '/');
  let headers = $state<string[]>([...(start?.headers ?? [])]);
  let fields = $state<CardField[]>((start?.fields ?? []).map((f) => ({ ...f })));
  let every = $state<number | null>(start?.every ?? null);
  let result = $state.raw<(CardState & { answer?: unknown }) | null>(null);
  let answer = $state.raw<unknown>(undefined);
  let busy = $state(false);
  let error = $state('');

  $effect(() => {
    dialog.showModal();
    cardApps()
      .then((all) => {
        apps = all;
        if (kind === '') kind = appFor(all, service.name)?.id ?? '';
      })
      .catch((err: unknown) => (error = failure(err, 'action.failed')));
  });

  const FORMATS: Format[] = ['', 'percent', 'bytes', 'bitrate', 'duration', 'date'];
  const app = $derived(apps.find((a) => a.id === kind));
  const base = $derived(address.trim() || (service.urls.find(isWebAddress) ?? ''));
  const origin = $derived(originOf(base));
  const names = $derived(kind === 'custom' ? headers.map(headerName).filter(Boolean) : (app?.inputs ?? []).filter((i) => i.secret).map((i) => i.id));
  const has = (name: string): boolean => (saved?.names.includes(name) ?? false) && start?.app === kind;
  // The saved keys are for an address the service no longer has.
  const moved = $derived(
    saved !== undefined && origin !== '' && names.some((n) => has(n) && !secrets[n]?.trim() && !forget[n]) &&
      !(address.trim() ? [address.trim()] : service.urls).some((u) => originOf(u) === saved.origin),
  );
  const word = (id: string): string => t((['key', 'password', 'user', 'slug'].includes(id) ? `lc.e.${id}` : 'lc.e.key') as MessageKey);

  function card(): Card | null {
    if (kind === '') return null;
    if (kind === 'container') return { app: kind };
    const url = address.trim() ? { url: address.trim() } : {};
    if (kind === 'custom') {
      return { app: kind, ...url, path: path.trim() || '/', headers: headers.map(headerName).filter(Boolean), fields: $state.snapshot(fields), ...(every ? { every } : {}) };
    }
    const typed = Object.fromEntries((app?.inputs ?? []).filter((i) => !i.secret && inputs[i.id]?.trim()).map((i) => [i.id, (inputs[i.id] ?? '').trim()]));
    return { app: kind, ...url, inputs: typed };
  }
  const keys = (): Record<string, string> => Object.fromEntries(names.flatMap((n) => (secrets[n]?.trim() ? [[n, (secrets[n] ?? '').trim()]] : [])));

  /** Reads once, with what is in the form. explore: a custom card's whole answer. */
  async function test(explore: boolean): Promise<void> {
    const c = card();
    if (!c || busy) return;
    busy = true;
    error = '';
    result = null;
    try {
      const r = await api<CardState & { answer?: unknown }>('/launcher/cards/test', {
        method: 'POST',
        body: JSON.stringify({ id: service.id, url: base, cert_sha: service.cert_sha, card: explore ? { ...c, fields: [] } : c, keys: keys() }),
      });
      if (r.answer !== undefined) answer = r.answer;
      if (!explore || r.reason) result = r;
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  function pick(p: string, key: string, value: unknown, count: boolean): void {
    const f: Format = count ? '' : guess(key, value);
    fields.push({ label: nameOf(key), path: p, ...(count ? { op: 'count' as const } : {}), ...(f ? { format: f } : {}) });
    void test(false);
  }

  function limit(f: CardField, which: 'warn' | 'bad', v: string): void {
    const n = v.trim() === '' || !Number.isFinite(Number(v)) ? undefined : Number(v);
    if (which === 'warn') f.warn = n;
    else f.bad = n;
  }

  async function save(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (busy) return;
    busy = true;
    error = '';
    try {
      await api(`/launcher/services/${service.id}`, { method: 'PUT', body: JSON.stringify({ ...draftOf(service), card: card() }) });
      const values = keys();
      for (const n of names) if (forget[n] && !(n in values)) values[n] = '';
      if (Object.keys(values).length > 0) await api(`/launcher/services/${service.id}/keys`, { method: 'PUT', body: JSON.stringify({ values }) });
      secrets = {};
      toast(t('lc.e.done', { name: service.name }));
      onsaved();
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }

  // The only way a saved key goes to another address: the user says so.
  async function move(): Promise<void> {
    busy = true;
    error = '';
    try {
      await api(`/launcher/services/${service.id}`, { method: 'PUT', body: JSON.stringify({ ...draftOf(service), card: card() }) });
      await api(`/launcher/services/${service.id}/keys/move`, { method: 'POST', body: JSON.stringify({ origin }) });
      onsaved();
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }
</script>

{#snippet secret(name: string, label: string, optional: boolean)}
  <label class="l-field">
    {label}{#if optional}&nbsp;({t('lc.e.optional')}){/if}
    <input class="l-input mono l-ltr" type="password" autocomplete="new-password" value={secrets[name] ?? ''} oninput={(e) => (secrets[name] = e.currentTarget.value)} placeholder={has(name) && !forget[name] ? `•••••••• ${t('lc.e.saved')}` : ''} maxlength="4096" spellcheck="false" />
  </label>
  {#if has(name)}
    <label class="l-check"><input type="checkbox" checked={forget[name] ?? false} onchange={(e) => (forget[name] = e.currentTarget.checked)} /> {t('lc.e.forget')}</label>
  {/if}
{/snippet}

<dialog bind:this={dialog} class="l-dialog" aria-labelledby="card-title" onclose={onclose}>
  <form onsubmit={save} novalidate>
    <h2 id="card-title">{t('lc.e.title', { name: service.name })}</h2>
    <p class="l-hint">{t('lc.e.intro')}</p>
    <label class="l-field">
      {t('lc.e.show')}
      <select class="l-input" bind:value={kind} onchange={() => { result = null; answer = undefined; }}>
        <option value="">{t('lc.e.nothing')}</option>
        {#if service.container}<option value="container">{t('lc.e.container')}</option>{/if}
        <optgroup label={t('lc.e.apps')}>{#each apps as a (a.id)}<option value={a.id}>{a.name}</option>{/each}</optgroup>
        <option value="custom">{t('lc.e.custom')}</option>
      </select>
    </label>

    {#if moved}
      <div class="ask" role="alert">
        <p>{t('lc.e.moved', { from: saved?.origin ?? '', to: origin })}</p>
        <button type="button" class="l-btn" disabled={busy} onclick={move}>{t('lc.e.move', { to: origin })}</button>
      </div>
    {/if}

    {#if app}
      {#if app.help}<p class="help"><strong>{t('lc.e.where')}</strong> <bdi class="mono">{app.help}</bdi></p>{/if}
      {#if names.length > 0}<p class="l-hint">{t(app.read_only ? 'lc.e.readOnly' : 'lc.e.notReadOnly')}</p>{/if}
      {#if !app.tested}<p class="l-hint">{t('lc.e.docs')}</p>{/if}
      {#each app.inputs ?? [] as i (i.id)}
        {#if i.secret}{@render secret(i.id, word(i.id), i.optional ?? false)}
        {:else}<label class="l-field">{word(i.id)}{#if i.optional}&nbsp;({t('lc.e.optional')}){/if}<input class="l-input l-ltr" bind:value={inputs[i.id]} maxlength="200" autocomplete="off" spellcheck="false" /></label>{/if}
      {/each}
    {:else if kind === 'custom'}
      <label class="l-field">{t('lc.c.path')}<input class="l-input mono l-ltr" bind:value={path} maxlength="1024" spellcheck="false" autocomplete="off" aria-describedby="card-path" /></label>
      <p id="card-path" class="l-hint">{t('lc.c.pathHint')}</p>
      <fieldset>
        <legend>{t('lc.c.headers')}</legend>
        <p class="l-hint">{t('lc.c.headersHint')}</p>
        {#each headers as h, i (i)}
          <div class="head">
            <label class="l-field">{t('lc.c.header')}<input class="l-input mono l-ltr" bind:value={headers[i]} maxlength="60" spellcheck="false" autocomplete="off" /></label>
            {@render secret(headerName(h), t('lc.c.value'), false)}
            <button type="button" class="l-btn" aria-label={t('lc.c.remove', { name: h || String(i + 1) })} onclick={() => headers.splice(i, 1)}>×</button>
          </div>
        {/each}
        {#if headers.length < 5}<div><button type="button" class="l-btn" onclick={() => headers.push('')}>{t('lc.c.addHeader')}</button></div>{/if}
      </fieldset>
    {/if}

    {#if kind !== '' && kind !== 'container'}
      <details open={address !== ''}>
        <summary>{t('lc.e.api')}</summary>
        <input class="l-input mono l-ltr" aria-label={t('lc.e.api')} bind:value={address} placeholder={service.urls.find(isWebAddress) ?? ''} maxlength="2000" spellcheck="false" autocomplete="off" />
      </details>
      {#if names.length > 0 && origin}
        <p class="l-hint">{t('lc.e.keyGoes', { origin })}</p>
        {#if plainHttp(base)}<p class="l-warn plain">▲ {t('lc.e.plain')}</p>{/if}
      {/if}
    {/if}

    {#if kind === 'custom'}
      <div><button type="button" class="l-btn" disabled={busy || !base} onclick={() => test(true)}>{t(busy ? 'lc.e.trying' : 'lc.c.read')}</button></div>
      {#if answer !== undefined}
        <p class="l-hint">{t('lc.c.pick')}</p>
        <AnswerTree {answer} full={fields.length >= 4} onpick={pick} />
      {/if}
      <fieldset>
        <legend>{t('lc.c.numbers')}</legend>
        {#if fields.length === 0}<p class="l-hint">{t('lc.c.none')}</p>{/if}
        {#each fields as f, i (i)}
          <div class="field">
            <label class="l-field">{t('lc.c.name')}<input class="l-input" bind:value={f.label} maxlength="40" /></label>
            <label class="l-field">
              {t('lc.c.format')}
              <select class="l-input" value={f.format ?? ''} onchange={(e) => (f.format = e.currentTarget.value as Format)}>
                {#each FORMATS as x (x)}<option value={x}>{t(`lc.f.${x || 'number'}` as MessageKey)}</option>{/each}
              </select>
            </label>
            <label class="l-field">{t('lc.c.warn')}<input class="l-input" inputmode="decimal" value={f.warn ?? ''} onchange={(e) => limit(f, 'warn', e.currentTarget.value)} /></label>
            <label class="l-field">{t('lc.c.bad')}<input class="l-input" inputmode="decimal" value={f.bad ?? ''} onchange={(e) => limit(f, 'bad', e.currentTarget.value)} /></label>
            <button type="button" class="l-btn" aria-label={t('lc.c.remove', { name: f.label })} onclick={() => fields.splice(i, 1)}>×</button>
            <label class="l-check wide"><input type="checkbox" checked={f.lower ?? false} onchange={(e) => (f.lower = e.currentTarget.checked)} /> {t('lc.c.lower')}</label>
            <bdi class="mono wide l-muted l-ltr">{f.path}</bdi>
          </div>
        {/each}
      </fieldset>
      <label class="l-field short">{t('lc.c.every')}<input class="l-input" type="number" min="30" max="86400" step="1" placeholder="60" bind:value={every} /></label>
    {/if}

    <div aria-live="polite">
      {#if result?.reason}<p class="l-err">{why(result)}</p>
      {:else if result?.values}
        <p class="l-ok">● {t('lc.e.works')}</p>
        <ul class="values">
          {#each (app?.fields ?? $state.snapshot(fields)).slice(0, result.values.length) as f, i (i)}{@const v = result.values[i]}<li><strong><bdi>{v && !v.none ? shown(f, v.n) : '–'}</bdi></strong> <bdi>{labelOf(f, kind === 'custom')}</bdi></li>{/each}
        </ul>
      {/if}
    </div>
    {#if error}<p class="l-err" role="alert">{error}</p>{/if}
    <div class="l-row l-end">
      <button type="button" class="l-btn" onclick={() => dialog.close()}>{t('launch.f.cancel')}</button>
      {#if kind !== '' && kind !== 'container'}<button type="button" class="l-btn" disabled={busy || !base || (kind === 'custom' && fields.length === 0)} onclick={() => test(false)}>{t(busy ? 'lc.e.trying' : 'lc.e.try')}</button>{/if}
      <button type="submit" class="l-btn primary" disabled={busy || moved || (kind === 'custom' && fields.length === 0)}>{t('launch.f.save')}</button>
    </div>
  </form>
</dialog>

<style>
  p {
    margin: 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .plain {
    font-size: 12px;
  }
  .ask {
    display: grid;
    justify-items: start;
    gap: var(--space-2);
    border: 1px solid var(--warn);
    border-radius: var(--radius-s);
    padding: var(--space-3);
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
  legend,
  summary {
    font-size: 13px;
    padding: 0 var(--space-1);
  }
  summary {
    cursor: pointer;
    min-height: 24px;
  }
  .head,
  .field {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
    gap: var(--space-2);
    align-items: end;
    border-bottom: 1px solid var(--border);
    padding-bottom: var(--space-2);
  }
  .head .l-btn,
  .field .l-btn {
    justify-self: start;
    min-height: 32px;
  }
  .wide {
    grid-column: 1 / -1;
    font-size: 12px;
  }
  .short {
    max-width: 200px;
  }
  .values {
    list-style: none;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-4);
    margin: var(--space-1) 0 0;
    padding: 0;
    font-size: 13px;
  }
</style>
