<script lang="ts">
  import { api } from '../../lib/api';
  import { failure } from '../../lib/errors';
  import { t } from '../../lib/i18n';
  import type { Host } from '../../lib/launch';
  import { lines } from '../../lib/launcher';

  // A host and its addresses. used: services still point to it.
  let { host, used, ondone, oncancel }: { host: Omit<Host, 'self'> | null; used: boolean; ondone: () => void; oncancel: () => void } = $props();

  let dialog: HTMLDialogElement;
  let name = $state('');
  let addresses = $state('');
  let error = $state('');
  let busy = $state(false);

  $effect(() => {
    if (host && !dialog.open) {
      name = host.name;
      addresses = host.addresses.join('\n');
      error = '';
      busy = false;
      dialog.showModal();
    } else if (!host && dialog.open) dialog.close();
  });

  async function send(method: 'PUT' | 'POST' | 'DELETE'): Promise<void> {
    if (!host) return;
    busy = true;
    try {
      const body = method === 'DELETE' ? {} : { body: JSON.stringify({ name: name.trim(), addresses: lines(addresses) }) };
      await api(host.id ? `/launcher/hosts/${host.id}` : '/launcher/hosts', { method, ...body });
      ondone();
    } catch (err) {
      error = failure(err, 'action.failed');
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={dialog} class="l-dialog" aria-labelledby="host-title" onclose={() => host && oncancel()}>
  {#if host}
    <form novalidate onsubmit={(e) => { e.preventDefault(); void send(host.id ? 'PUT' : 'POST'); }}>
      <h2 id="host-title">{host.id ? t('launch.c.editHostOf', { name: host.name }) : t('launch.c.addHost')}</h2>
      <!-- svelte-ignore a11y_autofocus -->
      <label class="l-field">{t('launch.c.hostName')}<input class="l-input" bind:value={name} maxlength="60" autofocus /></label>
      <label class="l-field">
        {t('launch.c.hostAddresses')}
        <textarea class="l-input mono l-ltr" rows="3" bind:value={addresses} spellcheck="false"></textarea>
        <span class="l-hint">{t('launch.c.hostAddressesHint')}</span>
      </label>
      {#if error}<p class="l-err" role="alert">{error}</p>{/if}
      {#if host.id && used}<p class="l-hint">{t('launch.c.hostUsed')}</p>{/if}
      <div class="l-row l-end">
        {#if host.id}<button type="button" class="l-btn danger" disabled={busy || used} onclick={() => send('DELETE')}>{t('launch.c.deleteHost')}</button>{/if}
        <button type="button" class="l-btn" onclick={() => oncancel()}>{t('launch.f.cancel')}</button>
        <button type="submit" class="l-btn primary" disabled={busy || name.trim() === '' || addresses.trim() === ''}>{t('launch.f.save')}</button>
      </div>
    </form>
  {/if}
</dialog>
