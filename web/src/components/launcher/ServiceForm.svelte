<script lang="ts">
  import { tick } from 'svelte';
  import Icon from '../Icon.svelte';
  import { api } from '../../lib/api';
  import type { Snapshot } from '../../lib/docker';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import type { Host, Service } from '../../lib/launch';
  import { BUILTIN_ICONS, builtinName, fill, fingerprint, initial, lines, type Draft, type Found } from '../../lib/launcher';
  import { toast } from '../../lib/toast.svelte';

  /** What the form starts from. look: the address is new, so look at it at once. */
  export interface Editing {
    id: number | null;
    draft: Draft;
    iconData?: string | undefined;
    look?: boolean;
  }

  // One form for adding and editing. The address comes first: Hearth looks at
  // it once and fills in the rest, and Enter then saves.
  let {
    editing,
    services,
    hosts,
    onsaved,
    oncancel,
  }: { editing: Editing | null; services: Service[]; hosts: Host[]; onsaved: (id: number, d: Draft) => void; oncancel: () => void } = $props();

  let dialog: HTMLDialogElement;
  let first = $state<HTMLInputElement | null>(null);
  let saveButton = $state<HTMLButtonElement | null>(null);
  let d = $state.raw<Draft | null>(null);
  let address = $state('');
  let looked = $state(''); // the address the fields below belong to
  let found = $state.raw<Found | null>(null);
  let trust = $state(false);
  let looking = $state(false);
  let saving = $state(false);
  let error = $state('');
  let tags = $state('');
  let more = $state('');
  let check = $state<'page' | 'port' | 'none'>('page');
  let port = $state<number | null>(null);
  let timeout = $state<number | null>(null);
  let uploaded = $state('');
  let uploadedIcon = $state('');
  let wanted = $state('');
  let hits = $state.raw<{ name: string; icon: string; data: string }[] | null>(null);
  let hunting = $state(false);
  let containers = $state.raw<string[]>([]);
  let session = 0; // an answer for a form that was closed is dropped

  const set = (part: Partial<Draft>): void => void (d &&= { ...d, ...part });

  $effect(() => {
    const e = editing;
    if (e && !dialog.open) {
      session++;
      d = e.draft;
      address = e.draft.url;
      looked = e.id !== null && !e.look ? e.draft.url : '';
      found = null;
      trust = looking = saving = false;
      error = '';
      tags = e.draft.tags.join(', ');
      more = e.draft.more_urls.join('\n');
      check = !e.draft.health_check ? 'none' : e.draft.check_port > 0 ? 'port' : 'page';
      port = e.draft.check_port || null;
      timeout = e.draft.check_timeout || null;
      hits = null;
      wanted = '';
      uploaded = e.iconData ?? '';
      uploadedIcon = e.draft.icon.startsWith('upload:') ? e.draft.icon : '';
      dialog.showModal();
      void tick().then(() => first?.focus()); // the fields follow d, after this
      if (e.look && address) void look();
      api<Snapshot>('/docker')
        .then((s) => (containers = s.state === 'ok' ? s.containers.map((c) => c.name).sort() : []))
        .catch(() => (containers = []));
    } else if (!e && dialog.open) dialog.close();
  });

  const ready = $derived(looked !== '' && looked === address.trim());
  const groups = $derived([...new Set(services.map((s) => s.group).filter(Boolean))]);
  const pinned = $derived(new Set(services.filter((s) => s.id !== editing?.id && s.pin).map((s) => s.pin)));
  // An app with helpers cannot be a helper itself, nor can a helper have one.
  const hasHelpers = $derived(services.some((s) => s.parent_id !== 0 && s.parent_id === editing?.id));
  const parents = $derived(hasHelpers ? [] : services.filter((s) => s.id !== editing?.id && s.parent_id === 0));
  const host = $derived(found ? (found.host_id ? found.host_name : t('launch.f.hostNew', { name: found.host_name })) : (hosts.find((h) => h.id === services.find((s) => s.id === editing?.id)?.host_id)?.name ?? ''));
  const hostName = $derived(hosts.some((h) => h.self && h.name === host) ? t('launch.c.self') : host);
  const certAsked = $derived(found?.status.state === 'warn' && found.cert_sha ? found.cert_sha : '');

  async function look(): Promise<void> {
    const v = address.trim();
    if (v === '' || looking) return;
    const mine = session;
    looking = true;
    error = '';
    try {
      const f = await api<Found>('/launcher/look', { method: 'POST', body: JSON.stringify({ address: v }) });
      if (mine !== session || !d) return;
      d = fill(d, f, found);
      found = f;
      if (f.icon_data && d.icon === f.icon) {
        uploaded = f.icon_data;
        uploadedIcon = f.icon;
      }
      address = looked = f.url;
      trust = false;
    } catch (err) {
      if (mine === session) error = failure(err, 'launch.f.bad');
    } finally {
      if (mine === session) looking = false;
    }
    if (mine === session && ready) queueMicrotask(() => saveButton?.focus());
  }

  async function save(): Promise<void> {
    if (!d || !editing || saving) return;
    saving = true;
    error = '';
    const body: Draft = {
      ...d,
      url: looked,
      tags: lines(tags),
      more_urls: lines(more),
      health_check: check !== 'none',
      check_port: check === 'port' ? (port ?? 0) : 0,
      check_timeout: timeout ?? 0,
      alert: d.alert && check !== 'none',
    };
    try {
      if (check === 'port' && !port) throw new TypeError();
      let id = editing.id;
      if (id === null) id = (await api<{ id: number }>('/launcher/services', { method: 'POST', body: JSON.stringify(body) })).id;
      else await api(`/launcher/services/${id}`, { method: 'PUT', body: JSON.stringify(body) });
      if (trust && certAsked) await api(`/launcher/services/${id}/certificate`, { method: 'PUT', body: JSON.stringify({ sha256: certAsked }) });
      onsaved(id, body);
    } catch (err) {
      error = check === 'port' && !port ? t('next.input') : failure(err, 'action.failed');
    } finally {
      saving = false;
    }
  }

  // Enter does the next step: look first, then save.
  function submit(e: SubmitEvent): void {
    e.preventDefault();
    void (ready ? save() : look());
  }

  async function upload(e: Event): Promise<void> {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    if (file.size > 512 * 1024) {
      error = t('launch.f.iconSize');
      return;
    }
    try {
      const r = await api<{ icon: string; data: string }>('/launcher/icons', { method: 'POST', body: await file.arrayBuffer() });
      uploadedIcon = r.icon;
      uploaded = r.data;
      set({ icon: r.icon });
      error = '';
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }

  async function hunt(): Promise<void> {
    const query = wanted.trim() || d?.name.trim() || '';
    if (!query || hunting) return;
    hunting = true;
    try {
      hits = (await api<{ icons: { name: string; icon: string; data: string }[] }>('/launcher/collection/search', { method: 'POST', body: JSON.stringify({ query }) })).icons;
      error = '';
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      hunting = false;
    }
  }
  function takeIcon(x: { icon: string; data: string }): void {
    uploaded = x.data;
    uploadedIcon = x.icon;
    set({ icon: x.icon });
  }

  async function forget(): Promise<void> {
    if (!editing?.id) return;
    try {
      await api(`/launcher/services/${editing.id}/certificate`, { method: 'PUT', body: '{"sha256":""}' });
      set({ cert_sha: '' });
      toast(t('launch.f.forgotten'));
    } catch (err) {
      error = failure(err, 'action.failed');
    }
  }
</script>

<dialog bind:this={dialog} class="l-dialog" aria-labelledby="service-title" onclose={() => editing && oncancel()}>
  {#if editing && d}
    <form onsubmit={submit} novalidate>
      <h2 id="service-title">{editing.id === null ? t('launch.f.addTitle') : t('launch.f.editTitle', { name: editing.draft.name })}</h2>
      <label class="l-field">
        {t('launch.f.address')}
        <input bind:this={first} class="l-input mono l-ltr" bind:value={address} maxlength="2000" spellcheck="false" autocomplete="off" autocapitalize="off" aria-describedby="service-look" />
      </label>
      <div id="service-look" aria-live="polite">
        {#if looking}<p class="l-hint">{t('launch.f.looking')}</p>
        {:else if !ready}<p class="l-hint">{t('launch.f.addressHint')}</p>
        {:else if found}
          {@const st = found.status}
          {#if certAsked}
            <p class="l-warn">{t('launch.f.cert', { name: found.cert_for || found.host_name })}</p>
            <p class="mono print"><bdi>{fingerprint(certAsked)}</bdi></p>
            <label class="l-check"><input type="checkbox" bind:checked={trust} /> {t('launch.f.certTrust')}</label>
            <p class="l-hint">{t('launch.f.certNote')}</p>
          {:else if st.state === 'login'}<p class="l-ok">● {t('launch.f.answersLogin')}</p>
          {:else if st.state === 'up' || st.state === 'slow'}<p class="l-ok">● {t('launch.f.answers')}</p>
          {:else}<p class="l-warn">▲ {t(st.code ? 'launch.f.appError' : 'launch.f.silent')}</p>{/if}
          {#if st.redirect}<p class="l-hint">{t('launch.sendsTo', { url: st.redirect })}</p>{/if}
          {#if found.existing && editing.id === null}<p class="l-warn">{t('launch.f.existing', { name: found.existing })}</p>{/if}
        {/if}
      </div>

      {#if ready}
        <div class="l-grid">
          <label class="l-field">{t('launch.f.name')}<input class="l-input" value={d.name} oninput={(e) => set({ name: e.currentTarget.value })} maxlength="80" /></label>
          <label class="l-field">
            {t('launch.f.group')}
            <input class="l-input" value={d.group} oninput={(e) => set({ group: e.currentTarget.value })} maxlength="40" list="service-groups" />
            <datalist id="service-groups">{#each groups as g (g)}<option value={g}></option>{/each}</datalist>
          </label>
          <label class="l-field">
            {t('launch.f.openIn')}
            <select class="l-input" value={d.same_tab ? 'same' : 'new'} onchange={(e) => set({ same_tab: e.currentTarget.value === 'same' })}>
              <option value="new">{t('launch.f.newTab')}</option><option value="same">{t('launch.f.sameTab')}</option>
            </select>
          </label>
          <label class="l-field">
            {t('launch.f.pin')}
            <select class="l-input" value={String(d.pin)} onchange={(e) => set({ pin: Number(e.currentTarget.value) })}>
              <option value="0">{t('launch.f.noPin')}</option>
              {#each [1, 2, 3, 4, 5, 6, 7, 8, 9] as n (n)}<option value={String(n)} disabled={pinned.has(n)}>{n}</option>{/each}
            </select>
          </label>
        </div>
        {#if host}<p class="l-hint">{t('launch.f.host')}: <bdi>{hostName}</bdi></p>{/if}

        <details>
          <summary>{t('launch.f.more')}</summary>
          <div class="more">
            <fieldset>
              <legend>{t('launch.f.icon')}</legend>
              <div class="icons">
                <button type="button" aria-pressed={d.icon === ''} title={t('launch.f.letter')} aria-label={t('launch.f.letter')} onclick={() => set({ icon: '' })}>{initial(d.name)}</button>
                {#each BUILTIN_ICONS as name (name)}
                  <button type="button" aria-pressed={builtinName(d.icon) === name} title={name} aria-label={name} onclick={() => set({ icon: `builtin:${name}` })}><Icon {name} /></button>
                {/each}
                {#if uploaded}
                  <button type="button" aria-pressed={d.icon.startsWith('upload:')} title={t('launch.f.uploaded')} aria-label={t('launch.f.uploaded')} onclick={() => set({ icon: uploadedIcon })}><img src={uploaded} alt="" width="20" height="20" /></button>
                {/if}
              </div>
              <label class="l-field">{t('launch.f.upload')}<input type="file" accept="image/png,image/webp,image/svg+xml,image/jpeg,image/gif,image/x-icon,.svg,.ico" onchange={upload} /></label>
              <label class="l-field" for="service-hunt">{t('launch.f.collection')}</label>
              <div class="hunt">
                <input id="service-hunt" class="l-input" bind:value={wanted} maxlength="80" placeholder={d.name} aria-describedby="service-collection" onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void hunt(); } }} />
                <button type="button" class="l-btn" disabled={hunting} onclick={hunt}>{t(hunting ? 'launch.f.searching' : 'launch.f.searchIcons')}</button>
              </div>
              {#if hits}
                <div class="icons" role="group" aria-label={t('launch.f.hits')}>
                  {#each hits as x (x.name)}<button type="button" aria-pressed={d.icon === x.icon} title={x.name} aria-label={x.name} onclick={() => takeIcon(x)}><img src={x.data} alt="" width="24" height="24" /></button>{/each}
                </div>
                {#if hits.length === 0}<p class="l-hint" role="status">{t('launch.f.noHits')}</p>{/if}
              {/if}
              <p id="service-collection" class="l-hint">{t('launch.f.collectionHint')}</p>
            </fieldset>
            <label class="l-field">{t('launch.f.description')}<input class="l-input" value={d.description} oninput={(e) => set({ description: e.currentTarget.value })} maxlength="200" /></label>
            <div class="l-grid">
              <label class="l-field">
                {t('launch.f.alias')}
                <input class="l-input mono l-ltr" value={d.alias} oninput={(e) => set({ alias: e.currentTarget.value.trim().toLowerCase() })} maxlength="40" spellcheck="false" autocomplete="off" />
              </label>
              <label class="l-field">{t('launch.f.tags')}<input class="l-input" bind:value={tags} maxlength="400" /></label>
            </div>
            <p class="l-hint">{t('launch.f.aliasHint', { go: `/go/${d.alias || 'nas'}`, command: `hearth open ${d.alias || 'nas'}` })}</p>
            <label class="l-field">
              {t('launch.f.moreUrls')}
              <textarea class="l-input mono l-ltr" rows="2" bind:value={more} spellcheck="false"></textarea>
              <span class="l-hint">{t('launch.f.moreUrlsHint')}</span>
            </label>
            <div class="l-grid">
              <label class="l-field">
                {t('launch.f.container')}
                <select class="l-input" value={d.container} onchange={(e) => set({ container: e.currentTarget.value })}>
                  <option value="">{t('launch.f.none')}</option>
                  {#each containers as c (c)}<option value={c}>{c}</option>{/each}
                  {#if d.container && !containers.includes(d.container)}<option value={d.container}>{d.container}</option>{/if}
                </select>
              </label>
              {#if parents.length > 0}
                <label class="l-field">
                  {t('launch.f.parent')}
                  <select class="l-input" value={String(d.parent_id)} onchange={(e) => set({ parent_id: Number(e.currentTarget.value) })}>
                    <option value="0">{t('launch.f.none')}</option>
                    {#each parents as p (p.id)}<option value={String(p.id)}>{p.name}</option>{/each}
                  </select>
                </label>
              {/if}
            </div>
            {#if parents.length > 0}<p class="l-hint">{t('launch.f.parentHint')}</p>{/if}

            <fieldset>
              <legend>{t('launch.f.checks')}</legend>
              <div class="l-row">
                <label class="l-check"><input type="radio" value="page" bind:group={check} /> {t('launch.f.checkPage')}</label>
                <label class="l-check"><input type="radio" value="port" bind:group={check} /> {t('launch.f.checkPort')}</label>
                <label class="l-check"><input type="radio" value="none" bind:group={check} /> {t('launch.f.checkNone')}</label>
              </div>
              {#if check !== 'none'}
                <div class="l-grid">
                  {#if check === 'port'}
                    <label class="l-field">{t('launch.f.port')}<input class="l-input" type="number" min="1" max="65535" step="1" bind:value={port} /></label>
                  {:else}
                    <label class="l-field">{t('launch.f.path')}<input class="l-input mono l-ltr" value={d.check_path} oninput={(e) => set({ check_path: e.currentTarget.value.trim() })} placeholder="/" maxlength="500" spellcheck="false" /></label>
                    <label class="l-field">
                      {t('launch.f.method')}
                      <select class="l-input" value={d.check_method} onchange={(e) => set({ check_method: e.currentTarget.value })}>
                        <option value="">{t('launch.f.auto')}</option><option value="GET">GET</option><option value="HEAD">HEAD</option>
                      </select>
                    </label>
                    <label class="l-field">{t('launch.f.codes')}<input class="l-input mono l-ltr" value={d.check_codes} oninput={(e) => set({ check_codes: e.currentTarget.value.trim() })} maxlength="100" spellcheck="false" /></label>
                  {/if}
                  <label class="l-field">{t('launch.f.timeout')}<input class="l-input" type="number" min="1" max="30" step="1" placeholder="5" bind:value={timeout} /></label>
                </div>
                {#if check === 'page'}
                  <p class="l-hint">{t('launch.f.codesHint')}</p>
                  <label class="l-check"><input type="checkbox" checked={d.login_down} onchange={(e) => set({ login_down: e.currentTarget.checked })} /> {t('launch.f.loginDown')}</label>
                {/if}
                <label class="l-check"><input type="checkbox" checked={d.alert} onchange={(e) => set({ alert: e.currentTarget.checked })} /> {t('launch.f.alert')}</label>
                <p class="l-hint">{t('launch.f.alertHint')}</p>
              {/if}
              {#if d.cert_sha}<button type="button" class="l-btn" onclick={forget}>{t('launch.f.forget')}</button>{/if}
            </fieldset>
          </div>
        </details>
      {/if}

      {#if error}<p class="l-err" role="alert">{error}</p>{/if}
      <div class="l-row l-end">
        <button type="button" class="l-btn" onclick={() => oncancel()}>{t('launch.f.cancel')}</button>
        {#if ready}
          <button bind:this={saveButton} type="submit" class="l-btn primary" disabled={saving || d.name.trim() === ''}>{t(saving ? 'launch.f.saving' : 'launch.f.save')}</button>
        {:else}
          <button type="submit" class="l-btn primary" disabled={looking || address.trim() === ''}>{t('launch.f.look')}</button>
        {/if}
      </div>
    </form>
  {/if}
</dialog>

<style>
  #service-look {
    display: grid;
    gap: var(--space-1);
    min-height: 20px;
  }
  #service-look p {
    margin: 0;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .print {
    font-size: 12px;
  }
  summary {
    cursor: pointer;
    font-size: 13px;
    min-height: 24px;
  }
  .more {
    display: grid;
    gap: var(--space-3);
    margin-top: var(--space-3);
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
  .hunt {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: var(--space-2);
  }
  .icons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .icons button {
    display: grid;
    place-items: center;
    width: 34px;
    height: 34px;
    font: inherit;
    font-weight: 600;
    color: var(--text);
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    cursor: pointer;
  }
  .icons button[aria-pressed='true'] {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }
  .icons img {
    object-fit: contain;
  }
</style>
