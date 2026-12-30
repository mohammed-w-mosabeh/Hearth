<script lang="ts">
  import Skeleton from '../Skeleton.svelte';
  import { reasonKey, run } from '../../lib/actions';
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { t, type MessageKey } from '../../lib/i18n';
  import type { Service } from '../../lib/launch';
  import { fingerprint, type Why } from '../../lib/launcher';
  import { formatInspect } from '../../lib/inspect';
  import { href, openInspect } from '../../lib/router.svelte';
  import { toast } from '../../lib/toast.svelte';

  // "Why can't I open it?": one reason, what was seen, and a way out. A fix
  // is an action Hearth has already, with the confirmation it always asks.
  let { service, onclose, onedit, onchanged }: { service: Service | null; onclose: () => void; onedit: (s: Service, url?: string) => void; onchanged: () => void } = $props();

  let dialog: HTMLDialogElement;
  let why = $state.raw<Why | null>(null);
  let error = $state('');
  let busy = $state(false);
  let run_ = 0; // the newest question; an older answer is dropped

  async function ask(s: Service): Promise<void> {
    const mine = ++run_;
    busy = true;
    error = '';
    try {
      const w = await api<Why>(`/launcher/services/${s.id}/why`, { method: 'POST', body: '{}' });
      if (mine === run_) why = w;
    } catch (err) {
      if (mine === run_) error = failure(err, 'action.failed');
    } finally {
      if (mine === run_) busy = false;
    }
  }

  $effect(() => {
    if (service && !dialog.open) {
      why = null;
      dialog.showModal();
      void ask(service);
    } else if (!service && dialog.open) dialog.close();
  });

  const fact = (w: Why, k: string): string => w.facts.filter((f) => f.key === k).map((f) => f.value).join(', ');
  const params = (w: Why): Record<string, string> => ({ ...Object.fromEntries(w.facts.map((f) => [f.key, fact(w, f.key)])), name: fact(w, 'name') || service?.name || '' });
  const reasonText = (w: Why): string => t(`launch.w.${w.reason}` as MessageKey, params(w));
  const doText = (w: Why): string => t((w.reason === 'firewall' ? `launch.w.firewall.${fact(w, 'where')}` : `launch.w.${w.reason}.do`) as MessageKey, params(w));
  const shown = (w: Why): { key: string; value: string }[] =>
    w.facts.filter((f) => f.key !== 'where').map((f) => (f.key.startsWith('fingerprint') ? { ...f, value: fingerprint(f.value) } : f));

  async function container(op: 'start' | 'restart', id: string): Promise<void> {
    const s = service;
    if (!s || !why) return;
    const name = fact(why, 'container');
    busy = true;
    toast(t('docker.authHint'));
    try {
      const res = await run('container', op, id);
      const bad = [...res.blocked, ...res.failed][0];
      if (res.done === 0 && bad) {
        const reason = bad.reason === 'error' && bad.detail ? bad.detail : t(reasonKey(bad.reason), { detail: bad.detail ?? '', user: '' });
        toast(t('docker.failed', { op: t(op === 'start' ? 'docker.op.start' : 'docker.op.restart'), name, reason }), { tone: 'error' });
        busy = false;
        return;
      }
      toast(t(op === 'start' ? 'docker.done.start' : 'docker.done.restart', { name }));
      await new Promise((r) => setTimeout(r, 2000)); // an app needs a moment to listen
      if (service === s) await ask(s);
    } catch (err) {
      busy = false;
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }

  async function trust(sha: string): Promise<void> {
    const s = service;
    if (!s) return;
    try {
      await api(`/launcher/services/${s.id}/certificate`, { method: 'PUT', body: JSON.stringify({ sha256: sha }) });
      toast(t('launch.x.trusted', { name: s.name }));
      onchanged();
      await ask(s);
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }

  function fix(kind: string, arg = ''): void {
    const s = service;
    if (!s) return;
    if (kind === 'start' || kind === 'restart') void container(kind, arg);
    else if (kind === 'certificate') void trust(arg);
    else {
      onclose();
      if (kind === 'address') onedit(s, arg || undefined);
      else if (kind === 'logs') openInspect(formatInspect({ kind: 'container', id: arg }));
      else if (kind === 'firewall') location.hash = href('network');
      else if (kind === 'network') location.hash = href('settings');
    }
  }
  const label = (f: { kind: string; arg?: string }): string => (f.kind === 'address' && f.arg ? t('launch.x.use', { url: f.arg }) : t(`launch.x.${f.kind}` as MessageKey));

  async function copy(): Promise<void> {
    if (!why || !service) return;
    const text = [
      t('launch.w.title', { name: service.name }),
      why.url,
      reasonText(why),
      doText(why),
      ...shown(why).map((f) => `${t(`launch.k.${f.key}` as MessageKey)}: ${f.value}`),
    ].join('\n');
    try {
      await navigator.clipboard.writeText(text);
      toast(t('launch.w.copied'));
    } catch {
      toast(t('launch.m.noCopy', { url: why.url }), { tone: 'error' });
    }
  }
</script>

<dialog bind:this={dialog} class="l-drawer" aria-labelledby="why-title" onclose={() => service && onclose()}>
  {#if service}
    <div class="l-row head">
      <h2 id="why-title">{t('launch.w.title', { name: service.name })}</h2>
      <button type="button" class="l-btn" onclick={() => onclose()}>{t('launch.w.close')}</button>
    </div>
    <div aria-live="polite" aria-busy={busy}>
      {#if error}<p class="l-err">{error}</p>{/if}
      {#if why}
        {@const w = why}
        <div class="reason" class:good={w.reason === 'works'}>
          <strong data-reason={w.reason}>{reasonText(w)}</strong>
          <p>{doText(w)}</p>
        </div>
        {#if w.fixes.length > 0}
          <div class="l-row fixes">
            {#each w.fixes as f, i (f.kind + (f.arg ?? ''))}
              <button type="button" class="l-btn" class:primary={i === 0} disabled={busy} data-fix={f.kind} onclick={() => fix(f.kind, f.arg)}>{label(f)}</button>
            {/each}
          </div>
        {/if}
        <h3>{t('launch.w.saw')}</h3>
        <dl>
          {#each shown(w) as f, i (i)}
            <dt>{t(`launch.k.${f.key}` as MessageKey)}</dt>
            <dd class="mono"><bdi>{f.value}</bdi></dd>
          {/each}
        </dl>
      {:else if !error}
        <Skeleton label={t('launch.w.looking')} />
      {/if}
    </div>
    <div class="l-row fixes">
      <button type="button" class="l-btn" disabled={busy} onclick={() => service && ask(service)}>{t('launch.w.again')}</button>
      {#if why}<button type="button" class="l-btn" onclick={copy}>{t('launch.w.copy')}</button>{/if}
    </div>
    <p class="l-hint">{t('launch.w.order')}</p>
  {/if}
</dialog>

<style>
  .l-drawer {
    position: fixed;
    inset-block: 0;
    inset-inline: auto 0;
    margin: 0;
    width: min(460px, 100vw);
    max-width: 100vw;
    height: 100dvh;
    max-height: 100dvh;
    padding: var(--space-5);
    overflow-y: auto;
    background: var(--surface);
    color: var(--text);
    border: 0;
    border-inline-start: 1px solid var(--border);
  }
  .head {
    flex-wrap: nowrap;
    align-items: start;
    justify-content: space-between;
    margin-bottom: var(--space-3);
  }
  h2 {
    font-size: 18px;
    overflow-wrap: anywhere;
  }
  h3 {
    font-size: 13px;
    color: var(--text-muted);
    margin: var(--space-4) 0 var(--space-2);
  }
  .reason {
    border: 1px solid var(--crit);
    border-radius: var(--radius-m);
    padding: var(--space-3);
  }
  .reason.good {
    border-color: var(--ok);
  }
  .reason p {
    margin: var(--space-1) 0 0;
  }
  .fixes {
    margin-block: var(--space-3);
  }
  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-1) var(--space-4);
    margin: 0;
    font-size: 13px;
  }
  dt {
    color: var(--text-muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
</style>
