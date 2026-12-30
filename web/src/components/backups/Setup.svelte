<script lang="ts">
  import { onMount } from 'svelte';
  import { disks, job, lookOf, missing, plainHttp, remotes, save, targetOf, type Answer, type Backup, type Job, type Kind, type Look, type Plan, type View, type Volume } from '../../lib/backups';
  import { bytes } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';
  import Install from './Install.svelte';
  import Progress from './Progress.svelte';
  import { why, word } from './words';

  // One page with good defaults (docs/specs/plus.md C4): what, where, when.
  // Saving it looks at the target first and makes the repository after that.
  let { view, backup, onclose, onkit, onsaved }: { view: View; backup: Backup | null; onclose: () => void; onkit: (id: string) => void; onsaved: () => void } = $props();

  // The form starts from what it is opened with.
  // svelte-ignore state_referenced_locally
  const start: Plan = backup ?? view.defaults;
  const planOf = (b: Plan): Plan => ({ id: b.id, name: b.name, folders: [...b.folders], skip: [...b.skip], target: b.target, when: b.when, hour: b.hour, metered: b.metered, leave_out: b.leave_out, keep: { ...b.keep }, weeks: b.weeks, same: b.same });
  let plan = $state<Plan>({ ...planOf(start), name: start.name || t('fb.name') });
  let kind = $state<Kind>(start.target.kind || 'disk');
  let f = $state<Record<string, string>>({ path: 'hearth-backup', ...Object.fromEntries(Object.entries(start.target).map(([k, v]) => [k, String(v)])) });
  let keyID = $state('');
  let secret = $state('');
  let old = $state(false);
  let password = $state('');
  let folder = $state('');

  let look = $state.raw<Partial<Look>>({});
  let vols = $state.raw<Volume[]>([]);
  let clouds = $state.raw<string[]>([]);
  let running = $state.raw<Job | undefined>();
  let busy = $state<'' | 'look' | 'place' | 'init'>('');
  let failed = $state('');
  let detail = $state('');
  let place = $state.raw<Answer['place'] | null>(null);
  let need = $state('');
  let alive = true;

  const kinds: Kind[] = ['disk', 'folder', 'sftp', 's3', 'b2', 'rest', 'rclone'];
  const tools = $derived([...(view.restic ? [] : ['restic']), ...(kind === 'rclone' && !view.rclone ? ['rclone'] : [])]);
  const vol = $derived(vols.find((v) => v.uuid === f.uuid));
  const same = $derived((place?.same ?? []).length > 0);
  const cloud = $derived(kind === 's3' || kind === 'b2' || kind === 'rest');
  const network = $derived(kind !== 'disk' && kind !== 'folder');
  const kept = $derived(!!backup && backup.target.kind === kind && (kind === 'b2' || backup.target.url === f.url));

  const tick = (j: Job | undefined): void => void (running = j);
  const ok = (): boolean => alive;

  async function measure(): Promise<void> {
    if (busy) return;
    busy = 'look';
    failed = detail = '';
    try {
      const a = await job('look', '', { ...$state.snapshot(plan), id: '', name: '', target: { kind: 'folder' } }, tick, ok);
      if (a.look) look = a.look;
      else failed = word(a.code);
    } catch (err) {
      if (alive) failed = why(err);
    } finally {
      busy = '';
      running = undefined;
    }
  }

  onMount(() => {
    void disks().then((l) => (vols = l)).catch(() => {});
    void remotes().then((l) => (clouds = l)).catch(() => {});
    if (backup) void lookOf(backup.id).then((l) => (look = l)).catch(() => {});
    else if (!view.job) void measure();
    return () => {
      alive = false;
    };
  });

  function toggle(path: string, on: boolean): void {
    plan.skip = on ? plan.skip.filter((s) => s !== path) : [...plan.skip, path];
  }
  function add(): void {
    const p = folder.trim().replace(/\/+$/, '');
    if (p.startsWith('/') && !plan.folders.includes(p)) {
      plan.folders = [...plan.folders, p];
      folder = '';
      void measure();
    }
  }
  function drop(p: string): void {
    plan.folders = plan.folders.filter((x) => x !== p);
    plan.skip = plan.skip.filter((s) => !s.startsWith(`${p}/`));
    void measure();
  }

  async function submit(): Promise<void> {
    failed = detail = '';
    need = missing(kind, f);
    if (need) {
      document.getElementById(`fb-${need}`)?.focus();
      return;
    }
    busy = 'place';
    try {
      const target = targetOf(kind, f);
      const body: Plan = { ...$state.snapshot(plan), target, same: plan.same && same, when: kind !== 'disk' && plan.when === 'plugged' ? 'daily' : plan.when };
      const { id } = await save(body, { id: keyID.trim(), secret }, old ? password : '');
      plan.id = id;
      secret = '';
      onsaved();
      if (backup?.ready_at && JSON.stringify(targetOf(backup.target.kind, Object.fromEntries(Object.entries(backup.target).map(([k, v]) => [k, String(v)])))) === JSON.stringify(target) && !old) {
        onclose();
        return;
      }
      if (!place || !body.same) {
        const a = await job('place', id, undefined, tick, ok);
        place = a.place ?? null;
        if (a.code || !place) return void ((failed = word(a.code)), (detail = a.detail));
        if (place.inside) return void (failed = word('inside'));
        if (!place.writable) return void (failed = word('no_place'));
        if (place.exists && !old) return void ((old = true), (failed = t('fb.existsBody')));
        if ((place.same ?? []).length > 0) return; // the warning asks
      }
      busy = 'init';
      const a = await job('init', id, undefined, tick, ok);
      if (a.code) return void ((failed = word(a.code)), (detail = a.detail));
      onkit(id);
    } catch (err) {
      if (alive) failed = why(err);
    } finally {
      busy = '';
      running = undefined;
    }
  }

  const short = (p: string): string => (p.startsWith(`${view.home}/`) ? p.slice(view.home.length + 1) : p);
</script>

{#snippet field(name: string, type = 'text', required = true)}
  <label for="fb-{name}">{t(`fb.f.${name}` as MessageKey)}</label>
  <input id="fb-{name}" {type} dir="ltr" autocomplete="off" spellcheck="false" {required} aria-invalid={need === name} value={f[name] ?? ''} oninput={(e) => { f[name] = e.currentTarget.value; place = null; }} />
{/snippet}

<p><button type="button" class="btn small" onclick={onclose}>{t('fb.back')}</button></p>
<h1>{t(backup ? 'fb.edit' : 'fb.setup')}</h1>
{#if tools[0]}<Install name={tools[0]} ondone={onsaved} />{/if}
<form onsubmit={(e) => { e.preventDefault(); void submit(); }}>
  <section class="card" aria-labelledby="fb-what">
    <h2 id="fb-what">{t('fb.what')}</h2>
    <label for="fb-name">{t('fb.f.name')}</label>
    <input id="fb-name" maxlength="40" required bind:value={plan.name} />
    <ul class="folders">
      {#each plan.folders as p (p)}<li><bdi dir="ltr">{p}</bdi>{#if plan.folders.length > 1}
        <button type="button" class="btn small" onclick={() => drop(p)} aria-label={t('fb.dropFolder', { path: p })}>{t('fb.drop')}</button>{/if}</li>{/each}
    </ul>
    <div class="row">
      <input aria-label={t('fb.addFolder')} placeholder="/srv/photos" dir="ltr" bind:value={folder} onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } }} />
      <button type="button" class="btn small" disabled={!folder.trim().startsWith('/') || !!busy} onclick={add}>{t('fb.addFolder')}</button>
    </div>
    <label class="check"><input type="checkbox" bind:checked={plan.leave_out} onchange={() => void measure()} disabled={!!busy} /> {t('fb.leaveOut')}</label>
    <p class="muted">{t('fb.leaveOutBody')}</p>
    {#if busy === 'look' && running}<Progress job={running} />{/if}
    {#if look.parts}
      <p><strong>{t('fb.holds', { size: bytes(look.bytes ?? 0) })}</strong> {#if (look.saved ?? 0) > 0}{t('fb.saves', { size: bytes(look.saved ?? 0) })}{/if}</p>
      {#if (look.left ?? []).length > 0}
        <ul class="muted">{#each look.left ?? [] as l (l.why)}<li>{t(`fb.left.${l.why}` as MessageKey)}: {bytes(l.bytes)} <bdi dir="ltr">{l.examples.slice(0, 3).map(short).join(', ')}{l.count > 3 ? ' …' : ''}</bdi></li>{/each}</ul>
      {/if}
      {#if (look.unread ?? 0) > 0}<p class="muted">{t('fb.unreadable', { n: look.unread ?? 0 })}</p>{/if}
      {#if (look.remote ?? []).length > 0}<p class="muted">{t('fb.remote')} <bdi dir="ltr">{(look.remote ?? []).join(', ')}</bdi></p>{/if}
      <details>
        <summary>{t('fb.parts', { n: look.parts.length })}</summary>
        <ul class="parts">
          {#each look.parts as p (p.path)}
            <li>{#if plan.folders.includes(p.path)}<span>{t('fb.rest')}</span>{:else}<label><input type="checkbox" checked={!plan.skip.includes(p.path)} onchange={(e) => toggle(p.path, e.currentTarget.checked)} /> <bdi dir="ltr">{short(p.path)}</bdi></label>{/if}
              <span class="muted">{bytes(p.bytes)}</span></li>
          {/each}
        </ul>
      </details>
    {:else if busy !== 'look'}
      <button type="button" class="btn small" disabled={!!busy} onclick={() => void measure()}>{t('fb.measure')}</button>
    {/if}
  </section>

  <section class="card" aria-labelledby="fb-to">
    <h2 id="fb-to">{t('fb.where')}</h2>
    <label for="fb-kind">{t('fb.f.kind')}</label>
    <select id="fb-kind" bind:value={kind} onchange={() => { place = null; plan.same = false; old = false; failed = ''; f.path = kind === 'folder' ? '' : 'hearth-backup'; }}>
      {#each kinds as k (k)}<option value={k}>{t(`fb.kind.${k}` as MessageKey)}</option>{/each}
    </select>
    {#if kind === 'disk'}
      {#if vols.length === 0}<p>{t('fb.noDisks')}</p>{/if}
      <label for="fb-uuid">{t('fb.f.uuid')}</label>
      <select id="fb-uuid" required value={f.uuid ?? ''} onchange={(e) => { f.uuid = e.currentTarget.value; place = null; }}>
        <option value="">{t('fb.choose')}</option>
        {#if f.uuid && !vol}<option value={f.uuid}>{f.uuid} – {t('fb.unplugged')}</option>{/if}
        {#each vols as v (v.uuid)}<option value={v.uuid}>{v.label || v.model || v.uuid} – {bytes(v.size)}, {v.fs}{v.removable ? '' : ` – ${t('fb.builtin')}`}</option>{/each}
      </select>
      {@render field('path')}
    {:else if kind === 'folder'}
      {@render field('path')}
    {:else if kind === 'sftp'}
      {@render field('host')}
      {@render field('user')}
      {@render field('port', 'number', false)}
      {@render field('path')}
      <p class="muted">{t('fb.sftpBody')}</p>
    {:else if kind === 's3'}
      {@render field('url')}
      {@render field('bucket')}
      {@render field('region', 'text', false)}
      {@render field('path', 'text', false)}
    {:else if kind === 'b2'}
      {@render field('bucket')}
      {@render field('path', 'text', false)}
    {:else if kind === 'rest'}
      {@render field('url')}
    {:else}
      {#if clouds.length === 0}<p>{t('fb.noRemotes')} <code dir="ltr">rclone config</code></p>{/if}
      <label for="fb-remote">{t('fb.f.remote')}</label>
      <select id="fb-remote" required value={f.remote ?? ''} onchange={(e) => { f.remote = e.currentTarget.value; place = null; }}>
        <option value="">{t('fb.choose')}</option>
        {#each clouds as r (r)}<option value={r}>{r}</option>{/each}
      </select>
      {@render field('path')}
    {/if}
    {#if cloud}
      <label for="fb-id">{t(kind === 'rest' ? 'fb.f.restUser' : 'fb.f.keyID')}</label>
      <input id="fb-id" dir="ltr" autocomplete="off" spellcheck="false" bind:value={keyID} required={kind !== 'rest' && !kept} />
      <label for="fb-secret">{t(kind === 'rest' ? 'fb.f.restPassword' : 'fb.f.secret')}</label>
      <input id="fb-secret" type="password" dir="ltr" autocomplete="new-password" bind:value={secret} required={kind !== 'rest' && !kept} />
      <p class="muted">{t(kept ? 'fb.keysKept' : 'fb.keysBody')}</p>
    {/if}
    {#if plainHttp(kind, f)}<p class="bad">{t('fb.http')}</p>{/if}
    {#if place && !place.inside}
      {#if place.free >= 0}<p>{t('fb.free', { size: bytes(place.free) })}</p>{/if}
      {#if same}
        <div class="danger" role="alert">
          <p><strong>{t('fb.sameTitle')}</strong> {t('fb.sameBody', { disk: (place.same ?? []).join(', ') })}</p>
          <label class="check"><input type="checkbox" bind:checked={plan.same} /> {t('fb.sameYes')}</label>
        </div>
      {:else if place.unknown}<p class="bad">{t('fb.sameUnknown')}</p>
      {:else if !place.network}<p class="ok"><span aria-hidden="true">●</span> {t('fb.otherDisk')}</p>{/if}
    {/if}
    <label class="check"><input type="checkbox" bind:checked={old} /> {t('fb.old')}</label>
    {#if old}
      <label for="fb-pw">{t('fb.f.password')}</label>
      <input id="fb-pw" type="password" dir="ltr" autocomplete="off" required minlength="4" bind:value={password} />
    {/if}
  </section>

  <section class="card" aria-labelledby="fb-when">
    <h2 id="fb-when">{t('fb.when')}</h2>
    <fieldset>
      <legend class="visually-hidden">{t('fb.when')}</legend>
      <label><input type="radio" name="fb-w" value="daily" bind:group={plan.when} /> {t('fb.when.daily')}</label>
      {#if kind === 'disk'}<label><input type="radio" name="fb-w" value="plugged" bind:group={plan.when} /> {t('fb.when.plugged')}</label>{/if}
      <label><input type="radio" name="fb-w" value="hand" bind:group={plan.when} /> {t('fb.when.hand')}</label>
    </fieldset>
    {#if plan.when === 'daily'}<label class="row" for="fb-hour">{t('fb.hour')} <input id="fb-hour" type="number" min="0" max="23" required bind:value={plan.hour} /></label>{/if}
    <p class="muted">{t('fb.whenBody')}</p>
    {#if network}<label class="check"><input type="checkbox" bind:checked={plan.metered} /> {t('fb.metered')}</label>{/if}
    <details>
      <summary>{t('fb.keep')}</summary>
      <div class="row">
        {#each ['daily', 'weekly', 'monthly'] as const as k (k)}
          <label class="row" for="fb-k-{k}">{t(`fb.keep.${k}` as MessageKey)} <input id="fb-k-{k}" type="number" min={k === 'daily' ? 1 : 0} max="200" required bind:value={plan.keep[k]} /></label>
        {/each}
      </div>
      <p class="muted">{t('fb.keepBody')}</p>
    </details>
  </section>

  {#if failed}<div class="danger" role="alert"><p>{failed}</p>{#if detail}<p class="muted"><bdi dir="ltr">{detail}</bdi></p>{/if}</div>{/if}
  {#if running && busy !== 'look'}<Progress job={running} />{/if}
  <div class="row"><button type="submit" class="btn primary" disabled={!!busy || tools.length > 0 || (same && !plan.same)}>{t(busy && busy !== 'look' ? 'fb.checking' : same ? 'fb.anyway' : backup?.ready_at ? 'fb.save' : 'fb.go')}</button></div>
</form>

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); margin-bottom: var(--space-3); min-width: 0; }
  h1 { font-size: 22px; }
  h2 { font-size: 15px; margin: 0 0 var(--space-1); }
  p, label, li, summary { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: var(--space-1) 0; }
  label { display: block; margin-top: var(--space-2); }
  fieldset { border: 0; margin: 0; padding: 0; }
  fieldset label { margin-top: 2px; }
  .row { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
  ul { margin: var(--space-1) 0; padding-inline-start: var(--space-4); }
  .folders, .parts { list-style: none; padding: 0; }
  .parts li { display: flex; justify-content: space-between; gap: var(--space-2); max-width: 40em; }
  .parts label { margin: 0; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .ok { color: var(--ok); }
  .bad { color: var(--crit); }
  .danger { border: 1px solid var(--crit); border-radius: var(--radius-m); padding: var(--space-2) var(--space-3); margin: var(--space-2) 0; }
  .danger strong { color: var(--crit); }
  input:not([type='checkbox'], [type='radio']), select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); width: 26em; max-width: 100%; }
  input[type='number'] { width: 6em; }
  input[aria-invalid='true'] { border-color: var(--crit); }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
