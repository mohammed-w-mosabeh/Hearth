<script lang="ts">
  import { api } from '../../lib/api';
  import { coloursOf, dimFor, parseColour, type RGB } from '../../lib/dim';

  // The user's picture behind the Launcher, under a layer of the page's own
  // colour that is as thick as the text needs (lib/dim.ts).
  let { sha }: { sha: string } = $props();
  let src = $state('');
  let dim = $state(1);
  let colours: RGB[] = [];

  function measure(): void {
    const css = getComputedStyle(document.documentElement);
    const page = parseColour(css.getPropertyValue('--bg'));
    const texts = ['--text', '--text-muted', '--ok', '--warn', '--crit'].map((n) => parseColour(css.getPropertyValue(n)));
    dim = page && texts.every((x) => x !== null) ? dimFor(colours, page, texts as RGB[]) : 1;
  }

  $effect(() => {
    let gone = false;
    void sha;
    api<{ data: string }>('/launcher/background')
      .then(async ({ data }) => {
        const img = new Image();
        img.src = data;
        await img.decode();
        const c = document.createElement('canvas');
        c.width = img.naturalWidth;
        c.height = img.naturalHeight;
        const g = c.getContext('2d', { willReadFrequently: true });
        if (!g || gone) return;
        g.drawImage(img, 0, 0);
        colours = coloursOf(g.getImageData(0, 0, c.width, c.height).data);
        measure();
        src = data;
      })
      .catch(() => {}); // without it the page is as before
    const theme = new MutationObserver(measure);
    theme.observe(document.documentElement, { attributeFilter: ['data-theme'] });
    return () => {
      gone = true;
      theme.disconnect();
    };
  });
</script>

{#if src}
  <div class="back" aria-hidden="true"><img {src} alt="" /><div class="dim" data-dim={dim} style:opacity={dim}></div></div>
{/if}

<style>
  .back {
    position: absolute;
    inset: calc(-1 * var(--space-5)) calc(-1 * var(--space-6));
    z-index: -1;
    overflow: clip;
  }
  img {
    position: sticky;
    top: 0;
    display: block;
    width: 100%;
    height: 100dvh;
    max-height: 100%;
    object-fit: cover;
  }
  .dim {
    position: absolute;
    inset: 0;
    background: var(--bg);
  }
</style>
