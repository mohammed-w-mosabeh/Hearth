<script lang="ts">
  import { onMount } from 'svelte';
  import { disks, plainHttp, systemSetup, targetOf, type Volume } from '../../lib/backups';
  import { bytes } from '../../lib/format';
  import { t, type MessageKey } from '../../lib/i18n';
  import type { SystemPlan } from '../../lib/backups';
  import { why, word } from './words';

  // The backup of root's part: where and when. Its folder there is always the
  // same, since root makes none that a page names.
  let { plan, onclose, ondone }: { plan: SystemPlan | null; onclose: () => void; ondone: (kit: boolean) => void } = $props();

  type Kind = 'disk' | 's3' | 'rest';
  // svelte-ignore state_referenced_locally
  const start = plan;
  let kind = $state<Kind>((start?.target.kind as Kind | undefined) ?? 'disk');
  let f = $state<Record<string, string>>(Object.fromEntries(Object.entries(start?.target ?? {}).map(([k, v]) => [k, String(v)])));
  let when = $state(start?.when ?? 'daily');
  let metered = $state(start?.metered ?? false);
  let keyID = $state('');
  let secret = $state('');
  let old = $state(false);
  let password = $state('');
  let same = $state<string | null>(null);
  let yes = $state(false);
  let busy = $state(false);
  let failed = $state('');
  let detail = $state('');
  let vols = $state.raw<Volume[]>([]);

  const kept = $derived(start?.target.kind === kind && start.target.url === f.url);
  onMount(() => void disks().then((l) => (vols = l)).catch(() => {}));

  async function submit(): Promise<void> {
    busy = true;
    failed = detail = '';
    try {
      const target = targetOf(kind, f);
      delete target.path; // the folder there is Hearth’s own
      const a = await systemSetup({ target, when, metered, same: yes, keys: { id: keyID.trim(), secret }, password: old ? password : '' });
      if (a.code === '') return void ondone(!old);
      if (a.code === 'same') return void (same = a.detail);
      failed = a.code === 'password' && !old ? t('fb.sys.exists') : word(a.code);
      detail = a.detail;
      if (a.code === 'password') old = true;
    } catch (err) {
      failed = why(err);
    } finally {
      busy = false;
    }
  }
  const other = (): void => {
    same = null;
    yes = false;
  };
</script>

{#snippet field(name: string, required = true)}
  <label for="fs-{name}">{t(`fb.f.${name}` as MessageKey)}</label>
  <input id="fs-{name}" dir="ltr" autocomplete="off" spellcheck="false" {required} value={f[name] ?? ''} oninput={(e) => { f[name] = e.currentTarget.value; other(); }} />
{/snippet}

<p><button type="button" class="btn small" onclick={onclose}>{t('fb.back')}</button></p>
<h1>{t(plan ? 'fb.edit' : 'fb.sys.setup')}</h1>
<form class="card" onsubmit={(e) => { e.preventDefault(); void submit(); }}>
  <p>{t('fb.sys.what')}</p>
  <label for="fs-kind">{t('fb.f.kind')}</label>
  <select id="fs-kind" bind:value={kind} onchange={other}>
    {#each ['disk', 's3', 'rest'] as k (k)}<option value={k}>{t(`fb.kind.${k}` as MessageKey)}</option>{/each}
  </select>
  {#if kind === 'disk'}
    {#if vols.length === 0}<p>{t('fb.noDisks')}</p>{/if}
    <label for="fs-uuid">{t('fb.f.uuid')}</label>
    <select id="fs-uuid" required value={f.uuid ?? ''} onchange={(e) => { f.uuid = e.currentTarget.value; other(); }}>
      <option value="">{t('fb.choose')}</option>
      {#if f.uuid && !vols.some((v) => v.uuid === f.uuid)}<option value={f.uuid}>{f.uuid} – {t('fb.unplugged')}</option>{/if}
      {#each vols as v (v.uuid)}<option value={v.uuid}>{v.label || v.model || v.uuid} – {bytes(v.size)}, {v.fs}{v.removable ? '' : ` – ${t('fb.builtin')}`}</option>{/each}
    </select>
  {:else}
    {@render field('url')}
    {#if kind === 's3'}{@render field('bucket')}{@render field('region', false)}{/if}
    <label for="fs-id">{t(kind === 'rest' ? 'fb.f.restUser' : 'fb.f.keyID')}</label>
    <input id="fs-id" dir="ltr" autocomplete="off" spellcheck="false" bind:value={keyID} required={kind === 's3' && !kept} />
    <label for="fs-secret">{t(kind === 'rest' ? 'fb.f.restPassword' : 'fb.f.secret')}</label>
    <input id="fs-secret" type="password" dir="ltr" autocomplete="new-password" bind:value={secret} required={kind === 's3' && !kept} />
    <p class="muted">{t(kept ? 'fb.keysKept' : 'fb.sys.keys')}</p>
    {#if plainHttp(kind, f)}<p class="bad">{t('fb.http')}</p>{/if}
  {/if}
  {#if same !== null}
    <div class="danger" role="alert">
      <p><strong>{t('fb.sameTitle')}</strong> {same ? t('fb.sys.same', { disk: same }) : t('fb.sameUnknown')}</p>
      <label class="check"><input type="checkbox" bind:checked={yes} /> {t('fb.sameYes')}</label>
    </div>
  {/if}
  <label class="check"><input type="checkbox" bind:checked={old} /> {t('fb.old')}</label>
  {#if old}
    <label for="fs-pw">{t('fb.f.password')}</label>
    <input id="fs-pw" type="password" dir="ltr" autocomplete="off" required bind:value={password} />
  {/if}
  <fieldset>
    <legend>{t('fb.when')}</legend>
    {#each ['daily', 'weekly', 'hand'] as const as w (w)}<label class="check"><input type="radio" name="fs-w" value={w} bind:group={when} /> {t(w === 'weekly' ? 'fb.sys.weekly' : `fb.when.${w}` as MessageKey)}</label>{/each}
  </fieldset>
  {#if kind !== 'disk'}<label class="check"><input type="checkbox" bind:checked={metered} /> {t('fb.metered')}</label>{/if}
  <p class="muted">{t('fb.sys.asks')}</p>
  {#if failed}<div class="danger" role="alert"><p>{failed}</p>{#if detail}<p class="muted"><bdi dir="ltr">{detail}</bdi></p>{/if}</div>{/if}
  <button type="submit" class="btn primary" disabled={busy || (same !== null && !yes)}>{t(busy ? 'fb.checking' : same !== null ? 'fb.anyway' : 'fb.go')}</button>
</form>

<style>
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-m); padding: var(--space-3) var(--space-4); min-width: 0; }
  h1 { font-size: 22px; }
  p, label, legend { font-size: 13px; overflow-wrap: anywhere; }
  p { margin: var(--space-1) 0; max-width: 75ch; }
  label { display: block; margin-top: var(--space-2); }
  fieldset { border: 0; margin: var(--space-3) 0; padding: 0; }
  legend { font-weight: 600; padding: 0; }
  fieldset label { margin-top: 2px; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .bad { color: var(--crit); }
  .danger { border: 1px solid var(--crit); border-radius: var(--radius-m); padding: var(--space-2) var(--space-3); margin: var(--space-2) 0; }
  .danger strong { color: var(--crit); }
  input:not([type='checkbox'], [type='radio']), select { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-2); width: 26em; max-width: 100%; }
  .btn { font: inherit; font-size: 13px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-1) var(--space-3); cursor: pointer; margin-top: var(--space-1); }
  .btn.small { font-size: 12px; padding: 2px var(--space-2); }
  .btn.primary { border-color: var(--accent); color: var(--accent); }
  .btn:disabled { opacity: 0.6; cursor: default; }
</style>
