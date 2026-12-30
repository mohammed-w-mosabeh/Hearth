<script lang="ts">
  import { failure } from '../../lib/errors';
  import { t, type MessageKey } from '../../lib/i18n';
  import { address, onlyHTTP, snippet, token, type Client, type View } from '../../lib/mcp';
  import { toast } from '../../lib/toast.svelte';

  // How to connect one client. Hearth writes in no other program's settings:
  // it shows what goes where.
  let { view, client }: { view: View; client: Client } = $props();

  const s = $derived(snippet(client.kind, view.command, client.id));
  const url = $derived(address(view.port));
  const tested = $derived(view.kinds.find((k) => k.id === client.kind)?.tested ?? false);
  const http = $derived(onlyHTTP(client.kind) || client.kind === 'other');
  let secret = $state('');

  async function copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      toast(t('ai.copied'));
    } catch {
      toast(t('ai.copyFailed'), { tone: 'error' });
    }
  }
  async function show(): Promise<void> {
    try {
      secret = (await token(client.id)).token;
    } catch (err) {
      toast(failure(err, 'action.failed'), { tone: 'error' });
    }
  }
</script>

{#snippet block(text: string, label: string)}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
  <pre tabindex="0" dir="ltr" aria-label={label}>{text}</pre>
  <button type="button" class="btn" onclick={() => copy(text)}>{t('ai.copy')}</button>
{/snippet}

<p>{t(`ai.at.${client.kind}` as MessageKey)}</p>
{#if s}
  {#if s.file}<p>{t('ai.file')} <code dir="ltr">{s.file}</code></p>{/if}
  {@render block(s.text, t('ai.snippet'))}
  <p class="muted">{t('ai.command')}</p>
{/if}
{#if http}
  <p>{t('ai.http')}</p>
  {@render block(url, t('ai.url'))}
  {#if secret}
    <p class="warn"><span aria-hidden="true">▲</span> {t('ai.tokenCare')}</p>
    {@render block(secret, t('ai.token'))}
    <button type="button" class="btn" onclick={() => (secret = '')}>{t('ai.tokenHide')}</button>
  {:else}<button type="button" class="btn" onclick={show}>{t('ai.tokenShow')}</button>{/if}
{/if}
{#if client.kind === 'open-webui'}<p>{t('ai.webuiNet')}</p>{/if}
<p class="muted">{t(tested ? 'ai.tested' : 'ai.untested')}</p>

<style>
  p { font-size: 13px; margin: var(--space-1) 0; max-width: 75ch; overflow-wrap: anywhere; }
  pre { font-size: 12px; background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-s); padding: var(--space-2); margin: var(--space-1) 0; overflow-x: auto; text-align: start; }
  .muted { color: var(--text-muted); font-size: 12px; }
  .warn { color: var(--warn); }
  .btn { font: inherit; font-size: 12px; color: var(--text); background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-s); padding: 2px var(--space-2); cursor: pointer; }
</style>
