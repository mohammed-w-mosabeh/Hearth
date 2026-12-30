<script lang="ts">
  import Icon from '../Icon.svelte';
  import type { Service } from '../../lib/launch';
  import { builtinName, initial } from '../../lib/launcher';

  // An uploaded icon is only ever an image: a script in an SVG cannot run.
  let { service, size = 36 }: { service: Pick<Service, 'name' | 'icon' | 'icon_data'>; size?: number } = $props();
  const builtin = $derived(builtinName(service.icon));
</script>

<span class="icon" aria-hidden="true" style:inline-size="{size}px" style:block-size="{size}px">
  {#if service.icon_data}<img src={service.icon_data} alt="" width={size - 8} height={size - 8} />
  {:else if builtin}<Icon name={builtin} size={Math.round(size * 0.6)} />
  {:else}{initial(service.name)}{/if}
</span>

<style>
  .icon {
    display: grid;
    place-items: center;
    flex-shrink: 0;
    border-radius: var(--radius-s);
    background: var(--surface-2);
    color: var(--accent);
    font-weight: 600;
  }
  img {
    object-fit: contain;
  }
</style>
