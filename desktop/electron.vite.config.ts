import path from 'node:path';
import { defineConfig, externalizeDepsPlugin } from 'electron-vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  main: {
    plugins: [externalizeDepsPlugin()],
    build: {
      rollupOptions: {
        input: {
          index: path.resolve(__dirname, 'src/main/index.ts'),
        },
      },
    },
  },
  preload: {
    plugins: [externalizeDepsPlugin()],
    build: {
      rollupOptions: {
        input: {
          shellPreload: path.resolve(__dirname, 'src/preload/shellPreload.ts'),
          workspacePreload: path.resolve(__dirname, 'src/preload/workspacePreload.ts'),
        },
      },
    },
  },
  renderer: {
    root: path.resolve(__dirname, 'src/shell'),
    build: {
      rollupOptions: {
        input: {
          index: path.resolve(__dirname, 'src/shell/index.html'),
        },
      },
    },
    plugins: [react(), tailwindcss()],
  },
});
