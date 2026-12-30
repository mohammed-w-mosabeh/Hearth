import { globSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { packKeys, renameKeys, shortKeys } from './src/lib/i18n/pack.ts';

// Packs the strings in the production build (src/lib/i18n/pack.ts).
function i18nPack(): Plugin {
  const file = (name: string): string => fileURLToPath(new URL(`./src/lib/i18n/${name}`, import.meta.url));
  const read = (name: string): Record<string, string> => JSON.parse(readFileSync(file(name), 'utf8')) as Record<string, string>;
  const js = JSON.stringify;
  const src = fileURLToPath(new URL('./src/', import.meta.url));
  const sources = globSync(`${src}**/*.{ts,svelte}`).filter((f) => !f.endsWith('.test.ts'));
  const short = shortKeys(Object.keys(read('en.json')), sources.map((f) => readFileSync(f, 'utf8')));
  return {
    name: 'hearth-i18n-pack',
    apply: 'build',
    enforce: 'pre',
    transform(code, id) {
      if (!id.startsWith(src) || !/\.(ts|svelte)$/.test(id)) return null;
      return { code: renameKeys(code, short), map: null };
    },
    resolveId(source) {
      const m = /(?:^|\/)(en|ar)\.json$/.exec(source);
      return m ? `hearth-i18n/${m[1]}` : null;
    },
    load(id) {
      if (id !== 'hearth-i18n/en' && id !== 'hearth-i18n/ar') return null;
      const en = read('en.json');
      // Renamed keys come first, so their place is their name.
      const long = Object.keys(en).filter((k) => !short.has(k));
      const keys = [...short.keys(), ...long];
      const pack = js(file('pack.ts'));
      if (id === 'hearth-i18n/en') {
        this.addWatchFile(file('en.json'));
        return `import { unpackKeys, zip } from ${pack};
export const keys = /* @__PURE__ */ unpackKeys(${js(packKeys(long))}, ${short.size});
export default /* @__PURE__ */ zip(keys, ${js(keys.map((k) => en[k]))});`;
      }
      const ar = read('ar.json');
      const missing = keys.filter((k) => !Object.hasOwn(ar, k));
      if (missing.length > 0) this.error(`ar.json lacks ${missing.join(', ')}`);
      return `import { zip } from ${pack};
import { keys } from './en.json';
export default /* @__PURE__ */ zip(keys, ${js(keys.map((k) => ar[k]))});`;
    },
  };
}

// A component's style scope is its place among the components: shorter than
// Svelte's hash, about 3 KB gzipped over the bundle, and never the same twice.
const components = globSync(fileURLToPath(new URL('./src/**/*.svelte', import.meta.url))).sort();
function scope({ filename, hash }: { filename?: string; hash: (s: string) => string }): string {
  const i = components.findIndex((c) => filename !== undefined && c.endsWith(filename));
  return i < 0 ? `svelte-${hash(filename ?? '')}` : `s${i.toString(36)}`;
}

// All that the first page needs is one file. Left alone, the bundler splits
// off what lazy pages share with it, and two files compress worse than one.
function firstLoad(): Plugin {
  const first = new Set<string>();
  return {
    name: 'hearth-first-load',
    apply: 'build',
    buildEnd() {
      const todo = [...this.getModuleIds()].filter((id) => this.getModuleInfo(id)?.isEntry);
      for (let id = todo.pop(); id !== undefined; id = todo.pop()) {
        if (first.has(id)) continue;
        first.add(id);
        todo.push(...(this.getModuleInfo(id)?.importedIds ?? []));
      }
    },
    outputOptions: (o) => ({ ...o, codeSplitting: { groups: [{ name: 'app', test: (id: string) => first.has(id) }] } }),
  };
}

// Dev only: proxy API calls to a local hearthd. The Origin header is
// rewritten to hearthd's own origin so its same-origin check passes; the dev
// server itself stays on 127.0.0.1.
const hearthd = `http://127.0.0.1:${process.env.HEARTH_PORT ?? '7380'}`;

export default defineConfig({
  plugins: [i18nPack(), firstLoad(), svelte({ compilerOptions: { cssHash: scope } })],
  server: {
    host: '127.0.0.1',
    strictPort: true,
    proxy: {
      '/api': {
        target: hearthd,
        changeOrigin: true,
        ws: true,
        configure: (proxy) => {
          proxy.on('proxyReq', (req) => req.setHeader('origin', hearthd));
          proxy.on('proxyReqWs', (req) => req.setHeader('origin', hearthd));
        },
      },
      '/auth': { target: hearthd, changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // No inline scripts: the CSP is script-src 'self' (SECURITY S4).
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
    sourcemap: false,
  },
  test: {
    include: ['src/**/*.test.ts'],
    // A kept module cache does not see new files behind import.meta.glob, so
    // the tests that read all sources would miss new pages.
    fsModuleCache: false,
    // contrast.test.ts and motion.test.ts read the real stylesheets.
    css: { include: [/\.css(\?|$)/] },
  },
});
