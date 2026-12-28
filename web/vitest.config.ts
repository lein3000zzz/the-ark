import { defineConfig } from 'vitest/config'

// Apart from vite.config.ts, as the framework's plugin only works in its own dev server
// and build.
export default defineConfig({
  resolve: { tsconfigPaths: true },
  test: { include: ['app/**/*.test.{ts,tsx}'], environment: 'node' },
})
