<script lang="ts">
  import Lazy from '../components/Lazy.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import { failure } from '../lib/errors';
  import SleepPower from '../components/SleepPower.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import StatusMark from '../components/StatusMark.svelte';
  import { preview, reasonKey, run, type Blocked, type Plan, type Result } from '../lib/actions';
  import { api } from '../lib/api';
  import type { App } from '../lib/apps';
  import { exportName, wordPlan, type Backups } from '../lib/backup';
  import { binaryName, outcome, reasonKey as helperReason, type AuditPage, type HelpersStatus } from '../lib/helpers';
  import { applyDensity, loadDensity, saveDensity, type Density } from '../lib/density';
  import { applyTheme, loadTheme, saveTheme, type Theme } from '../lib/theme';
  import { bytes } from '../lib/format';
  import { lang, type Lang, locale, type MessageKey, saveLang, t } from '../lib/i18n';
  import {
    bars,
    otherConnections,
    savedFor,
    validHostname,
    volumeParam,
    zoneGroups,
    type AccessPoint,
    type AudioDevice,
    type AudioState,
    type AutostartEntry,
    type Connection,
    type NetworkState,
    type SystemInfo,
  } from '../lib/settings';
  import { toast } from '../lib/toast.svelte';
  import type { Power } from '../lib/types';

  let info = $state<SystemInfo | null>(null);
  let net = $state<NetworkState | null>(null);
  let audio = $state<AudioState | null>(null);
  let autostart = $state<AutostartEntry[] | null>(null);
  let power = $state<Power | null>(null);
  let zones = $state<string[]>([]);
  let apps = $state<App[]>([]);
  let failed = $state('');
  let busy = $state(false);

  let staticName = $state('');
  let prettyName = $state('');
  let addApp = $state('');
  let confirming = $state<{ name: string; title: string; verb: string; plan: Plan } | null>(null);

  const profiles: Record<string, MessageKey> = {
    'power-saver': 'profile.powerSaver',
    balanced: 'profile.balanced',
    performance: 'profile.performance',
  };

  async function loadInfo(): Promise<void> {
    try {
      info = await api<SystemInfo>('/system/info');
      staticName = info.hostname?.static ?? '';
      prettyName = info.hostname?.pretty ?? '';
      failed = '';
    } catch (err) {
      failed = failure(err, 'set.error');
    }
  }
  const loadNet = async () => void (net = await api<NetworkState>('/system/network').catch(() => null));
  const loadAudio = async () => void (audio = await api<AudioState>('/system/audio').catch(() => null));
  let hearthVersion = $state('');
  const loadPower = async () => void (power = await api<Power>('/power').catch(() => null));
  async function loadAutostart(): Promise<void> {
    autostart = await api<{ entries: AutostartEntry[] }>('/system/autostart')
      .then((r) => r.entries)
      .catch(() => null);
  }

  $effect(() => {
    void api<{ version: string }>('/session')
      .then((s) => (hearthVersion = s.version))
      .catch(() => {});
    void loadInfo();
    void loadHelpers();
    void loadNet();
    void loadAudio();
    void loadPower();
    void loadAutostart();
    void loadBackups();
    api<{ timezones: string[] }>('/system/timezones')
      .then((r) => (zones = r.timezones))
      .catch(() => {});
    api<{ apps: App[] }>('/apps')
      .then((r) => (apps = r.apps))
      .catch(() => {});
  });

  function errorText(err: unknown): string {
    return failure(err, 'action.failed');
  }

  function failText(fail: Blocked): string {
    return fail.reason === 'error' && fail.detail ? fail.detail : t(reasonKey(fail.reason), { detail: fail.detail ?? '' });
  }

  /** Runs a non-destructive action, says how it went and reloads. */
  async function act(kind: string, name: string, target: string, params: Record<string, string>, ok: string, reload: () => Promise<void>): Promise<boolean> {
    busy = true;
    try {
      const res: Result = await run(kind, name, target, params);
      const fail = res.failed[0] ?? res.blocked?.[0];
      if (fail) {
        toast(t('set.failed', { why: failText(fail) }), { tone: 'error' });
        return false;
      }
      if (ok) toast(ok);
      return true;
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
      return false;
    } finally {
      busy = false;
      await reload();
    }
  }

  // Network ------------------------------------------------------------

  function apConnect(ap: AccessPoint): void {
    const saved = net ? savedFor(net.connections, ap.ssid) : undefined;
    if (saved) void act('network', 'connect', saved.uuid, {}, t('set.net.connecting', { name: ap.ssid }), loadNet);
    else void act('wifi', 'join', ap.ssid, { device: ap.device }, t('set.net.joining', { name: ap.ssid }), loadNet);
  }

  function apDisconnect(ap: AccessPoint): void {
    const c = net?.connections.find((x) => x.active && x.ssid === ap.ssid);
    if (c) void act('network', 'disconnect', c.uuid, {}, '', loadNet);
  }

  function connToggle(c: Connection): void {
    void act('network', c.active ? 'disconnect' : 'connect', c.uuid, {}, '', loadNet);
  }

  const wifiDevices = $derived(net?.devices.filter((d) => d.type === 'wifi') ?? []);

  // Audio --------------------------------------------------------------

  function setVolume(d: AudioDevice, percent: number): void {
    void act('audio', 'volume', String(d.id), { volume: volumeParam(percent) }, '', loadAudio);
  }

  // Power --------------------------------------------------------------

  async function setProfile(name: string): Promise<void> {
    try {
      await api('/power/profile', { method: 'POST', body: JSON.stringify({ profile: name }) });
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    }
    await loadPower();
  }

  const powerActions: { name: 'suspend' | 'hibernate' | 'reboot' | 'poweroff'; label: MessageKey; title: MessageKey }[] = [
    { name: 'suspend', label: 'set.power.suspend', title: 'set.power.suspendTitle' },
    { name: 'hibernate', label: 'set.power.hibernate', title: 'set.power.hibernateTitle' },
    { name: 'reboot', label: 'set.power.reboot', title: 'set.power.rebootTitle' },
    { name: 'poweroff', label: 'set.power.poweroff', title: 'set.power.poweroffTitle' },
  ];

  async function askPower(a: (typeof powerActions)[number]): Promise<void> {
    try {
      const plan = await preview('power', a.name, 'machine');
      confirming = { name: a.name, title: t(a.title), verb: t(a.label), plan };
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    }
  }

  async function confirmPower(): Promise<void> {
    if (!confirming) return;
    const { name, plan } = confirming;
    try {
      const res = await run('power', name, 'machine', {}, plan.token);
      const fail = res.failed[0];
      if (fail) toast(t('set.failed', { why: failText(fail) }), { tone: 'error' });
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    } finally {
      confirming = null;
    }
  }

  // Autostart ----------------------------------------------------------

  const addable = $derived.by(() => {
    const listed = new Set((autostart ?? []).map((e) => e.id));
    return apps.filter((a) => a.source !== 'appimage' && !listed.has(a.id));
  });

  async function addAutostart(): Promise<void> {
    if (!addApp) return;
    const name = apps.find((a) => a.id === addApp)?.name ?? addApp;
    if (await act('autostart', 'add', addApp, {}, t('set.auto.added', { name }), loadAutostart)) addApp = '';
  }

  // Helpers (Hissa and Tabib) -------------------------------------------

  let helpers = $state<HelpersStatus | null>(null);
  let helperAudit = $state<AuditPage | null>(null);
  async function loadHelpers(): Promise<void> {
    const [st, log] = await Promise.all([
      api<HelpersStatus>('/helpers/status').catch(() => null),
      api<AuditPage>('/helpers/audit?limit=10').catch(() => null),
    ]);
    helpers = st;
    helperAudit = log;
  }

  // Backup -------------------------------------------------------------

  let backups = $state<Backups | null>(null);
  let importing = $state<{ plan: Plan; file: string } | null>(null);
  const loadBackups = async () => void (backups = await api<Backups>('/backup').catch(() => null));

  async function exportSettings(): Promise<void> {
    try {
      const file = await api<unknown>('/backup/export');
      const url = URL.createObjectURL(new Blob([JSON.stringify(file, null, 2)], { type: 'application/json' }));
      const a = document.createElement('a');
      a.href = url;
      a.download = exportName(new Date());
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    }
  }

  async function pickImport(e: Event): Promise<void> {
    const input = e.currentTarget as HTMLInputElement;
    const picked = input.files?.[0];
    input.value = ''; // the same file can be picked again
    if (!picked) return;
    try {
      const file = await picked.text();
      const plan = await preview('hearth', 'import', 'settings', { file });
      if (plan.items.length === 0 && plan.blocked.length === 0) toast(t('set.backup.nothing'));
      else importing = { plan, file };
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    }
  }

  async function confirmImport(): Promise<void> {
    if (!importing) return;
    const { plan, file } = importing;
    try {
      const res = await run('hearth', 'import', 'settings', { file }, plan.token);
      const fail = res.failed[0];
      if (fail) toast(t('set.failed', { why: failText(fail) }), { tone: 'error' });
      else toast(t('set.backup.imported', { n: res.done }));
    } catch (err) {
      toast(errorText(err), { tone: 'error' });
    } finally {
      importing = null;
      void loadBackups();
    }
  }

  const backupNow = () => act('hearth', 'backup', 'database', {}, t('set.backup.made'), loadBackups);

  let density = $state<Density>(loadDensity());
  let theme = $state<Theme>(loadTheme());

  function setLang(l: Lang): void {
    if (l === lang()) return;
    saveLang(l);
    location.reload(); // every page reads its messages as it is built
  }

  function setTheme(v: Theme): void {
    theme = v;
    applyTheme(v);
    saveTheme(v);
  }

  function setDensity(d: Density): void {
    density = d;
    applyDensity(d);
    saveDensity(d);
  }
</script>

<div class="settings">
<header>
  <h1>{t('set.title')}</h1>
  <p>{t('set.intro')}</p>
</header>

{#if failed}
  <p class="note error" role="status">{failed}</p>
{/if}

<div class="sections" aria-busy={busy}>
  <section class="group" aria-labelledby="g-hearth">
    <h2 id="g-hearth">{t('set.group.hearth')}</h2>
    <div class="columns">
      <div class="column">
        <section class="card" aria-labelledby="s-look">
          <h3 id="s-look">{t('set.look.title')}</h3>
          <div class="option">
            <span class="name">{t('set.look.theme')}</span>
            <div class="segmented" role="radiogroup" aria-label={t('set.look.theme')}>
              {#each ['dark', 'light', 'system'] as const as v (v)}
                <button type="button" role="radio" aria-checked={theme === v} class:on={theme === v} onclick={() => setTheme(v)}>
                  {t(`set.look.theme.${v}`)}
                </button>
              {/each}
            </div>
          </div>
          <div class="option">
            <span class="name">{t('set.look.density')}</span>
            <div class="segmented" role="radiogroup" aria-label={t('set.look.density')}>
              {#each ['comfortable', 'compact'] as const as d (d)}
                <button type="button" role="radio" aria-checked={density === d} class:on={density === d} onclick={() => setDensity(d)}>
                  {t(d === 'compact' ? 'set.look.compact' : 'set.look.comfortable')}
                </button>
              {/each}
            </div>
          </div>
          <p class="note">{t('set.look.hint')}</p>
          <div class="option">
            <span class="name">{t('set.look.language')}</span>
            <div class="segmented" role="radiogroup" aria-label={t('set.look.language')}>
              {#each ['en', 'ar'] as const as l (l)}
                <button type="button" role="radio" lang={l} aria-checked={lang() === l} class:on={lang() === l} onclick={() => setLang(l)} data-testid="lang-{l}">
                  {t(l === 'ar' ? 'set.look.lang.ar' : 'set.look.lang.en')}
                </button>
              {/each}
            </div>
          </div>
        </section>

        <section class="card" aria-labelledby="s-hearth">
          <h3 id="s-hearth">{t('set.hearth.title')}</h3>
          <p class="version"><span class="name">{t('set.hearth.version')}</span> <bdi data-testid="version">{hearthVersion}</bdi></p>
        </section>
      </div>
      <div class="column">
        <section class="card" aria-labelledby="s-backup">
          <h3 id="s-backup">{t('set.backup.title')}</h3>
          <p class="note">{t('set.backup.fileNote')}</p>
          <div class="row buttons">
            <button type="button" class="ghost" onclick={exportSettings}>{t('set.backup.export')}</button>
            <label class="ghost file">
              {t('set.backup.import')}
              <input type="file" accept=".json,application/json" onchange={pickImport} data-testid="import-file" />
            </label>
          </div>
          <p class="note">{t('set.backup.dbNote', { dir: backups?.dir ?? '' })}</p>
          <div class="row buttons">
            <button type="button" class="ghost" onclick={backupNow}>{t('set.backup.now')}</button>
          </div>
          {#if backups}
            {#if backups.copies.length === 0}
              <p class="note">{t('set.backup.none')}</p>
            {:else}
              <ul class="list">
                {#each backups.copies as c (c.name)}
                  <li><span class="grow name">{new Date(c.time).toLocaleString(locale())}</span> <span class="num">{bytes(c.size)}</span></li>
                {/each}
              </ul>
            {/if}
          {/if}
        </section>

        <section class="card" aria-labelledby="s-helpers" data-testid="helpers">
          <h3 id="s-helpers">{t('helpers.title')}</h3>
          <p class="note">{t('helpers.intro')}</p>
          {#if helpers}
            <ul class="list">
              {#each helpers.helpers as h (h.name)}
                <li>
                  <StatusMark kind={h.ok ? 'ok' : 'stopped'} label={h.ok ? t('helpers.ok') : t('helpers.down')} />
                  <span class="grow">
                    <span class="name"><bdi>{binaryName(h.name)}</bdi></span>
                    <span class="note">{h.ok ? t('helpers.answered', { version: h.version ?? '', protocol: h.protocol ?? 0 }) : t(helperReason(h.reason))}</span>
                  </span>
                  <span class="badge" class:down={!h.ok}>{h.ok ? t('helpers.ok') : t('helpers.down')}</span>
                </li>
              {/each}
            </ul>
          {:else}
            <Skeleton label={t('set.loading')} />
          {/if}
          <h4>{t('helpers.audit')}</h4>
          {#if helperAudit?.reason}
            <p class="note">{t(helperReason(helperAudit.reason))}</p>
          {:else if helperAudit && helperAudit.entries.length === 0}
            <p class="note">{t('helpers.audit.none')}</p>
          {:else if helperAudit}
            <ul class="list">
              {#each helperAudit.entries as e, i (i)}
                <li>
                  <span class="grow">
                    <span class="name"><bdi>{binaryName(e.helper)}</bdi> <bdi>{e.cmd}</bdi></span>
                    <span class="note">{t('helpers.audit.peer', { uid: e.peer_uid, pid: e.peer_pid, time: new Date(e.ts).toLocaleString(locale()) })}</span>
                  </span>
                  <span class="badge" class:down={!e.ok}><bdi>{outcome(e)}</bdi></span>
                </li>
              {/each}
            </ul>
          {/if}
          <div class="row buttons">
            <button type="button" class="ghost" onclick={loadHelpers}>{t('helpers.refresh')}</button>
          </div>
        </section>
      </div>
    </div>
  </section>

  <section class="group" aria-labelledby="g-launcher">
    <h2 id="g-launcher">{t('nav.launcher')}</h2>
    <Lazy part="launcherSettings" />
  </section>

  <section class="group" aria-labelledby="g-devices">
    <h2 id="g-devices">{t('set.group.devices')}</h2>
    <div class="columns">
      <div class="column">
        <section class="card" aria-labelledby="s-net">
          <h3 id="s-net">{t('set.net.title')}</h3>
          {#if net === null}
            <Skeleton label={t('set.loading')} />
          {:else if !net.available}
            <p class="note">{t('set.net.unavailable')}</p>
          {:else}
            {#if wifiDevices.length > 0}
              <div class="row">
                <label class="switch">
                  <input
                    type="checkbox"
                    checked={net.wifi_enabled}
                    disabled={!net.wifi_hardware}
                    onchange={(e) => act('wifi', 'radio', e.currentTarget.checked ? 'on' : 'off', {}, '', loadNet)}
                  />
                  {t('set.net.wifi')}
                </label>
                {#if !net.wifi_hardware}<span class="note">{t('set.net.hardOff')}</span>{/if}
                {#each wifiDevices as d (d.name)}
                  <button type="button" class="ghost" disabled={!net.wifi_enabled} onclick={() => act('wifi', 'scan', d.name, {}, t('set.net.scanning'), loadNet)}>
                    {t('set.net.scan')}
                  </button>
                {/each}
              </div>
              {#if net.wifi_enabled}
                <ul class="list scroll">
                  {#each net.access_points as ap (ap.ssid)}
                    <li>
                      <span class="bars" title={`${ap.strength}%`} aria-label={t('set.net.strength', { n: ap.strength })}>
                        {#each [1, 2, 3, 4] as b (b)}<span class:on={b <= bars(ap.strength)}></span>{/each}
                      </span>
                      <span class="grow">
                        <span class="name">{ap.ssid}</span>
                        <span class="meta">{t(ap.security === 'open' ? 'set.net.open' : ap.security === 'psk' ? 'set.net.secured' : 'set.net.enterprise')}{#if ap.saved}&nbsp;· {t('set.net.saved')}{/if}</span>
                      </span>
                      {#if ap.active}
                        <span class="badge">{t('set.net.connected')}</span>
                        <button type="button" class="ghost" onclick={() => apDisconnect(ap)}>{t('set.net.disconnect')}</button>
                      {:else if ap.security === 'enterprise' && !ap.saved}
                        <span class="meta">{t('set.net.enterpriseHint')}</span>
                      {:else}
                        <button type="button" class="ghost" onclick={() => apConnect(ap)}>{t('set.net.connect')}</button>
                      {/if}
                    </li>
                  {:else}
                    <li class="note">{t('set.net.noNetworks')}</li>
                  {/each}
                </ul>
                <p class="hint">{t('set.net.secretHint')}</p>
              {/if}
            {/if}
            {#if otherConnections(net.connections).length > 0}
              <h4>{t('set.net.others')}</h4>
              <ul class="list">
                {#each otherConnections(net.connections) as c (c.uuid)}
                  <li>
                    <span class="grow">
                      <span class="name">{c.name}</span>
                      <span class="meta">{c.type}</span>
                    </span>
                    {#if c.active}<span class="badge">{t('set.net.connected')}</span>{/if}
                    <button type="button" class="ghost" onclick={() => connToggle(c)}>{t(c.active ? 'set.net.disconnect' : 'set.net.connect')}</button>
                  </li>
                {/each}
              </ul>
            {/if}
          {/if}
        </section>
      </div>
      <div class="column">
        <section class="card" aria-labelledby="s-sound">
          <h3 id="s-sound">{t('set.sound.title')}</h3>
          {#if audio === null}
            <Skeleton label={t('set.loading')} />
          {:else if !audio.available}
            <p class="note">{t('set.sound.unavailable')}</p>
          {:else}
            {#each [{ kind: 'output', label: 'set.sound.outputs' }, { kind: 'input', label: 'set.sound.inputs' }] as const as group (group.kind)}
              <h4>{t(group.label)}</h4>
              <ul class="list">
                {#each audio.devices.filter((d) => d.kind === group.kind) as d (d.id)}
                  <li class="audio">
                    <label class="pick">
                      <input type="radio" name={`default-${group.kind}`} checked={d.default} onchange={() => act('audio', 'default', String(d.id), {}, '', loadAudio)} />
                      <span class="name">{d.name}</span>
                    </label>
                    <input
                      type="range"
                      min="0"
                      max="150"
                      step="1"
                      value={Math.round(d.volume * 100)}
                      aria-label={t('set.sound.volume', { name: d.name })}
                      onchange={(e) => setVolume(d, Number(e.currentTarget.value))}
                    />
                    <span class="num">{Math.round(d.volume * 100)}%</span>
                    <button
                      type="button"
                      class="ghost"
                      aria-pressed={d.muted}
                      onclick={() => act('audio', 'mute', String(d.id), { muted: d.muted ? '0' : '1' }, '', loadAudio)}
                    >
                      {t(d.muted ? 'set.sound.unmute' : 'set.sound.mute')}
                    </button>
                  </li>
                {:else}
                  <li class="note">{t('set.sound.none')}</li>
                {/each}
              </ul>
            {/each}
          {/if}
        </section>

        {#if info && info.backlights.length > 0}
          <section class="card" aria-labelledby="s-display">
            <h3 id="s-display">{t('set.display.title')}</h3>
            {#each info.backlights as b (b.name)}
              <div class="row">
                <label class="grow">
                  <span class="name">{t('set.display.brightness')}</span>
                  <input
                    type="range"
                    min="1"
                    max="100"
                    value={b.percent}
                    aria-label={t('set.display.brightnessOf', { name: b.name })}
                    onchange={(e) => act('system', 'brightness', b.name, { percent: e.currentTarget.value }, '', loadInfo)}
                  />
                </label>
                <span class="num">{b.percent}%</span>
              </div>
            {/each}
          </section>
        {/if}
      </div>
    </div>
  </section>

  <section class="group" aria-labelledby="g-power">
    <h2 id="g-power">{t('set.group.power')}</h2>
    <div class="columns">
      <div class="column">
        <section class="card" aria-labelledby="s-power">
          <h3 id="s-power">{t('set.power.title')}</h3>
          {#if power?.profile}
            <div class="segmented" role="radiogroup" aria-label={t('set.power.profile')}>
              {#each power.profile.available ?? [] as p (p)}
                <button type="button" role="radio" aria-checked={power.profile.active === p} class:on={power.profile.active === p} onclick={() => setProfile(p)}>
                  {profiles[p] ? t(profiles[p]) : p}
                </button>
              {/each}
            </div>
            {#if power.profile.degraded}<p class="note">{t('card.power.degraded', { reason: power.profile.degraded })}</p>{/if}
          {/if}
          {#if info?.power}
            <div class="row buttons">
              {#each powerActions.filter((a) => info?.power?.[a.name]) as a (a.name)}
                <button type="button" class="ghost" class:danger={a.name === 'poweroff' || a.name === 'reboot'} onclick={() => askPower(a)}>{t(a.label)}</button>
              {/each}
            </div>
          {/if}
          <SleepPower />
        </section>
      </div>
      <div class="column">
        <section class="card" aria-labelledby="s-auto">
          <h3 id="s-auto">{t('set.auto.title')}</h3>
          {#if autostart === null}
            <Skeleton label={t('set.loading')} />
          {:else}
            <ul class="list scroll">
              {#each autostart as e (e.id)}
                <li>
                  <span class="grow">
                    <span class="name">{e.name}</span>
                    {#if e.comment}<span class="meta">{e.comment}</span>{/if}
                  </span>
                  <label class="switch">
                    <input
                      type="checkbox"
                      checked={e.enabled}
                      aria-label={t('set.auto.toggle', { name: e.name })}
                      onchange={(ev) => act('autostart', 'set', e.id, { enabled: String(ev.currentTarget.checked) }, '', loadAutostart)}
                    />
                  </label>
                </li>
              {:else}
                <li class="note">{t('set.auto.none')}</li>
              {/each}
            </ul>
            <form
              class="row"
              onsubmit={(e) => {
                e.preventDefault();
                void addAutostart();
              }}
            >
              <select aria-label={t('set.auto.add')} bind:value={addApp}>
                <option value="">{t('set.auto.pick')}</option>
                {#each addable as a (a.id)}<option value={a.id}>{a.name}</option>{/each}
              </select>
              <button type="submit" class="ghost" disabled={!addApp}>{t('set.auto.add')}</button>
            </form>
          {/if}
        </section>
      </div>
    </div>
  </section>

  {#if info?.time || info?.hostname}
    <section class="group" aria-labelledby="g-system">
      <h2 id="g-system">{t('set.group.system')}</h2>
      <div class="columns">
        <div class="column">
          {#if info?.hostname}
            <section class="card" aria-labelledby="s-about">
              <h3 id="s-about">{t('set.about.title')}</h3>
              <form
                class="row"
                onsubmit={(e) => {
                  e.preventDefault();
                  void act('system', 'hostname', 'pretty', { value: prettyName.trim() }, t('set.saved'), loadInfo);
                }}
              >
                <label class="grow">
                  <span class="name">{t('set.about.pretty')}</span>
                  <input type="text" maxlength="64" bind:value={prettyName} />
                </label>
                <button type="submit" class="ghost" disabled={prettyName.trim() === info.hostname.pretty}>{t('set.save')}</button>
              </form>
              <form
                class="row"
                onsubmit={(e) => {
                  e.preventDefault();
                  if (validHostname(staticName)) void act('system', 'hostname', 'static', { value: staticName }, t('set.saved'), loadInfo);
                }}
              >
                <label class="grow">
                  <span class="name">{t('set.about.hostname')}</span>
                  <input type="text" maxlength="64" spellcheck="false" autocapitalize="off" bind:value={staticName} aria-invalid={!validHostname(staticName)} />
                </label>
                <button type="submit" class="ghost" disabled={!validHostname(staticName) || staticName === info.hostname.static}>{t('set.save')}</button>
              </form>
              {#if !validHostname(staticName)}<p class="note error">{t('set.about.invalid')}</p>{/if}
            </section>
          {/if}
        </div>
        <div class="column">
          {#if info?.time}
            <section class="card" aria-labelledby="s-time">
              <h3 id="s-time">{t('set.time.title')}</h3>
              <div class="row">
                <label class="grow">
                  <span class="name">{t('set.time.zone')}</span>
                  <select value={info.time.timezone} onchange={(e) => act('system', 'timezone', e.currentTarget.value, {}, t('set.saved'), loadInfo)}>
                    {#if zones.length === 0}<option value={info.time.timezone}>{info.time.timezone}</option>{/if}
                    {#each zoneGroups(zones) as g (g.region)}
                      {#if g.region}
                        <optgroup label={g.region}>
                          {#each g.zones as z (z)}<option value={z}>{z}</option>{/each}
                        </optgroup>
                      {:else}
                        {#each g.zones as z (z)}<option value={z}>{z}</option>{/each}
                      {/if}
                    {/each}
                  </select>
                </label>
              </div>
              {#if info.time.can_ntp}
                <label class="switch">
                  <input type="checkbox" checked={info.time.ntp} onchange={(e) => act('system', 'ntp', e.currentTarget.checked ? 'on' : 'off', {}, '', loadInfo)} />
                  {t('set.time.ntp')}
                </label>
                {#if info.time.ntp}<span class="meta">{t(info.time.ntp_synchronized ? 'set.time.synced' : 'set.time.notSynced')}</span>{/if}
              {/if}
            </section>
          {/if}
        </div>
      </div>
    </section>
  {/if}
</div>
</div>

<ConfirmDialog
  plan={importing ? wordPlan(importing.plan) : null}
  title={t('set.backup.importTitle')}
  verb={t('set.backup.importVerb')}
  body={t('set.backup.importBody')}
  warning={t('set.backup.importWarning')}
  onconfirm={confirmImport}
  oncancel={() => (importing = null)}
/>

<ConfirmDialog
  plan={confirming?.plan ?? null}
  title={confirming?.title ?? ''}
  verb={confirming?.verb ?? ''}
  body={confirming?.plan.items[0]?.detail ? t('set.power.inhibited', { who: confirming.plan.items[0].detail }) : t('set.power.body')}
  onconfirm={confirmPower}
  oncancel={() => (confirming = null)}
/>

<style>
  .settings {
    max-width: 1240px;
    margin-inline: auto;
  }
  header {
    margin-bottom: var(--space-5);
  }
  h1 {
    font-size: 22px;
  }
  header p {
    color: var(--text-muted);
    margin: var(--space-1) 0 0;
  }
  .sections {
    display: flex;
    flex-direction: column;
    gap: var(--space-6);
  }
  /* Two columns at most at this width, each stacking on its own: a tall
     card leaves no hole beside it, and one column keeps the same order. */
  .columns {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr));
    gap: var(--space-4);
    align-items: start;
  }
  .column {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
    min-width: 0;
  }
  .sections[aria-busy='true'] {
    cursor: progress;
  }
  .card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-m);
    padding: var(--space-4);
    min-width: 0;
  }
  h2 {
    font-size: 17px;
    margin: 0 0 var(--space-3);
  }
  h3 {
    font-size: 15px;
    margin: 0 0 var(--space-3);
  }
  h4 {
    font-size: 12px;
    font-weight: 600;
    color: var(--text-muted);
    text-transform: uppercase;
    letter-spacing: 0.04em;
    margin: var(--space-3) 0 var(--space-2);
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    flex-wrap: wrap;
    margin-bottom: var(--space-3);
  }
  .grow {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .list li {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-2) 0;
    border-top: 1px solid var(--border);
  }
  .list li:first-child {
    border-top: 0;
  }
  .name {
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta,
  .hint,
  .note {
    font-size: 12px;
    color: var(--text-muted);
  }
  .error {
    color: var(--crit);
  }
  .num {
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    min-width: 3.5em;
    text-align: end;
  }
  .badge {
    font-size: 11px;
    color: var(--ok);
  }
  .badge.down {
    color: var(--text-muted);
  }
  .bars {
    display: inline-flex;
    align-items: flex-end;
    gap: 2px;
    height: 14px;
  }
  .bars span {
    width: 3px;
    background: var(--border);
    border-radius: 1px;
  }
  .bars span:nth-child(1) {
    height: 25%;
  }
  .bars span:nth-child(2) {
    height: 50%;
  }
  .bars span:nth-child(3) {
    height: 75%;
  }
  .bars span:nth-child(4) {
    height: 100%;
  }
  .bars span.on {
    background: var(--accent);
  }
  .note {
    overflow-wrap: anywhere; /* the backup folder is one long word */
  }
  .list li {
    flex-wrap: wrap;
  }
  .list .grow {
    flex-basis: 96px;
  }
  .list.scroll {
    margin-bottom: var(--space-3);
    position: relative;
    max-height: 336px;
    overflow-y: auto;
    padding-inline: 3px var(--space-2); /* room for focus rings */
  }
  .option {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-bottom: var(--space-3);
  }
  .list li.audio {
    flex-wrap: wrap;
  }
  .audio .pick {
    flex-basis: 100%;
  }
  .audio input[type='range'] {
    flex: 1;
    min-width: 120px;
  }
  .pick {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .switch {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font-size: 13px;
  }
  input[type='text'],
  select {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-2);
    max-width: 100%;
  }
  input[aria-invalid='true'] {
    border-color: var(--crit);
  }
  .ghost {
    font: inherit;
    font-size: 12px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
    white-space: nowrap;
  }
  .ghost:hover:not(:disabled) {
    border-color: var(--accent);
  }
  .ghost:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .ghost.danger:hover {
    border-color: var(--crit);
    color: var(--crit);
  }
  .file {
    position: relative;
    cursor: pointer;
  }
  .file input {
    position: absolute;
    inline-size: 1px;
    block-size: 1px;
    opacity: 0;
  }
  .file:focus-within {
    outline: 2px solid var(--accent);
  }
  .buttons {
    margin-top: var(--space-3);
  }
  .segmented {
    max-width: 100%;
    flex-wrap: wrap;
    display: inline-flex;
    border: 1px solid var(--border);
    border-radius: var(--radius-s);
    overflow: hidden;
  }
  .segmented button {
    font: inherit;
    font-size: 13px;
    color: var(--text);
    background: var(--surface);
    border: 0;
    border-inline-start: 1px solid var(--border);
    padding: var(--space-1) var(--space-3);
    cursor: pointer;
  }
  .segmented button:first-child {
    border-inline-start: 0;
  }
  .segmented button.on {
    background: var(--accent);
    color: var(--accent-contrast);
  }
</style>
