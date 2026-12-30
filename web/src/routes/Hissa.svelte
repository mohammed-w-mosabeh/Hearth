<script lang="ts">
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import HissaDeferred from '../components/HissaDeferred.svelte';
  import HissaLimits, { type RuleChange, type Target } from '../components/HissaLimits.svelte';
  import HissaProfiles from '../components/HissaProfiles.svelte';
  import Lazy from '../components/Lazy.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import type { Item, Plan } from '../lib/actions';
  import { api } from '../lib/api';
  import { failure } from '../lib/errors';
  import { data, duration } from '../lib/format';
  import { locale, t } from '../lib/i18n';
  import {
    burn,
    canBlock,
    caps,
    eventKey,
    filterApps,
    firstCap,
    kindKey,
    MB,
    minutesLeft,
    netKindKey,
    networkLabel,
    periodKey,
    POLICIES,
    policyKey,
    ruleFor,
    sparkLine,
    specialKey,
    stateKey,
    total,
    undecided,
    unavailableKey,
    withProfile,
    type HissaApp,
    type HissaEvent,
    type HissaLive,
    type HissaProfile,
    type HissaStatus,
    type Policy,
    type SavedNetwork,
    type Usage,
  } from '../lib/hissa';
  import { toast } from '../lib/toast.svelte';
  import type { Live } from '../lib/ws';

  // Hissa (docs/specs/hissa-tabib.md, Phases 2, 4 and 5): the meter, the
  // profiles, and their limits. Counts arrive once a minute on topic "hissa".
  let { live }: { live: Live } = $props();

  let status = $state.raw<HissaStatus | null>(null);
  let apps = $state.raw<HissaApp[]>([]);
  let networks = $state.raw<SavedNetwork[]>([]);
  let profiles = $state.raw<HissaProfile[]>([]);
  let events = $state.raw<HissaEvent[]>([]);
  let limits = $state.raw<Target | null>(null);
  let failed = $state('');
  let ask = $state.raw<Ask | null>(null);
  let search = $state('');
  let busy = $state(false);
  let deferTick = $state(0);

  interface Ask {
    plan: Plan;
    title: string;
    body: string;
    verb: string;
    run: () => Promise<void>;
  }
  const planOf = (items: Item[]): Plan => ({ summary: '', items, blocked: [], risk: 'reversible' });

  async function load(): Promise<void> {
    try {
      const [s, a, n, p, e] = await Promise.all([
        api<HissaStatus>('/hissa/status'),
        api<{ apps: HissaApp[] }>('/hissa/apps'),
        api<{ networks: SavedNetwork[] }>('/hissa/networks'),
        api<{ profiles: HissaProfile[] }>('/hissa/profiles'),
        api<{ events: HissaEvent[] }>('/hissa/events'),
      ]);
      status = s;
      apps = a.apps;
      networks = n.networks;
      profiles = p.profiles;
      events = e.events;
      failed = '';
    } catch (err) {
      failed = failure(err, 'hissa.error');
    }
  }

  async function loadNetworks(): Promise<void> {
    try {
      networks = (await api<{ networks: SavedNetwork[] }>('/hissa/networks')).networks;
    } catch {
      // the list stays as it was
    }
  }

  async function loadEvents(): Promise<void> {
    try {
      events = (await api<{ events: HissaEvent[] }>('/hissa/events')).events;
    } catch {
      // the list stays as it was
    }
  }

  $effect(() => {
    void load();
    return live.subscribe('hissa', (msg) => {
      const l = msg as HissaLive;
      if (!l || typeof l !== 'object' || !l.status) return;
      const before = status?.network.nm_uuid;
      status = l.status;
      if (Array.isArray(l.apps)) apps = l.apps;
      if (l.deferred || !l.apps) deferTick++;
      if (l.status.network.nm_uuid !== before) void loadNetworks();
      void loadEvents();
    });
  });

  async function setPolicy(n: SavedNetwork, policy: Policy): Promise<void> {
    if (policy === n.metered_policy) return;
    busy = true;
    try {
      const r = await api<{ network: SavedNetwork; nm_updated: boolean }>(`/hissa/networks/${n.id}`, {
        method: 'PUT',
        body: JSON.stringify({ metered_policy: policy }),
      });
      networks = networks.map((x) => (x.id === n.id ? r.network : x));
      toast(t(r.nm_updated ? 'hissa.policy.saved' : 'hissa.policy.saved_only'));
    } catch {
      toast(t('hissa.policy.failed'), { tone: 'error' });
      await loadNetworks();
    } finally {
      busy = false;
    }
  }

  const saved = (applied: boolean): void => toast(t(applied ? 'hissa.profile.saved' : 'hissa.profile.unsent'));

  async function setProfile(n: SavedNetwork, id: number): Promise<void> {
    busy = true;
    try {
      const r = await api<{ network: SavedNetwork; applied: boolean }>(`/hissa/networks/${n.id}`, {
        method: 'PUT',
        body: JSON.stringify({ profile_id: id }),
      });
      networks = networks.map((x) => (x.id === n.id ? r.network : x));
      saved(r.applied);
    } catch (err) {
      toast(failure(err, 'hissa.profile.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  // The select goes back to what is saved at once; it moves when the
  // change is made, so a cancelled or refused one never looks made.
  function chooseProfile(el: { value: string }, n: SavedNetwork): void {
    const id = Number(el.value);
    el.value = String(n.profile_id);
    const p = profiles.find((x) => x.id === id);
    if (!p || !canBlock(p)) {
      void setProfile(n, id);
      return;
    }
    const items: Item[] = p.rules
      .filter((r) => r.action === 'block')
      .map((r) => ({ id: r.key, name: appName(r.key, r.name), detail: r.key }));
    if (p.default_action === 'block') items.unshift({ id: '*', name: t('hissa.profile.everyother') });
    ask = {
      plan: planOf(items),
      title: t('hissa.profile.apply.title', { name: p.name, network: networkLabel(n) }),
      body: t('hissa.profile.apply.body'),
      verb: t('hissa.profile.apply.verb'),
      run: () => setProfile(n, id),
    };
  }

  // A profile named after the network, so its apps can be limited one by one.
  async function control(n: SavedNetwork): Promise<void> {
    const name = networkLabel(n).slice(0, 20).trim();
    busy = true;
    try {
      let p = profiles.find((x) => x.name === name && !canBlock(x));
      if (!p) {
        p = (
          await api<{ profile: HissaProfile }>('/hissa/profiles', {
            method: 'POST',
            body: JSON.stringify({ name, default_action: 'allow', fail_mode: 'open', defer_updates: false }),
          })
        ).profile;
        profiles = withProfile(profiles, p);
      }
      await setProfile(n, p.id);
    } catch (err) {
      toast(failure(err, 'hissa.profile.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  async function setRule(p: HissaProfile, key: string, action: string, more: Partial<RuleChange> = {}): Promise<void> {
    busy = true;
    try {
      const r = await api<{ profile: HissaProfile; applied: boolean }>(`/hissa/profiles/${p.id}/rules`, {
        method: 'PUT',
        body: JSON.stringify({ ...more, key, action }),
      });
      limits = null;
      profiles = withProfile(profiles, r.profile);
      saved(r.applied);
    } catch (err) {
      toast(failure(err, 'hissa.profile.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  async function setPlan(n: SavedNetwork, cycle_cap_mb: number, cycle_start_day: number): Promise<void> {
    busy = true;
    try {
      const r = await api<{ network: SavedNetwork; applied: boolean }>(`/hissa/networks/${n.id}`, {
        method: 'PUT',
        body: JSON.stringify({ cycle_cap_mb, cycle_start_day }),
      });
      limits = null;
      networks = networks.map((x) => (x.id === n.id ? r.network : x));
      saved(r.applied);
    } catch (err) {
      toast(failure(err, 'hissa.plan.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  // For this session only: the profile stays as it is.
  async function once(key: string, action: string): Promise<void> {
    busy = true;
    try {
      await api('/hissa/once', { method: 'POST', body: JSON.stringify({ key, action }) });
      apps = apps.map((a) => (a.key === key ? { ...a, once: action !== 'default' } : a));
      events = events.filter((e) => e.type !== 'unknown_app' || e.key !== key);
      toast(t(action === 'default' ? 'hissa.once.ended' : 'hissa.once.saved'));
    } catch (err) {
      toast(failure(err, 'hissa.once.failed'), { tone: 'error' });
    } finally {
      busy = false;
    }
  }

  function askPause(): void {
    if (!status) return;
    const resume = status.paused;
    ask = {
      plan: planOf([{ id: 'hissa', name: status.network.connected ? networkLabel(status.network) : t('hissa.networks.title') }]),
      title: t(resume ? 'hissa.resume.title' : 'hissa.pause.title'),
      body: t(resume ? 'hissa.resume.body' : 'hissa.pause.body'),
      verb: t(resume ? 'hissa.resume' : 'hissa.pause'),
      run: async () => {
        busy = true;
        try {
          const r = await api<Pick<HissaStatus, 'paused' | 'state'>>(resume ? '/hissa/resume' : '/hissa/pause', { method: 'POST' });
          if (status) status = { ...status, paused: r.paused, state: r.state };
          toast(t(r.paused ? 'hissa.paused' : 'hissa.resumed'));
        } catch (err) {
          toast(failure(err, 'hissa.policy.failed'), { tone: 'error' });
        } finally {
          busy = false;
        }
      },
    };
  }

  const appName = (key: string, name: string): string => {
    const k = specialKey(key);
    return k ? t(k) : name;
  };
  // The current network's profile, from the saved lists: they change with
  // the user's own edits, before netd reports the new one.
  const network = $derived.by(() => {
    const uuid = status?.network.nm_uuid;
    return uuid ? networks.find((x) => x.nm_uuid === uuid) : undefined;
  });
  const current = $derived(
    status?.mode_profile ? profiles.find((p) => p.name === status?.mode_profile) : network && profiles.find((p) => p.id === network.profile_id),
  );
  const hinted = $derived(network && network.metered_policy === 'auto' && ['iphone', 'usb', 'phone'].includes(network.hotspot));
  const waiting = $derived(status?.state === 'metering' ? undecided(current, apps, events, status.session_started_at) : []);
  // The plan's forecast: every app's pace together.
  const plan = $derived.by(() => {
    if (!network?.cycle_cap_mb || !status) return null;
    const pace = apps.reduce((n, a) => n + burn(a.spark), 0);
    return { cap: network.cycle_cap_mb, used: status.cycle, left: minutesLeft(status.cycle, network.cycle_cap_mb, pace) };
  });
  const soon = (m: number): string => t('hissa.forecast', { time: duration(m * 60) });

  const rows = $derived(filterApps(apps, search));
  const inout = (u: Usage): string => t('hissa.inout', { down: data(u.in), up: data(u.out) });
  const seen = (iso: string): string => (iso ? new Date(iso).toLocaleString(locale()) : '');
  // A date without a time is local: midday keeps it on its day.
  const seenDay = (d: string): string => new Date(`${d}T12:00:00`).toLocaleDateString(locale());
  const isBrowser = (a: HissaApp): boolean => /firefox|chrom|brave|epiphany|vivaldi|opera|edge|librewolf/i.test(a.key);
  const W = 64;
  const H = 16;
</script>

<header>
  <h1>{t('hissa.title')}</h1>
  <p class="muted">{t('hissa.intro')}</p>
</header>

{#if failed}
  <p class="muted" role="status">{failed}</p>
{:else if status === null}
  <Skeleton label={t('hissa.title')} />
{:else}
  <section class="card" aria-labelledby="hissa-now">
    <h2 id="hissa-now">{t('hissa.network')}</h2>
    {#if !status.available}
      <p><b>{t('hissa.unavailable')}</b></p>
      <p class="muted">{t(unavailableKey(status.unavailable))}</p>
    {:else if !status.network.connected}
      <p class="muted">{t('hissa.offline')}</p>
    {:else}
      <p>
        <b>{networkLabel(status.network)}</b>
        <span class="muted">· {t(netKindKey(status.network.kind))} · <span dir="ltr">{status.network.interface}</span></span>
      </p>
      <p class="state" data-state={status.state} role="status">{t(stateKey(status.state, status.network.metered))}</p>
      {#if status.reason}<p class="muted">{status.reason}</p>{/if}
      <p>{current ? t('hissa.profile.current', { name: current.name }) : t('hissa.profile.nocurrent')}{#if status.mode_profile}<span class="muted">{` · ${t('hissa.profile.mode')}`}</span>{/if}</p>
      <p class="muted">{t('hissa.nm_metered', { value: status.network.nm_metered })}</p>
      {#if status.state === 'metering' || status.state === 'degraded'}
        <dl>
          <dt>{t('hissa.session')}</dt>
          <dd>{data(total(status.session))} <span class="muted">({inout(status.session)})</span></dd>
          <dt>{t('hissa.today')}</dt>
          <dd>{data(total(status.today))} <span class="muted">({inout(status.today)})</span></dd>
          {#if status.cycle_start}
            <dt>{t('hissa.cycle', { date: seenDay(status.cycle_start) })}</dt>
            <dd>
              {plan ? t('hissa.of', { used: data(plan.used), cap: data(plan.cap * MB) }) : data(status.cycle)}
              {#if plan?.left}<span class="muted">· {soon(plan.left)}</span>{/if}
            </dd>
          {/if}
        </dl>
      {/if}
    {/if}
    {#if status.available}
      <button type="button" class="pause" disabled={busy} onclick={askPause}>{t(status.paused ? 'hissa.resume' : 'hissa.pause')}</button>
    {/if}
  </section>

  {#if hinted && network}
    <Lazy part="hissaTether" props={{ network, profiles, onanswer: (n: SavedNetwork) => (networks = networks.map((x) => (x.id === n.id ? n : x))) }} />
  {/if}

  {#if waiting.length > 0 && current}
    {@const p = current}
    <section class="card" aria-labelledby="hissa-ask">
      <h2 id="hissa-ask">{t('hissa.ask.title')}</h2>
      <p class="muted">{t('hissa.ask.body', { name: p.name })}</p>
      <ul>
        {#each waiting as a (a.key)}
          {@const name = appName(a.key, a.name)}
          <li>
            <span class="who">{name} <span class="muted mono key" dir="ltr">{a.key}</span></span>
            <button type="button" disabled={busy} aria-label="{t('hissa.ask.once')}: {name}" onclick={() => void once(a.key, 'allow')}
              >{t('hissa.ask.once')}</button
            >
            <button
              type="button"
              disabled={busy}
              aria-label="{t('hissa.ask.always')}: {name}"
              onclick={() => void setRule(p, a.key, 'allow')}>{t('hissa.ask.always')}</button
            >
            <button type="button" disabled={busy} aria-label="{t('hissa.ask.block')}: {name}" onclick={() => void setRule(p, a.key, 'block')}
              >{t('hissa.ask.block')}</button
            >
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  <HissaDeferred tick={deferTick} {busy} allow={async (keys) => {
      for (const k of keys) await once(k, 'allow');
    }} />

  <section class="card" aria-labelledby="hissa-apps">
    <h2 id="hissa-apps">{t('hissa.apps.title')}</h2>
    {#if apps.length === 0}
      <p class="muted">{t('hissa.apps.empty')}</p>
    {:else}
      <label class="visually-hidden" for="hissa-search">{t('hissa.apps.search')}</label>
      <input id="hissa-search" type="search" placeholder={t('hissa.apps.search')} bind:value={search} autocomplete="off" />
      <p class="muted">{current ? t('hissa.apps.rulehint', { name: current.name }) : t('hissa.apps.noprofile')}
        {#if network && !current}<button type="button" disabled={busy} onclick={() => void control(network)}>{t('hissa.apps.control')}</button>{/if}</p>
      <div class="table-scroll">
        <table>
          <thead>
            <tr>
              <th>{t('hissa.col.app')}</th>
              <th>{t('hissa.col.kind')}</th>
              <th class="num">{t('hissa.col.session')}</th>
              <th class="num">{t('hissa.col.today')}</th>
              <th>{t('hissa.col.trend')}</th>
              <th>{t('hissa.col.access')}</th>
            </tr>
          </thead>
          <tbody>
            {#each rows as a (a.key)}
              {@const d = sparkLine(a.spark, W, H)}
              <tr>
                <td>
                  {appName(a.key, a.name)}
                  <div class="muted mono key" dir="ltr">{a.key}</div>
                  {#if isBrowser(a)}<div class="muted note">{t('hissa.apps.browser')}</div>{/if}
                </td>
                <td>{t(kindKey(a.kind))}</td>
                <td class="num" title={inout(a.session)}>{data(total(a.session))}</td>
                <td class="num" title={inout(a.today)}>{data(total(a.today))}</td>
                <td>
                  <svg class="spark" width={W} height={H} viewBox="0 0 {W} {H}" aria-hidden="true">
                    <line x1="0" x2={W} y1={H - 0.5} y2={H - 0.5} />
                    {#if d}<path {d} />{/if}
                  </svg>
                </td>
                <td>
                  {#if a.action === 'essential'}
                    <span class="muted">{t('hissa.action.essential')}</span>
                  {:else if current}
                    {@const p = current}
                    <select
                      aria-label={t('hissa.action.for', { name: appName(a.key, a.name) })}
                      value={ruleFor(p, a.key)}
                      disabled={busy}
                      onchange={(e) => {
                        const v = e.currentTarget.value;
                        e.currentTarget.value = ruleFor(p, a.key);
                        if (v === 'throttle') limits = { p, key: a.key, name: appName(a.key, a.name) };
                        else void setRule(p, a.key, v);
                      }}
                    >
                      <option value="default">{t(p.default_action === 'block' ? 'hissa.action.default.block' : 'hissa.action.default.allow')}</option>
                      <option value="allow">{t('hissa.action.allow')}</option>
                      <option value="throttle">{t('hissa.action.throttle')}</option>
                      <option value="block">{t('hissa.action.block')}</option>
                    </select>
                    <button
                      type="button"
                      disabled={busy}
                      aria-label={t('hissa.limits.for', { name: appName(a.key, a.name) })}
                      onclick={() => (limits = { p, key: a.key, name: appName(a.key, a.name) })}>{t('hissa.limits.button')}</button
                    >
                    {@const r = p.rules.find((x) => x.key === a.key)}
                    {@const left = a.capped ? null : firstCap(a, r)}
                    {#if r?.action === 'throttle'}<div class="muted note">{t('hissa.limits.kbs', { n: r.rate_kb })}</div>{/if}
                    {#each caps(a, r) as c (c.period)}
                      <div class="muted note">
                        {t(periodKey(c.period))}: {t('hissa.of', { used: data(c.used), cap: data(c.cap * MB) })}
                      </div>
                    {/each}
                    {#if a.capped}
                      <div class="note warn">{t('hissa.capped', { period: t(periodKey(a.capped)) })}</div>
                    {:else if left}
                      <div class="muted note">{soon(left)}</div>
                    {/if}
                    {#if a.once}
                      <div class="note">
                        {t(a.action === 'block' ? 'hissa.once.block' : 'hissa.once.allow')}
                        <button type="button" disabled={busy} onclick={() => void once(a.key, 'default')}>{t('hissa.once.end')}</button>
                      </div>
                    {/if}
                  {:else}
                    <span class="muted">{t('hissa.action.allow')}</span>
                  {/if}
                  {#if a.blocked}<div class="muted note">{t('hissa.apps.blocked', { size: data(a.blocked) })}</div>{/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>

  <section class="card" aria-labelledby="hissa-networks">
    <h2 id="hissa-networks">{t('hissa.networks.title')}</h2>
    {#if networks.length === 0}
      <p class="muted">{t('hissa.networks.empty')}</p>
    {:else}
      <div class="table-scroll">
        <table>
          <thead>
            <tr>
              <th>{t('hissa.col.network')}</th>
              <th>{t('hissa.col.netkind')}</th>
              <th>{t('hissa.col.policy')}</th>
              <th>{t('hissa.profile.label')}</th>
              <th>{t('hissa.plan.label')}</th>
              <th>{t('hissa.col.seen')}</th>
            </tr>
          </thead>
          <tbody>
            {#each networks as n (n.id)}
              <tr>
                <td>{networkLabel(n)}</td>
                <td>{t(netKindKey(n.kind))}</td>
                <td>
                  <label class="visually-hidden" for="hissa-policy-{n.id}">{t('hissa.policy.label')}</label>
                  <select
                    id="hissa-policy-{n.id}"
                    value={n.metered_policy}
                    disabled={busy || !status.available}
                    onchange={(e) => void setPolicy(n, e.currentTarget.value as Policy)}
                  >
                    {#each POLICIES as p (p)}
                      <option value={p}>{t(policyKey(p))}</option>
                    {/each}
                  </select>
                </td>
                <td>
                  <label class="visually-hidden" for="hissa-profile-{n.id}">{t('hissa.profile.label')}</label>
                  <select
                    id="hissa-profile-{n.id}"
                    value={String(n.profile_id)}
                    disabled={busy}
                    onchange={(e) => chooseProfile(e.currentTarget, n)}
                  >
                    <option value="0">{t('hissa.profile.none')}</option>
                    {#each profiles as p (p.id)}
                      <option value={String(p.id)}>{p.name}</option>
                    {/each}
                  </select>
                </td>
                <td>
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={t('hissa.plan.title', { name: networkLabel(n) })}
                    onclick={() => (limits = { n })}>{n.cycle_cap_mb ? data(n.cycle_cap_mb * MB) : t('hissa.plan.none')}</button
                  >
                </td>
                <td>{seen(n.last_seen_at)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>

  {#if networks.length > 0}<Lazy part="hissaHistory" props={{ networks, current: network?.id, appName }} />{/if}

  <HissaProfiles
    {profiles}
    {networks}
    {apps}
    {appName}
    {setRule}
    onlimits={(p, key, name) => (limits = { p, key, name })}
    bind:busy
    onsaved={(p, applied) => {
      profiles = withProfile(profiles, p);
      saved(applied);
    }}
    ondeleted={(id) => {
      profiles = profiles.filter((p) => p.id !== id);
      networks = networks.map((n) => (n.profile_id === id ? { ...n, profile_id: 0 } : n));
    }}
    onask={(a) => (ask = { ...a, plan: planOf(a.items) })}
  />

  {#if events.length > 0}
    <section class="card" aria-labelledby="hissa-events">
      <h2 id="hissa-events">{t('hissa.events.title')}</h2>
      <ul>
        {#each events as e (e.id)}
          <li>
            <span class="muted note">{seen(e.ts)}</span>
            <span class="who"
              >{t(eventKey(e), {
                name: appName(e.key, e.name),
                network: e.network,
                period: t(periodKey(e.detail.period)),
                cap: data((e.detail.cap_mb ?? 0) * MB),
              })}</span
            >
          </li>
        {/each}
      </ul>
    </section>
  {/if}
{/if}

<HissaLimits
  target={limits}
  {busy}
  onrule={(p, key, { action, ...more }) => void setRule(p, key, action, more)}
  onplan={(n, cap, day) => void setPlan(n, cap, day)}
  onclose={() => (limits = null)}
/>

<ConfirmDialog
  plan={ask?.plan ?? null}
  title={ask?.title ?? ''}
  body={ask?.body ?? ''}
  verb={ask?.verb ?? ''}
  onconfirm={() => {
    const run = ask?.run;
    ask = null;
    void run?.();
  }}
  oncancel={() => (ask = null)}
/>

<style>
  header {
    margin-bottom: var(--space-3);
  }
  h1 {
    margin: 0;
  }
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
  .state[data-state='metering'] {
    color: var(--accent);
  }
  .state[data-state='degraded'],
  .state[data-state='paused'] {
    color: var(--warn);
  }
  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-1) var(--space-3);
    margin: var(--space-2) 0 0;
  }
  dt {
    color: var(--text-muted);
  }
  dd {
    margin: 0;
    font-variant-numeric: tabular-nums;
  }
  table {
    width: 100%;
    min-width: 680px; /* narrower, the table scrolls in its box */
    border-collapse: collapse;
  }
  th,
  td {
    text-align: start;
    padding: var(--space-1) var(--space-2);
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
    vertical-align: top;
  }
  .num {
    text-align: end;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .key {
    font-size: 12px;
  }
  .note {
    font-size: 12px;
  }
  .warn {
    color: var(--warn);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-1) 0;
  }
  .who {
    flex: 1;
    min-width: 160px;
    overflow-wrap: anywhere;
  }
  input,
  select {
    font: inherit;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
  }
  input {
    margin-bottom: var(--space-2);
  }
  button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
    cursor: pointer;
  }
  .pause {
    margin-top: var(--space-3);
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .spark {
    display: block;
    overflow: visible;
  }
  .spark line {
    stroke: var(--border);
    stroke-width: 1;
  }
  .spark path {
    fill: none;
    stroke: var(--text-muted);
    stroke-width: 1.25;
    stroke-linejoin: round;
  }
</style>
