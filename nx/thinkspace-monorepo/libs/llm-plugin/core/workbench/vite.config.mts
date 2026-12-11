/// <reference types='vitest' />
import { defineConfig } from 'vite';

export default defineConfig(() => ({
  root: __dirname,
  cacheDir: '../../../../node_modules/.vite/libs/llm-plugin/core/workbench',
  resolve: {
    tsconfigPaths: true,
  },
  test: {
    name: 'llm-plugin-core-workbench',
    watch: false,
    globals: true,
    environment: 'node',
    include: ['src/**/*.{test,spec}.{ts,mts}'],
    setupFiles: ['src/test-setup.ts'],
    reporters: ['default'],
    coverage: {
      reportsDirectory: '../../../../coverage/libs/llm-plugin/core/workbench',
      provider: 'v8' as const,
    },
  },
}));