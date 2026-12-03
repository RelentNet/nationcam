import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitest/config'

// Unit tests run without the app's Vite plugins (TanStack Start, Nitro,
// Tailwind): they cover plain modules and should not boot a server.
export default defineConfig({
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.ts'],
  },
})
