<script lang="ts">
  import type { Item } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { data } from '../lib/format';
  import {
    addable,
    MB,
    networkLabel,
    periodKey,
    usersOf,
    type Action,
    type FailMode,
    type HissaApp,
    type HissaProfile,
    type HissaRule,
    type SavedNetwork,
  } from '../lib/hissa';
  import { t } from '../lib/i18n';
  import { toast } from '../lib/toast.svelte';

  // Hissa's profiles: which apps may use a metered network. The page owns
  // the lists and the confirm dialog; this card edits one profile at a time.
  let {
    profiles,
    networks,
    apps,
    appName,
    setRule,
    onlimits,
    busy = $bindable(),
    onsaved,
    ondeleted,
    onask,
  }: {
    profiles: HissaProfile[];
    networks: SavedNetwork[];
    apps: HissaApp[];
    appName: (key: string, name: string) => string;
    setRule: (p: HissaProfile, key: string, action: string) => Promise<void>;
    onlimits: (p: HissaProfile, key: string, name: string) => void;
    busy: boolean;
    onsaved: (p: HissaProfile, applied: boolean) => void;
    ondeleted: (id: number) => void;
    onask: (a: { items: Item[]; title: string; body: string; verb: string; run: () => Promise<void> }) => void;
  } = $props();

  interface Draft {
    id: number;
    name: string;
    default_action: Action;
    fail_mode: FailMode;
    defer_updates: boolean;
  }

  let dialog = $state<HTMLDialogElement>();
  let draft = $state<Draft | null>(null);
  let error = $state('');
  /** The app chosen in each profile's "add rule" row. */
  let picked = $state<Record<number, string>>({});

  function open(p?: HissaProfile): void {
    draft = p
      ? { id: p.id, name: p.name, default_action: p.default_action, fail_mode: p.fail_mode, defer_updates: p.defer_updates }
      : { id: 0, name: '', default_action: 'block', fail_mode: 'open', defer_updates: true };
    error = '';
    dialog?.showModal();
  }

  async function send(d: Draft): Promise<void> {
    busy = true;
    try {
      const { id, ...body } = d;
      const r = await api<{ profile: HissaProfile; applied: boolean }>(id ? `/hissa/profiles/${id}` : '/hissa/profiles', {
        method: id ? 'PUT' : 'POST',
        body: JSON.stringify(body),
      });
      dialog?.close();
      onsaved(r.profile, r.applied);
    } catch (err) {
      error = failure(err, 'hissa.profile.failed');
      // After a confirm the form is closed: show it again with the reason.
      draft = d;
      if (!dialog?.open) dialog?.showModal();
    } finally {
      busy = false;
    }
  }

  // "200 kB/s, session 50 MB": what holds the app back besides its action.
  const limitText = (r: HissaRule): string =>
    [
      ...(r.action === 'throttle' ? [t('hissa.limits.kbs', { n: r.rate_kb })] : []),
      ...(['session', 'day', 'cycle'] as const)
        .filter((p) => r[`${p}_mb`] > 0)
        .map((p) => t('hissa.limits.cap', { period: t(periodKey(p)), size: data(r[`${p}_mb`] * MB) })),
    ].join(' · ');

  const networkItems = (id: number): Item[] => usersOf(networks, id).map((n) => ({ id: String(n.id), name: networkLabel(n) }));

  function save(): void {
    if (!draft) return;
    const d = { ...draft };
    const before = profiles.find((p) => p.id === d.id);
    const items = networkItems(d.id);
    // Starting to block apps on a network in use is confirmed first.
    if (before && items.length > 0 && d.default_action === 'block' && before.default_action !== 'block') {
      dialog?.close();
      onask({
        items,
        title: t('hissa.profiles.block.title', { name: d.name }),
        body: t('hissa.profiles.block.body'),
        verb: t('hissa.profiles.block.verb'),
        run: () => send(d),
      });
      return;
    }
    void send(d);
  }

  function remove(p: HissaProfile): void {
    const items = networkItems(p.id);
    onask({
      items: items.length > 0 ? items : [{ id: 'profile', name: p.name }],
      title: t('hissa.profiles.delete.title', { name: p.name }),
      body: t('hissa.profiles.delete.body'),
      verb: t('hissa.profiles.delete'),
      run: async () => {
        busy = true;
        try {
          const r = await api<{ applied: boolean }>(`/hissa/profiles/${p.id}`, { method: 'DELETE' });
          ondeleted(p.id);
          toast(t(r.applied ? 'hissa.profiles.deleted' : 'hissa.profile.unsent'));
        } catch (err) {
          toast(failure(err, 'hissa.profile.failed'), { tone: 'error' });
        } finally {
          busy = false;
        }
      },
    });
  }

  async function add(p: HissaProfile): Promise<void> {
    const key = picked[p.id];
    if (!key) return;
    // The new rule says the opposite of the default, else it changes nothing.
    await setRule(p, key, p.default_action === 'block' ? 'allow' : 'block');
    picked[p.id] = '';
  }
</script>

<section class="card" aria-labelledby="hissa-profiles">
  <h2 id="hissa-profiles">{t('hissa.profiles.title')}</h2>
  <p class="muted">{t('hissa.profiles.intro')}</p>
  {#if profiles.length === 0}<p class="muted">{t('hissa.profiles.empty')}</p>{/if}
  {#each profiles as p (p.id)}
    {@const users = usersOf(networks, p.id)}
    <details>
      <summary>
        <b>{p.name}</b>
        <span class="muted">
          · {t(p.default_action === 'block' ? 'hissa.default.block' : 'hissa.default.allow')} · {t('hissa.profiles.rules', {
            n: p.rules.length,
          })}
        </span>
      </summary>
      <p class="muted">
        {users.length > 0 ? t('hissa.profiles.usedby', { names: users.map(networkLabel).join(', ') }) : t('hissa.profiles.unused')}
      </p>
      <p class="muted">{t(p.fail_mode === 'closed' ? 'hissa.fail.closed' : 'hissa.fail.open')}</p>
      <p class="muted">{t(p.defer_updates ? 'hissa.form.defer' : 'hissa.form.nodefer')}</p>
      {#if p.rules.length === 0}
        <p class="muted">{t('hissa.profiles.norules')}</p>
      {:else}
        <ul>
          {#each p.rules as r (r.key)}
            {@const name = appName(r.key, r.name)}
            <li>
              <span class="app">
                {name} <span class="muted mono key" dir="ltr">{r.key}</span>
                {#if limitText(r)}<br /><span class="muted key">{limitText(r)}</span>{/if}
              </span>
              <select
                aria-label={t('hissa.action.for', { name })}
                value={r.action}
                disabled={busy}
                onchange={(e) => {
                  const v = e.currentTarget.value;
                  e.currentTarget.value = r.action;
                  if (v === 'throttle') onlimits(p, r.key, name);
                  else void setRule(p, r.key, v);
                }}
              >
                <option value="allow">{t('hissa.action.allow')}</option>
                <option value="throttle">{t('hissa.action.throttle')}</option>
                <option value="block">{t('hissa.action.block')}</option>
              </select>
              <button
                type="button"
                disabled={busy}
                aria-label={t('hissa.limits.for', { name })}
                onclick={() => onlimits(p, r.key, name)}>{t('hissa.limits.button')}</button
              >
              <button
                type="button"
                disabled={busy}
                aria-label={t('hissa.rule.removefor', { name })}
                onclick={() => void setRule(p, r.key, 'default')}>{t('hissa.rule.remove')}</button
              >
            </li>
          {/each}
        </ul>
      {/if}
      <div class="row">
        <select aria-label={t('hissa.rule.app')} bind:value={() => picked[p.id] ?? '', (v) => (picked[p.id] = v)} disabled={busy}>
          <option value="">{t('hissa.rule.choose')}</option>
          {#each addable(p, apps, profiles) as a (a.key)}
            <option value={a.key}>{appName(a.key, a.name)}</option>
          {/each}
        </select>
        <button type="button" disabled={busy || !picked[p.id]} onclick={() => void add(p)}>{t('hissa.rule.add')}</button>
      </div>
      <div class="row">
        <button type="button" disabled={busy} onclick={() => open(p)}>{t('hissa.profiles.edit')}</button>
        <button type="button" disabled={busy} onclick={() => remove(p)}>{t('hissa.profiles.delete')}</button>
      </div>
    </details>
  {/each}
  <button type="button" class="new" disabled={busy} onclick={() => open()}>{t('hissa.profiles.add')}</button>
</section>

<dialog bind:this={dialog} aria-labelledby="hissa-form-title" onclose={() => (draft = null)}>
  {#if draft}
    <form
      method="dialog"
      onsubmit={(e) => {
        e.preventDefault();
        if (!busy) save();
      }}
    >
      <h2 id="hissa-form-title">{t(draft.id ? 'hissa.form.edit' : 'hissa.form.add')}</h2>
      <label>
        {t('hissa.form.name')}
        <input type="text" bind:value={draft.name} maxlength="64" required autocomplete="off" />
      </label>
      <label>
        {t('hissa.form.default')}
        <select bind:value={draft.default_action}>
          <option value="allow">{t('hissa.action.allow')}</option>
          <option value="block">{t('hissa.action.block')}</option>
        </select>
      </label>
      <label>
        {t('hissa.form.fail')}
        <select bind:value={draft.fail_mode}>
          <option value="open">{t('hissa.fail.open')}</option>
          <option value="closed">{t('hissa.fail.closed')}</option>
        </select>
      </label>
      {#if draft.fail_mode === 'closed'}<p class="muted">{t('hissa.fail.closed.hint')}</p>{/if}
      <label class="check">
        <input type="checkbox" bind:checked={draft.defer_updates} />
        {t('hissa.form.defer')}
      </label>
      <p class="muted">{t('hissa.form.defer.hint')}</p>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <div class="row end">
        <button type="button" onclick={() => dialog?.close()}>{t('confirm.cancel')}</button>
        <button type="submit" class="primary" disabled={busy || draft.name.trim() === ''}>{t('hissa.form.save')}</button>
      </div>
    </form>
  {/if}
</dialog>

<style>
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-3) var(--space-4);
    margin-top: var(--space-4);
  }
  h2 {
    margin: 0 0 var(--space-2);
    font-size: 1rem;
  }
  p {
    margin: var(--space-1) 0;
  }
  .muted {
    color: var(--text-muted);
  }
  .key {
    font-size: 12px;
  }
  details {
    border-top: 1px solid var(--border);
    padding: var(--space-2) 0;
  }
  summary {
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  ul {
    list-style: none;
    margin: var(--space-2) 0;
    padding: 0;
  }
  li,
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-1) 0;
  }
  .app {
    flex: 1;
    min-width: 160px;
    overflow-wrap: anywhere;
  }
  .end {
    justify-content: flex-end;
  }
  .new {
    margin-top: var(--space-2);
  }
  dialog {
    width: min(480px, calc(100vw - 32px));
    padding: var(--space-5);
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    box-shadow: var(--shadow);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 35%);
  }
  form {
    display: grid;
    gap: var(--space-3);
  }
  label {
    display: grid;
    gap: var(--space-1);
    font-size: 13px;
    color: var(--text-muted);
  }
  .check {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .error {
    color: var(--crit);
  }
  input,
  select,
  button {
    font: inherit;
    font-size: 13px;
    max-width: 100%;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  button {
    cursor: pointer;
  }
  button.primary {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
</style>
