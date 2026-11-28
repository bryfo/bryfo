import crypto from 'node:crypto';
import path from 'node:path';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { VitePWA } from 'vite-plugin-pwa';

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
    transformIndexHtml(html) {
      return {
        html,
        tags: [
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
        ],
      };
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
          if (
            id.includes('/motion/') ||
            id.includes('/motion-dom/') ||
            id.includes('/framer-motion/') ||
            id.includes('/@number-flow/') ||
            id.includes('/number-flow/') ||
            id.includes('/react-resizable-panels/')
          ) {
            return 'motion';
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
