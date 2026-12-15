/// <reference types='vitest' />
import { defineConfig } from 'vite';

export default defineConfig(() => ({
  root: __dirname,
  cacheDir: '../../../node_modules/.vite/apps/llm-plugins/typescript',
  resolve: {
    tsconfigPaths: true,
  },
  test: {
    name: 'llm-plugins-typescript',
    watch: false,
    globals: true,
    environment: 'node',
    include: ['src/**/*.{test,spec}.{ts,mts}'],
    setupFiles: ['src/test-setup.ts'],
    reporters: ['default'],
    coverage: {
      reportsDirectory: '../../../coverage/apps/llm-plugins/typescript',
      provider: 'v8' as const,
    },
  },
}));