<script lang="ts">
  import EmberRail from '../components/EmberRail.svelte';
  import PlusLauncher from './PlusLauncher.svelte';
  import PlusRecovery from './PlusRecovery.svelte';
  import PlusRest from './PlusRest.svelte';

  // The prototypes of docs/specs/plus.md, one per ?screen=plus-….
  const screen = new URLSearchParams(location.search).get('screen') ?? '';
  const recovery = ['plus-points', 'plus-ready', 'plus-rollback', 'plus-rescue', 'plus-backups', 'plus-backup-setup', 'plus-backup-browse', 'plus-config'];
</script>

<div class="d-shell">
  <EmberRail status="connected" onsearch={() => {}} />
  <main>
    {#if screen.startsWith('plus-launcher')}<PlusLauncher {screen} />
    {:else if recovery.includes(screen)}<PlusRecovery {screen} />
    {:else}<PlusRest {screen} />{/if}
  </main>
</div>
