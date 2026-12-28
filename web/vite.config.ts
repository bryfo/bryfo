import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { VitePWA } from 'vite-plugin-pwa';

const PRECOMPRESS_EXTS = new Set(['.js', '.mjs', '.css', '.svg', '.json', '.webmanifest']);
const PRECOMPRESS_MIN_BYTES = 1024;
const PRECOMPRESS_SKIP_NAMES = new Set(['version.json']);

function precompressDir(dir: string): void {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      precompressDir(fullPath);
      continue;
    }
    if (!entry.isFile()) continue;
    if (PRECOMPRESS_SKIP_NAMES.has(entry.name)) continue;
    const ext = path.extname(entry.name).toLowerCase();
    if (!PRECOMPRESS_EXTS.has(ext)) continue;

    const raw = fs.readFileSync(fullPath);
    if (raw.byteLength < PRECOMPRESS_MIN_BYTES) continue;

    const br = zlib.brotliCompressSync(raw, {
      params: {
        [zlib.constants.BROTLI_PARAM_QUALITY]: 11,
      },
    });
    if (br.byteLength < raw.byteLength) {
      fs.writeFileSync(`${fullPath}.br`, br);
    }

    const gz = zlib.gzipSync(raw, { level: 9 });
    if (gz.byteLength < raw.byteLength) {
      fs.writeFileSync(`${fullPath}.gz`, gz);
    }
  }
}

function bryfoPrecompressPlugin(): Plugin {
  let outDir = path.resolve(__dirname, 'dist');
  return {
    name: 'bryfo-precompress',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      precompressDir(outDir);
    },
  };
}

function bryfoWebBuildPlugin(): Plugin {
  let buildId = '';
  let builtAt = 0;

  return {
    name: 'bryfo-web-build',
    apply: 'build',
    buildStart() {
      buildId = crypto.randomBytes(8).toString('hex');
      builtAt = Date.now();
    },
    transformIndexHtml: {
      order: 'post',
      handler(html, ctx) {
        const tags: Array<{
          tag: string;
          attrs: Record<string, string | boolean>;
          injectTo: 'head';
        }> = [
          {
            tag: 'meta',
            attrs: { name: 'bryfo-build', content: buildId },
            injectTo: 'head',
          },
          {
            tag: 'meta',
            attrs: { name: 'bryfo-web-target-since', content: String(builtAt) },
            injectTo: 'head',
          },
        ];

        if (ctx.bundle) {
          const primaryFont = Object.keys(ctx.bundle).find((fileName) =>
            /^assets\/geist-latin-wght-normal-.*\.woff2$/.test(fileName),
          );
          if (primaryFont) {
            tags.push({
              tag: 'link',
              attrs: {
                rel: 'preload',
                as: 'font',
                type: 'font/woff2',
                href: `/${primaryFont}`,
                crossorigin: 'anonymous',
              },
              injectTo: 'head',
            });
          }
        }

        return { html, tags };
      },
    },
    generateBundle() {
      this.emitFile({
        type: 'asset',
        fileName: 'version.json',
        source: JSON.stringify({ build: buildId, since: builtAt }),
      });
    },
  };
}

export default defineConfig({
  plugins: [
    bryfoWebBuildPlugin(),
    react(),
    tailwindcss(),
    VitePWA({
      registerType: 'prompt',
      includeManifestIcons: false,
      manifest: {
        name: 'Bryfo Mail',
        short_name: 'Bryfo',
        description: 'Privacy-first AI mail workspace',
        theme_color: '#2563eb',
        background_color: '#09090b',
        display: 'standalone',
        start_url: '/',
        icons: [
          {
            src: '/icon.svg',
            sizes: 'any',
            type: 'image/svg+xml',
            purpose: 'any maskable',
          },
        ],
      },
      workbox: {
        clientsClaim: true,
        cleanupOutdatedCaches: true,
        importScripts: ['/push-sw.js'],
        globPatterns: ['**/*.{js,css,html,svg,woff2}'],
        globIgnores: [
          '**/version.json',
          '**/push-sw.js',
          'push-sw.js',
          '**/*.mjs',
          '**/*.br',
          '**/*.gz',
          '**/Admin*.js',
          '**/*Admin*.js',
          '**/admin-*.js',
          '**/charts-*.js',
          '**/pdfjs-*.js',
          '**/tiptap-*.js',
          '**/*Panel-*.js',
          '**/*Card-*.js',
          '**/SettingsModal-*.js',
          '**/BillingPage-*.js',
          '**/PrivacyPage-*.js',
          '**/TermsPage-*.js',
          '**/AuthRoutes-*.js',
        ],
        runtimeCaching: [
          {
            urlPattern: ({ sameOrigin, url }) =>
              sameOrigin &&
              url.pathname.startsWith('/assets/') &&
              /\.(?:js|mjs|css|woff2)$/i.test(url.pathname),
            handler: 'CacheFirst',
            options: {
              cacheName: 'bryfo-lazy-assets-v1',
              expiration: {
                maxEntries: 80,
                maxAgeSeconds: 30 * 24 * 60 * 60,
              },
              plugins: [
                {
                  cacheWillUpdate: async ({ response }) => {
                    if (!response || response.status !== 200) {
                      return null;
                    }
                    const contentType = (response.headers.get('content-type') || '').toLowerCase();
                    if (contentType.includes('text/html')) {
                      return null;
                    }
                    return response;
                  },
                },
              ],
            },
          },
        ],
        navigateFallbackDenylist: [
          /^\/api$/,
          /^\/api\//,
          /^\/mcp(?:\/|$)/,
          /^\/healthz(?:\/|$)/,
          /^\/readyz(?:\/|$)/,
          /^\/metrics(?:\/|$)/,
          /^\/\.well-known\//,
          /\/\.[^/]+/,
          /^\/version\.json$/,
          /^\/robots\.txt$/,
        ],
      },
    }),
    bryfoPrecompressPlugin(),
  ],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined;
          if (id.includes('/@tiptap/') || id.includes('/prosemirror-')) {
            return 'tiptap';
          }
          if (
            id.includes('/@heroui/') ||
            id.includes('/react-aria-components/') ||
            id.includes('/react-aria/') ||
            id.includes('/@react-aria/') ||
            id.includes('/@react-stately/') ||
            id.includes('/@internationalized/')
          ) {
            return 'heroui';
          }
          // Let Rollup naturally split `motion/react` so async `domMax` stays in `motionFeatures-*.js`
          if (
            id.includes('/@number-flow/') ||
            id.includes('/number-flow/') ||
            id.includes('/react-resizable-panels/')
          ) {
            return 'ui-widgets';
          }
          if (
            id.includes('/react-markdown/') ||
            id.includes('/remark-') ||
            id.includes('/rehype-') ||
            id.includes('/unified/') ||
            id.includes('/mdast-') ||
            id.includes('/micromark') ||
            id.includes('/hast-') ||
            id.includes('/unist-') ||
            id.includes('/vfile')
          ) {
            return 'markdown';
          }
          if (id.includes('/pdfjs-dist/')) {
            return 'pdfjs';
          }
          if (id.includes('/recharts/') || id.includes('/d3-') || id.includes('/victory-vendor/')) {
            return 'charts';
          }
          if (id.includes('/react-router/')) {
            return 'router';
          }
          if (id.includes('/i18next/') || id.includes('/react-i18next/') || id.includes('/i18next-browser-languagedetector/')) {
            return 'i18n';
          }
          if (id.includes('/@tanstack/')) {
            return 'query';
          }
          if (id.includes('/@gravity-ui/icons/')) {
            return 'icons';
          }
          if (
            /\/node_modules\/(?:react|react-dom|scheduler)\//.test(id)
          ) {
            return 'react';
          }
          return undefined;
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      '/healthz': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      '/readyz': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
});
