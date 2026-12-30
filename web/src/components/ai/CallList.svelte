<script lang="ts">
  import { failure } from '../../lib/errors';
  import { data } from '../../lib/format';
  import { locale, t, type MessageKey } from '../../lib/i18n';
  import { calls, sent, type Call, type View } from '../../lib/mcp';
  import { toast } from '../../lib/toast.svelte';

  // Every call, the newest first, looked at again every few seconds while
  // the page is on screen. What was sent can be opened for an hour.
  let { view }: { view: View } = $props();

  let list = $state.raw<Call[]>([]);
  let more = $state(false);
  let read = $state(false);
  let shown = $state.raw<{ id: number; text: string } | null>(null);
  let old = $state(false); // older ones are on screen: do not jump back

  async function load(): Promise<void> {
    if (old || document.visibilityState !== 'visible') return;
    try {
      const r = await calls();
      if (!old) ({ calls: list, more } = r);
      read = true;
    } catch {
      // the page's own request says what is wrong
    }
  }
  $effect(() => {
    void load();
    const timer = setInterval(() => void load(), 4000);
    return () => clearInterval(timer);
  });
  async function further(): Promise<void> {
    old = true;
    try {
      const r = await calls(list.at(-1)?.id ?? 0);
      list = [...list, ...r.calls];
      more = r.more;
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }
  async function open(c: Call): Promise<void> {
    if (shown?.id === c.id) {
      shown = null;
      return;
    }
    try {
      shown = { id: c.id, text: (await sent(c.id)).sent };
    } catch (err) {
      toast(failure(err, 'ai.gone'), { tone: 'error' });
    }
  }
  const nameOf = (id: string): string => view.clients.find((c) => c.id === id)?.name ?? id;
</script>

{#if read && list.length === 0}<p class="muted">{t('ai.noCalls')}</p>{/if}
{#if list.length}
  <ul>
    {#each list as c (c.id)}
      <li>
        <span class="muted">{new Date(c.time).toLocaleString(locale())}</span>
        <strong><bdi>{nameOf(c.client)}</bdi></strong>
        <code dir="ltr">{c.tool}</code>
        {#if c.args && c.args !== '{}'}<code dir="ltr" class="args">{c.args}</code>{/if}
        <span class="muted">{data(c.bytes)}, {t('ai.ms', { n: c.ms })}</span>
        {#if c.result !== 'ok'}<span class="warn"><span aria-hidden="true">▲</span> {t(`ai.r.${c.result}` as MessageKey)}</span>{/if}
        {#if c.sent}<button type="button" class="btn" aria-expanded={shown?.id === c.id} onclick={() => open(c)}>{t(shown?.id === c.id ? 'ai.sentHide' : 'ai.sentShow')}</button>{/if}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
        {#if shown?.id === c.id}<pre tabindex="0" dir="ltr" aria-label={t('ai.sentShow')}>{shown.text}</pre>{/if}
      </li>
    {/each}
  </ul>
  {#if more}<button type="button" class="btn" onclick={further}>{t('ai.older')}</button>{/if}
{/if}

<style>
  ul { list-style: none; margin: 0; padding: 0; }
  li { font-size: 13px; padding: var(--space-1) 0; border-top: 1px solid var(--border); display: flex; flex-wrap: wrap; gap: 2px var(--space-2); align-items: baseline; min-width: 0; }
  code, bdi { overflow-wrap: anywhere; }
  .args { color: var(--text-muted); }
  pre { flex-basis: 100%; min-width: 0; font-size: 12px; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-2); margin: 0; max-height: 50vh; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; text-align: start; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .warn { color: var(--warn); }
  .btn { font: inherit; font-size: 12px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: 2px var(--space-2); cursor: pointer; }
</style>
